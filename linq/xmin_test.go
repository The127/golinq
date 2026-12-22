package linq_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/The127/golinq/dialect/postgres"
	"github.com/The127/golinq/internal/dbtest"
	"github.com/The127/golinq/linq"
)

// memo has no version column. Postgres keeps the version of the row in xmin.
type memo struct {
	ID   int
	Text string
	Rev  uint32 `db:",xmin"`
}

func onPostgresWithMemos(t *testing.T, test func(t *testing.T, db *linq.DB, conn *sql.DB)) {
	t.Helper()

	conn := dbtest.Isolated(t, "postgres", "linq_xmin").Open(t)

	if _, err := conn.Exec(`CREATE TABLE memos (id serial PRIMARY KEY, text text NOT NULL)`); err != nil {
		t.Fatal(err)
	}

	test(t, linq.Open(conn, postgres.Dialect{}), conn)
}

func addMemo(t *testing.T, db *linq.DB, text string) *memo {
	t.Helper()

	added := &memo{Text: text}
	session := db.NewSession()

	if err := session.Add(added); err != nil {
		t.Fatal(err)
	}

	if err := session.SaveChanges(context.Background()); err != nil {
		t.Fatal(err)
	}

	return added
}

func TestXminIsTheVersionOfAnInsertedRow(t *testing.T) {
	onPostgresWithMemos(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// act
		added := addMemo(t, db, "a")

		// assert
		var stored uint32
		if err := conn.QueryRow(`SELECT xmin::text::bigint FROM memos`).Scan(&stored); err != nil || added.Rev == 0 || added.Rev != stored {
			t.Errorf("got %d, the row has %d (%v)", added.Rev, stored, err)
		}
	})
}

func TestXminIsReadWithTheRow(t *testing.T) {
	onPostgresWithMemos(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		added := addMemo(t, db, "a")

		// act
		found, err := db.Source[memo]().ToList(context.Background())

		// assert
		if err != nil || len(found) != 1 || found[0].Rev != added.Rev {
			t.Errorf("got %+v (%v), want the version %d", found, err, added.Rev)
		}
	})
}

func TestAnUpdateChangesXminAndTheEntityHasTheNewOne(t *testing.T) {
	onPostgresWithMemos(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		addMemo(t, db, "a")

		session := db.NewSession()

		loaded, err := session.Source[memo]().ToList(context.Background())
		if err != nil {
			t.Fatal(err)
		}

		before := loaded[0].Rev

		// act
		loaded[0].Text = "b"
		saveErr := session.SaveChanges(context.Background())

		// assert
		var stored uint32
		if err := conn.QueryRow(`SELECT xmin::text::bigint FROM memos`).Scan(&stored); err != nil || saveErr != nil || loaded[0].Rev == before || loaded[0].Rev != stored {
			t.Errorf("got %d from %d, the row has %d (%v and %v)", loaded[0].Rev, before, stored, saveErr, err)
		}
	})
}

func TestASecondUpdateInTheSameSessionStillMatches(t *testing.T) {
	onPostgresWithMemos(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		addMemo(t, db, "a")

		session := db.NewSession()

		loaded, err := session.Source[memo]().ToList(context.Background())
		if err != nil {
			t.Fatal(err)
		}

		loaded[0].Text = "b"
		if err := session.SaveChanges(context.Background()); err != nil {
			t.Fatal(err)
		}

		// act
		loaded[0].Text = "c"
		err = session.SaveChanges(context.Background())

		// assert
		if err != nil {
			t.Errorf("got %v", err)
		}
	})
}

func TestAnUpdateOfARowThatSomeoneElseChangedIsAConflict(t *testing.T) {
	onPostgresWithMemos(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		addMemo(t, db, "a")

		first, second := db.NewSession(), db.NewSession()

		firstRows, _ := first.Source[memo]().ToList(context.Background())
		secondRows, _ := second.Source[memo]().ToList(context.Background())

		firstRows[0].Text = "from first"
		if err := first.SaveChanges(context.Background()); err != nil {
			t.Fatal(err)
		}

		// act
		secondRows[0].Text = "from second"
		err := second.SaveChanges(context.Background())

		// assert
		if !errors.Is(err, linq.ErrConcurrencyConflict) {
			t.Errorf("got %v, want a conflict", err)
		}
	})
}

func TestADeleteOfARowThatSomeoneElseChangedIsAConflict(t *testing.T) {
	onPostgresWithMemos(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		addMemo(t, db, "a")

		first, second := db.NewSession(), db.NewSession()

		firstRows, _ := first.Source[memo]().ToList(context.Background())
		secondRows, _ := second.Source[memo]().ToList(context.Background())

		firstRows[0].Text = "from first"
		if err := first.SaveChanges(context.Background()); err != nil {
			t.Fatal(err)
		}

		// act
		if err := second.Remove(secondRows[0]); err != nil {
			t.Fatal(err)
		}

		err := second.SaveChanges(context.Background())

		// assert
		if !errors.Is(err, linq.ErrConcurrencyConflict) {
			t.Errorf("got %v, want a conflict", err)
		}
	})
}

func TestAConflictLeavesTheVersionOfTheEntityAsItWas(t *testing.T) {
	onPostgresWithMemos(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		addMemo(t, db, "a")

		first, second := db.NewSession(), db.NewSession()

		firstRows, _ := first.Source[memo]().ToList(context.Background())
		secondRows, _ := second.Source[memo]().ToList(context.Background())
		before := secondRows[0].Rev

		firstRows[0].Text = "from first"
		if err := first.SaveChanges(context.Background()); err != nil {
			t.Fatal(err)
		}

		// act
		secondRows[0].Text = "from second"
		_ = second.SaveChanges(context.Background())

		// assert
		if secondRows[0].Rev != before {
			t.Errorf("got %d, want %d", secondRows[0].Rev, before)
		}
	})
}

func TestXminIsNotAColumnInTheSnapshot(t *testing.T) {
	// arrange
	db := linq.Open(nil, postgres.Dialect{})
	db.Entity[memo]()

	// act
	snapshot, err := db.Snapshot()

	// assert
	if err != nil {
		t.Fatal(err)
	}

	for _, column := range snapshot.Tables[0].Columns {
		if column.Name == "xmin" {
			t.Errorf("got the column %+v, want none, because Postgres has xmin on every table", column)
		}
	}
}

func TestADatabaseWithoutXminRefusesIt(t *testing.T) {
	for _, provider := range []string{"mysql", "sqlite"} {
		t.Run(provider, func(t *testing.T) {
			// arrange
			session := linq.Open(nil, sessionDialects[provider]).NewSession()

			// act
			err := session.Add(&memo{Text: "a"})

			// assert
			if err == nil || !strings.Contains(err.Error(), "xmin") {
				t.Errorf("got %v, want an error that says xmin", err)
			}
		})
	}
}

type wrongXmin struct {
	ID  int
	Rev int64 `db:",xmin"`
}

type configuredMemo struct {
	ID  int
	Rev uint32
}

type configuredMemoConfiguration struct{}

func (configuredMemoConfiguration) Configure(builder *linq.EntityBuilder[configuredMemo]) {
	builder.Property(func(m configuredMemo) any { return m.Rev }).IsXmin()
}

func TestXminMustBeAUint32(t *testing.T) {
	// arrange
	db := linq.Open(nil, postgres.Dialect{})

	// act
	err := db.Validate(linq.EntityOf[wrongXmin]())

	// assert
	if err == nil || !strings.Contains(err.Error(), "xmin") || !strings.Contains(err.Error(), "uint32") {
		t.Errorf("got %v, want a problem that names xmin and says uint32", err)
	}
}

func TestIsXminMakesTheFieldTheVersionAndNoColumn(t *testing.T) {
	// arrange
	db := linq.Open(nil, postgres.Dialect{})

	// act
	applyErr := db.Apply(configuredMemoConfiguration{})
	snapshot, err := db.Snapshot()

	// assert
	if applyErr != nil || err != nil || len(snapshot.Tables) != 1 || len(snapshot.Tables[0].Columns) != 1 || snapshot.Tables[0].Columns[0].Name != "id" {
		t.Errorf("got %+v (%v), want the table with the id only", snapshot, err)
	}
}

func TestRaiseVersionChangesXminOfARowThatHasNoOtherChange(t *testing.T) {
	onPostgresWithMemos(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		added := addMemo(t, db, "a")
		session := db.NewSession()

		found, err := session.Source[memo]().First(context.Background())
		if err != nil {
			t.Fatal(err)
		}

		if err := session.RaiseVersion(found); err != nil {
			t.Fatal(err)
		}

		// act
		err = session.SaveChanges(context.Background())

		// assert
		var stored uint32
		if scanError := conn.QueryRow(`SELECT xmin::text::bigint FROM memos`).Scan(&stored); scanError != nil || err != nil || found.Rev == added.Rev || found.Rev != stored {
			t.Errorf("got %v and %v, the entity has %d, the row has %d and it was %d before", err, scanError, found.Rev, stored, added.Rev)
		}
	})
}
