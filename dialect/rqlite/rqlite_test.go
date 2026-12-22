package rqlite_test

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/The127/golinq/dialect/rqlite"
	"github.com/The127/golinq/internal/dbtest"
	"github.com/The127/golinq/linq"
)

type member struct {
	ID     int
	Name   string
	Active bool
	Joined time.Time
	Note   *string
}

type folder struct {
	ID    int
	Name  string
	Files linq.OneToMany[file]
}

type file struct {
	ID       int
	Name     string
	FolderID int
	Folder   linq.ManyToOne[folder]
}

type tag struct {
	ID    int
	Label string
}

// label has a key that the application gives, so the database tells nothing after the insert.
type label struct {
	ID   string
	Text string
}

type ledger struct {
	ID      int
	Owner   string
	Balance int
	Version int `db:",version"`
}

const batchTables = `CREATE TABLE folders (id integer PRIMARY KEY AUTOINCREMENT, name text NOT NULL)`

var batchStatements = []string{
	batchTables,
	`CREATE TABLE files (id integer PRIMARY KEY AUTOINCREMENT, name text NOT NULL, folder_id integer NOT NULL REFERENCES folders (id))`,
	`CREATE TABLE tags (id integer PRIMARY KEY AUTOINCREMENT, label text NOT NULL, CONSTRAINT ix_tags_label UNIQUE (label))`,
	`CREATE TABLE labels (id text PRIMARY KEY, text text NOT NULL)`,
	`CREATE TABLE ledgers (id integer PRIMARY KEY AUTOINCREMENT, owner text NOT NULL, balance integer NOT NULL, version integer NOT NULL)`,
	`INSERT INTO folders (name) VALUES ('old')`,
	`INSERT INTO tags (label) VALUES ('a'), ('b'), ('c'), ('d'), ('e')`,
	`INSERT INTO ledgers (owner, balance, version) VALUES ('ann', 100, 1)`,
}

// openNode gives a test an rqlite node with no tables. It skips the test if GOLINQ_RQLITE isn't set.
func openNode(t *testing.T, more ...string) (*linq.DB, *sql.DB) {
	t.Helper()

	conn := dbtest.Isolated(t, "rqlite", "").Open(t)

	statements := []string{
		`CREATE TABLE members (id integer PRIMARY KEY AUTOINCREMENT, name text NOT NULL, active boolean NOT NULL, joined datetime NOT NULL, note text, CONSTRAINT ix_members_name UNIQUE (name))`,
		`INSERT INTO members (name, active, joined, note) VALUES ('ann', 1, '2024-03-15T13:45:30Z', NULL), ('bob', 0, '2023-01-02T03:04:05Z', 'vip')`,
	}

	for _, statement := range append(statements, more...) {
		if _, err := conn.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}

	return linq.Open(conn, rqlite.Dialect{}), conn
}

func TestQueriesReadRowsFromTheNode(t *testing.T) {
	// arrange
	db, _ := openNode(t)

	// act
	members, err := db.Source[member]().Where(func(m member) bool { return m.Active || m.Name == "bob" }).OrderBy(func(m member) any { return m.Name }).ToList(context.Background())

	// assert
	if err != nil {
		t.Fatal(err)
	}

	if len(members) != 2 || members[0].Name != "ann" || !members[0].Active || members[1].Active ||
		!members[0].Joined.Equal(time.Date(2024, 3, 15, 13, 45, 30, 0, time.UTC)) || members[0].Note != nil || members[1].Note == nil || *members[1].Note != "vip" {
		t.Errorf("got %+v", members)
	}
}

func TestAQueryCanCompareATimeAndTakeItsParts(t *testing.T) {
	// arrange
	db, _ := openNode(t)
	since := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

	// act
	names, err := db.Source[member]().Where(func(m member) bool { return m.Joined.After(since) }).Select(func(m member) string { return m.Name }).ToList(context.Background())
	years, yearsErr := db.Source[member]().OrderBy(func(m member) any { return m.ID }).Select(func(m member) int { return m.Joined.Year() }).ToList(context.Background())

	// assert
	if err != nil || yearsErr != nil || len(names) != 1 || names[0] != "ann" || len(years) != 2 || years[0] != 2024 || years[1] != 2023 {
		t.Errorf("got %v, %v, %v and %v", names, err, years, yearsErr)
	}
}

func TestAConstraintFailureIsTranslated(t *testing.T) {
	// arrange
	db, conn := openNode(t)

	// act
	_, err := conn.Exec(`INSERT INTO members (name, active, joined) VALUES ('ann', 1, '2024-01-01T00:00:00Z')`)

	// assert
	if translated := db.TranslateError(err); !errors.Is(translated, linq.ErrUniqueViolation) {
		t.Errorf("got %v, want a unique violation", translated)
	}
}

func TestATransactionOfTheDBIsRefused(t *testing.T) {
	// arrange
	db, _ := openNode(t)

	// act
	err := db.Transaction(context.Background(), func(context.Context, *linq.DB) error { return nil })

	// assert
	if !errors.Is(err, rqlite.ErrTransactionsNotSupported) {
		t.Errorf("got %v, want ErrTransactionsNotSupported", err)
	}
}

func TestAChildTakesTheKeyOfItsNewParentEvenIfAnotherRowIsInsertedBetween(t *testing.T) {
	// arrange
	db, conn := openNode(t, batchStatements...)
	session := db.NewSession()
	docs := &folder{Name: "docs"}
	unrelated := &tag{Label: "between"}

	_ = session.Add(docs)
	_ = session.Add(unrelated)

	docs.Files.Rows = append(docs.Files.Rows, &file{Name: "a"})

	// act
	err := session.SaveChanges(context.Background())

	// assert
	if err != nil {
		t.Fatal(err)
	}

	var folderID int
	if err := conn.QueryRow(`SELECT folder_id FROM files WHERE name = 'a'`).Scan(&folderID); err != nil || folderID != docs.ID || docs.ID != 2 || unrelated.ID != 6 {
		t.Errorf("got folder %d for the file, the folder %d and the tag %d, want 2, 2 and 6 (%v)", folderID, docs.ID, unrelated.ID, err)
	}

	if child := docs.Files.Rows[0]; child.FolderID != 2 || child.ID != 1 {
		t.Errorf("got folder %d and id %d in memory, want 2 and 1", child.FolderID, child.ID)
	}

	if tables, err := tablesOfNode(conn); err != nil || slices.Contains(tables, "linq_rows") {
		t.Errorf("got the tables %v and %v, want that the helper table is gone", tables, err)
	}
}

func tablesOfNode(conn *sql.DB) ([]string, error) {
	rows, err := conn.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'
		UNION ALL SELECT name FROM sqlite_temp_master WHERE type = 'table'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var names []string

	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}

		names = append(names, name)
	}

	return names, rows.Err()
}

func TestAFailedSaveWritesNothingAndKeepsTheEntitiesAsTheyWere(t *testing.T) {
	// arrange
	db, conn := openNode(t, batchStatements...)
	session := db.NewSession()
	fresh := &tag{Label: "fresh"}
	duplicate := &tag{Label: "a"}

	_ = session.Add(fresh)
	_ = session.Add(duplicate)

	// act
	err := session.SaveChanges(context.Background())

	// assert
	var failure *linq.DatabaseError

	var count int
	if countErr := conn.QueryRow(`SELECT count(*) FROM tags WHERE label = 'fresh'`).Scan(&count); countErr != nil {
		t.Fatal(countErr)
	}

	if !errors.Is(err, linq.ErrUniqueViolation) || !errors.As(err, &failure) || failure.Table != "tags" || count != 0 || fresh.ID != 0 {
		t.Errorf("got %v, %d fresh rows and the key %d, want a unique violation of tags and nothing written", err, count, fresh.ID)
	}

	if retry := session.SaveChanges(context.Background()); !errors.Is(retry, linq.ErrUniqueViolation) {
		t.Errorf("got %v, want the session to still hold both entities", retry)
	}
}

func TestAStaleVersionIsAConflictAndTheRestOfTheSaveIsUndone(t *testing.T) {
	// arrange
	db, conn := openNode(t, batchStatements...)
	first, second := db.NewSession(), db.NewSession()

	loaded, err := first.Source[ledger]().First(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	stale, err := second.Source[ledger]().First(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	loaded.Balance = 1
	if err := first.SaveChanges(context.Background()); err != nil || loaded.Version != 2 {
		t.Fatalf("got %v and version %d, want the first save to work", err, loaded.Version)
	}

	stale.Balance = 2
	_ = second.Add(&tag{Label: "late"})

	// act
	err = second.SaveChanges(context.Background())

	// assert
	var conflict *linq.ConcurrencyError

	var late int
	if countErr := conn.QueryRow(`SELECT count(*) FROM tags WHERE label = 'late'`).Scan(&late); countErr != nil {
		t.Fatal(countErr)
	}

	if !errors.Is(err, linq.ErrConcurrencyConflict) || !errors.As(err, &conflict) || conflict.Entity != "ledger" || late != 0 || stale.Version != 1 {
		t.Errorf("got %v, %d late rows and version %d, want a conflict, nothing written and the version as it was", err, late, stale.Version)
	}
}

func TestRemovingARowThatIsGoneIsAConflict(t *testing.T) {
	// arrange
	db, conn := openNode(t, batchStatements...)
	session := db.NewSession()

	row, err := session.Source[ledger]().First(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	if _, err := conn.Exec(`DELETE FROM ledgers`); err != nil {
		t.Fatal(err)
	}

	_ = session.Remove(row)

	// act
	err = session.SaveChanges(context.Background())

	// assert
	if !errors.Is(err, linq.ErrConcurrencyConflict) {
		t.Errorf("got %v, want a conflict", err)
	}
}

func TestRemovingAndChangingRowsWorksInOneSave(t *testing.T) {
	// arrange
	db, conn := openNode(t, batchStatements...)
	session := db.NewSession()

	tags, err := session.Source[tag]().OrderBy(func(x tag) any { return x.ID }).ToList(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	_ = session.Remove(tags[0])
	tags[1].Label = "renamed"

	// act
	err = session.SaveChanges(context.Background())

	// assert
	var labels string
	if scanErr := conn.QueryRow(`SELECT group_concat(label) FROM (SELECT label FROM tags ORDER BY id)`).Scan(&labels); scanErr != nil {
		t.Fatal(scanErr)
	}

	if err != nil || labels != "renamed,c,d,e" {
		t.Errorf("got %v and %q, want renamed,c,d,e", err, labels)
	}
}

func TestASavedInterceptorCanQueueStatementsIfItNeedsNoGeneratedKey(t *testing.T) {
	// arrange
	db, conn := openNode(t, batchStatements...)

	db.OnSaved(func(ctx context.Context, save *linq.SaveContext) error {
		_, err := save.Tx.ExecContext(ctx, `INSERT INTO tags (label) VALUES (?)`, "audit")

		return err
	})

	session := db.NewSession()
	_ = session.Add(&label{ID: "x", Text: "first"})

	// act
	err := session.SaveChanges(context.Background())

	// assert
	var audits int
	if countErr := conn.QueryRow(`SELECT count(*) FROM tags WHERE label = 'audit'`).Scan(&audits); countErr != nil {
		t.Fatal(countErr)
	}

	if err != nil || audits != 1 {
		t.Errorf("got %v and %d audit rows, want 1", err, audits)
	}
}

func TestAFailureOfAQueuedStatementUndoesTheWholeSave(t *testing.T) {
	// arrange
	db, conn := openNode(t, batchStatements...)

	db.OnSaved(func(ctx context.Context, save *linq.SaveContext) error {
		_, err := save.Tx.ExecContext(ctx, `INSERT INTO tags (label) VALUES ('a')`)

		return err
	})

	session := db.NewSession()
	_ = session.Add(&label{ID: "x", Text: "first"})

	// act
	err := session.SaveChanges(context.Background())

	// assert
	var labels int
	if countErr := conn.QueryRow(`SELECT count(*) FROM labels`).Scan(&labels); countErr != nil {
		t.Fatal(countErr)
	}

	if !errors.Is(err, linq.ErrUniqueViolation) || labels != 0 {
		t.Errorf("got %v and %d labels, want a unique violation and none", err, labels)
	}
}

func TestASavedInterceptorCantReadWhileTheBatchIsBuilt(t *testing.T) {
	// arrange
	db, _ := openNode(t, batchStatements...)

	var queryRowErr, queryErr, resultErr error

	db.OnSaved(func(ctx context.Context, save *linq.SaveContext) error {
		queryRowErr = save.Tx.QueryRowContext(ctx, `SELECT 1`).Scan(new(int))
		_, queryErr = save.Tx.QueryContext(ctx, `SELECT 1`)
		result, _ := save.Tx.ExecContext(ctx, `DELETE FROM tags`)
		_, resultErr = result.RowsAffected()
		_, lastErr := result.LastInsertId()

		return errors.Join(resultErr, lastErr)
	})

	session := db.NewSession()
	_ = session.Add(&label{ID: "x", Text: "first"})

	// act
	err := session.SaveChanges(context.Background())

	// assert
	if queryRowErr == nil || queryErr == nil || err == nil {
		t.Errorf("got %v, %v and %v, want errors for the reads and for the numbers of a queued statement", queryRowErr, queryErr, err)
	}
}

func TestASavedInterceptorThatNeedsAGeneratedKeyIsRefused(t *testing.T) {
	// arrange
	db, conn := openNode(t, batchStatements...)

	db.OnSaved(func(context.Context, *linq.SaveContext) error { return nil })

	session := db.NewSession()
	created := &tag{Label: "new"}
	_ = session.Add(created)

	// act
	err := session.SaveChanges(context.Background())

	// assert
	if err == nil || countRows(t, conn, "tags") != 5 {
		t.Errorf("got %v and %d tags, want an error and nothing written", err, countRows(t, conn, "tags"))
	}
}

func TestAnInterceptorThatHasNothingToDoDoesNotRefuseTheSave(t *testing.T) {
	// arrange
	db, conn := openNode(t, batchStatements...)

	db.Triggers[tag]().BeforeInsert(func(context.Context, *linq.Event[tag]) error { return nil })

	session := db.NewSession()
	_ = session.Add(&tag{Label: "new"})

	// act
	err := session.SaveChanges(context.Background())

	// assert
	if err != nil || countRows(t, conn, "tags") != 6 {
		t.Errorf("got %v and %d tags, want 6", err, countRows(t, conn, "tags"))
	}
}

func countRows(t *testing.T, conn *sql.DB, table string) int {
	t.Helper()

	var count int
	if err := conn.QueryRow(`SELECT count(*) FROM ` + table).Scan(&count); err != nil {
		t.Fatal(err)
	}

	return count
}
