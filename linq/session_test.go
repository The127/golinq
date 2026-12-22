package linq_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/The127/golinq/dialect/mysql"
	"github.com/The127/golinq/dialect/postgres"
	"github.com/The127/golinq/dialect/rqlite"
	"github.com/The127/golinq/dialect/sqlite"
	"github.com/The127/golinq/internal/dbtest"
	"github.com/The127/golinq/linq"
)

type account struct {
	ID      int
	Owner   string
	Balance int
	Note    *string
	Version int `db:",version"`
}

type tag struct {
	ID    int
	Label string
}

type stockLevel struct {
	Warehouse string
	Quantity  int
}

func (stockLevel) Keyless() {}

var sessionSchemas = map[string][]string{
	"postgres": {
		`CREATE TABLE accounts (id serial PRIMARY KEY, owner text NOT NULL, balance int NOT NULL, note text, version int NOT NULL)`,
		`CREATE TABLE tags (id serial PRIMARY KEY, label text NOT NULL)`,
		`CREATE TABLE stock_levels (warehouse text NOT NULL, quantity int NOT NULL)`,
		`CREATE TABLE documents (id uuid PRIMARY KEY, title text NOT NULL, parent_id uuid NULL)`,
		`CREATE TABLE jobs (id serial PRIMARY KEY, title text NOT NULL, status text NOT NULL DEFAULT 'new', attempts int NOT NULL DEFAULT 3, created_at timestamptz NOT NULL DEFAULT now())`,
		`CREATE TABLE receipts (id uuid PRIMARY KEY DEFAULT gen_random_uuid(), note text NOT NULL)`,
		`CREATE TABLE rooms (id serial PRIMARY KEY, name text NOT NULL)`,
		`CREATE TABLE folders (id serial PRIMARY KEY, name text NOT NULL)`,
		`CREATE TABLE files (id serial PRIMARY KEY, name text NOT NULL, folder_id int NOT NULL)`,
		`CREATE TABLE clubs (id serial PRIMARY KEY, name text NOT NULL)`,
		`CREATE TABLE players (id serial PRIMARY KEY, name text NOT NULL, club_id int NULL)`,
		`CREATE TABLE journals (id serial PRIMARY KEY, name text NOT NULL, deleted boolean NOT NULL, tenant int NOT NULL)`,
		`CREATE TABLE articles (id serial PRIMARY KEY, title text NOT NULL, journal_id int NOT NULL, deleted boolean NOT NULL)`,
		`CREATE TABLE chapters (id serial PRIMARY KEY, title text NOT NULL, journal_id int NOT NULL)`,
		`CREATE TABLE regions (id serial PRIMARY KEY, code text NOT NULL, name text NOT NULL, CONSTRAINT ak_regions_code UNIQUE (code))`,
		`CREATE TABLE stores (id serial PRIMARY KEY, region_code text NOT NULL REFERENCES regions (code), name text NOT NULL)`,
		`CREATE TABLE profiles (id serial PRIMARY KEY, name text NOT NULL, settings jsonb NOT NULL, tags jsonb NOT NULL, extra jsonb NULL)`,
		`CREATE TABLE tickets (id serial PRIMARY KEY, price int NOT NULL, CONSTRAINT ck_tickets_price CHECK (price >= 0))`,
		`CREATE TABLE bookmarks (id serial PRIMARY KEY, owner text NOT NULL, url text NOT NULL, title text NOT NULL, hits int NOT NULL, version int NOT NULL, CONSTRAINT ix_bookmarks_owner_url UNIQUE (owner, url))`,
		`CREATE TABLE seats (id serial PRIMARY KEY, label text NOT NULL, note text NOT NULL, room_id int NOT NULL,
			CONSTRAINT ix_seats_label UNIQUE (label), CONSTRAINT fk_seats_room_id_rooms FOREIGN KEY (room_id) REFERENCES rooms (id))`,
	},
	"mysql": {
		`CREATE TABLE accounts (id int AUTO_INCREMENT PRIMARY KEY, owner varchar(255) NOT NULL, balance int NOT NULL, note varchar(255) NULL, version int NOT NULL)`,
		`CREATE TABLE tags (id int AUTO_INCREMENT PRIMARY KEY, label varchar(255) NOT NULL)`,
		`CREATE TABLE stock_levels (warehouse varchar(255) NOT NULL, quantity int NOT NULL)`,
		`CREATE TABLE documents (id binary(16) PRIMARY KEY, title varchar(255) NOT NULL, parent_id binary(16) NULL)`,
		`CREATE TABLE jobs (id int AUTO_INCREMENT PRIMARY KEY, title varchar(255) NOT NULL, status varchar(255) NOT NULL DEFAULT 'new', attempts int NOT NULL DEFAULT 3, created_at datetime(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6))`,
		`CREATE TABLE receipts (id binary(16) PRIMARY KEY DEFAULT (UUID_TO_BIN(UUID())), note varchar(255) NOT NULL)`,
		`CREATE TABLE rooms (id int AUTO_INCREMENT PRIMARY KEY, name varchar(255) NOT NULL)`,
		`CREATE TABLE folders (id int AUTO_INCREMENT PRIMARY KEY, name varchar(255) NOT NULL)`,
		`CREATE TABLE files (id int AUTO_INCREMENT PRIMARY KEY, name varchar(255) NOT NULL, folder_id int NOT NULL)`,
		`CREATE TABLE clubs (id int AUTO_INCREMENT PRIMARY KEY, name varchar(255) NOT NULL)`,
		`CREATE TABLE players (id int AUTO_INCREMENT PRIMARY KEY, name varchar(255) NOT NULL, club_id int NULL)`,
		`CREATE TABLE journals (id int AUTO_INCREMENT PRIMARY KEY, name varchar(255) NOT NULL, deleted boolean NOT NULL, tenant int NOT NULL)`,
		`CREATE TABLE articles (id int AUTO_INCREMENT PRIMARY KEY, title varchar(255) NOT NULL, journal_id int NOT NULL, deleted boolean NOT NULL)`,
		`CREATE TABLE chapters (id int AUTO_INCREMENT PRIMARY KEY, title varchar(255) NOT NULL, journal_id int NOT NULL)`,
		`CREATE TABLE regions (id int AUTO_INCREMENT PRIMARY KEY, code varchar(100) NOT NULL, name varchar(255) NOT NULL, CONSTRAINT ak_regions_code UNIQUE (code))`,
		`CREATE TABLE stores (id int AUTO_INCREMENT PRIMARY KEY, region_code varchar(100) NOT NULL, name varchar(255) NOT NULL, FOREIGN KEY (region_code) REFERENCES regions (code))`,
		`CREATE TABLE profiles (id int AUTO_INCREMENT PRIMARY KEY, name varchar(255) NOT NULL, settings json NOT NULL, tags json NOT NULL, extra json NULL)`,
		`CREATE TABLE tickets (id int AUTO_INCREMENT PRIMARY KEY, price int NOT NULL, CONSTRAINT ck_tickets_price CHECK (price >= 0))`,
		`CREATE TABLE bookmarks (id int AUTO_INCREMENT PRIMARY KEY, owner varchar(100) NOT NULL, url varchar(200) NOT NULL, title varchar(255) NOT NULL, hits int NOT NULL, version int NOT NULL, CONSTRAINT ix_bookmarks_owner_url UNIQUE (owner, url))`,
		`CREATE TABLE seats (id int AUTO_INCREMENT PRIMARY KEY, label varchar(255) NOT NULL, note varchar(255) NOT NULL, room_id int NOT NULL,
			CONSTRAINT ix_seats_label UNIQUE (label), CONSTRAINT fk_seats_room_id_rooms FOREIGN KEY (room_id) REFERENCES rooms (id))`,
	},
}

var sessionDialects = map[string]linq.Dialect{"postgres": postgres.Dialect{}, "mysql": mysql.Dialect{}, "sqlite": sqlite.Dialect{}, "rqlite": rqlite.Dialect{}}

// providers are the databases of dbtest, and rqlite. The tests of migrations and of the command don't
// run on rqlite yet, because rqlite can't run a migration as a transaction.
var providers = append(slices.Clone(dbtest.Providers), "rqlite")

// randomUUID is a version 4 UUID as text, for the default of a UUID column.
const randomUUID = `lower(hex(randomblob(4)) || '-' || hex(randomblob(2)) || '-4' || substr(hex(randomblob(2)), 2) || '-' || substr('89ab', abs(random()) % 4 + 1, 1) || substr(hex(randomblob(2)), 2) || '-' || hex(randomblob(6)))`

// The tables for SQLite are the ones for PostgreSQL, with the types that SQLite has.
func init() {
	replacements := strings.NewReplacer(
		"serial PRIMARY KEY", "integer PRIMARY KEY AUTOINCREMENT",
		" uuid", " text", " jsonb", " text", " timestamptz", " datetime",
		"gen_random_uuid()", "("+randomUUID+")", "now()", "CURRENT_TIMESTAMP",
	)

	for _, statement := range sessionSchemas["postgres"] {
		sessionSchemas["sqlite"] = append(sessionSchemas["sqlite"], replacements.Replace(statement))
	}

	sessionSchemas["rqlite"] = sessionSchemas["sqlite"]
}

// onEveryDatabase runs the test against each configured database, with two
// accounts: ann (id 1, balance 100, no note) and bob (id 2, balance 50, note "vip"), and one tag.
func onEveryDatabase(t *testing.T, test func(t *testing.T, db *linq.DB, conn *sql.DB)) {
	t.Helper()

	for _, provider := range providers {
		t.Run(provider, func(t *testing.T) {
			conn := dbtest.Isolated(t, provider, "linq_session").Open(t)

			for _, statement := range append(sessionSchemas[provider],
				`INSERT INTO accounts (owner, balance, note, version) VALUES ('ann', 100, NULL, 1), ('bob', 50, 'vip', 1)`,
				`INSERT INTO tags (label) VALUES ('red')`,
			) {
				if _, err := conn.Exec(statement); err != nil {
					t.Fatalf("%s: %v", statement, err)
				}
			}

			test(t, linq.Open(conn, sessionDialects[provider]), conn)
		})
	}
}

type accountRow struct {
	Owner   string
	Balance int
	Note    *string
	Version int
}

func readAccount(t *testing.T, conn *sql.DB, id int) (accountRow, bool) {
	t.Helper()

	var row accountRow

	err := conn.QueryRow(`SELECT owner, balance, note, version FROM accounts WHERE id = `+strconv.Itoa(id)).Scan(&row.Owner, &row.Balance, &row.Note, &row.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return row, false
	}

	if err != nil {
		t.Fatal(err)
	}

	return row, true
}

func loadAccounts(t *testing.T, db *linq.DB, session *linq.Session) map[string]*account {
	t.Helper()

	loaded, err := session.Source[account]().ToList(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	byOwner := map[string]*account{}
	for _, loaded := range loaded {
		byOwner[loaded.Owner] = loaded
	}

	return byOwner
}

func TestSourceReturnsTheSamePointerForTheSameRow(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		session := db.NewSession()
		first := loadAccounts(t, db, session)

		// act
		second, err := session.Source[account]().Where(func(a account) bool { return a.Owner == "ann" }).ToList(context.Background())
		if err != nil {
			t.Fatal(err)
		}

		// assert
		if len(second) != 1 || second[0] != first["ann"] {
			t.Errorf("got %p, want the pointer %p that the first query returned", second[0], first["ann"])
		}
	})
}

func TestSourceDoesNotShareRowsBetweenSessions(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		first := loadAccounts(t, db, db.NewSession())
		second := loadAccounts(t, db, db.NewSession())

		// assert
		if first["ann"] == second["ann"] {
			t.Error("two sessions returned the same pointer")
		}
	})
}

func TestSaveChangesWritesOnlyTheChangedColumnsAndRaisesTheVersion(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		ann := loadAccounts(t, db, session)["ann"]
		if _, err := conn.Exec(`UPDATE accounts SET owner = 'changed elsewhere' WHERE id = 1`); err != nil {
			t.Fatal(err)
		}

		// act
		ann.Balance = 120
		err := session.SaveChanges(context.Background())

		// assert
		if err != nil {
			t.Fatal(err)
		}

		row, _ := readAccount(t, conn, 1)
		if row.Balance != 120 || row.Version != 2 {
			t.Errorf("got balance %d and version %d, want 120 and 2", row.Balance, row.Version)
		}

		if row.Owner != "changed elsewhere" {
			t.Errorf("got owner %q, the unchanged column must not be written back", row.Owner)
		}

		if ann.Version != 2 {
			t.Errorf("got version %d in memory, want 2", ann.Version)
		}
	})
}

func TestSaveChangesWithoutChangesWritesNothing(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		loadAccounts(t, db, session)

		// act
		err := session.SaveChanges(context.Background())

		// assert
		if err != nil {
			t.Fatal(err)
		}

		if row, _ := readAccount(t, conn, 1); row.Version != 1 {
			t.Errorf("got version %d, want 1", row.Version)
		}
	})
}

func TestSaveChangesTwiceKeepsTrackingTheNewValues(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		ann := loadAccounts(t, db, session)["ann"]
		ann.Balance = 1
		if err := session.SaveChanges(context.Background()); err != nil {
			t.Fatal(err)
		}

		// act
		ann.Balance = 2
		err := session.SaveChanges(context.Background())

		// assert
		if err != nil {
			t.Fatal(err)
		}

		if row, _ := readAccount(t, conn, 1); row.Balance != 2 || row.Version != 3 {
			t.Errorf("got balance %d and version %d, want 2 and 3", row.Balance, row.Version)
		}
	})
}

func TestSaveChangesSeesAChangeMadeThroughAPointerField(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		accounts := loadAccounts(t, db, session)

		// act
		*accounts["bob"].Note = "gold"
		note := "new"
		accounts["ann"].Note = &note
		err := session.SaveChanges(context.Background())

		// assert
		if err != nil {
			t.Fatal(err)
		}

		bob, _ := readAccount(t, conn, 2)
		ann, _ := readAccount(t, conn, 1)
		if bob.Note == nil || *bob.Note != "gold" {
			t.Errorf("bob: got note %v, want gold", bob.Note)
		}

		if ann.Note == nil || *ann.Note != "new" {
			t.Errorf("ann: got note %v, want new", ann.Note)
		}
	})
}

func TestSaveChangesWritesANilPointerAsNull(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		bob := loadAccounts(t, db, session)["bob"]

		// act
		bob.Note = nil
		err := session.SaveChanges(context.Background())

		// assert
		if err != nil {
			t.Fatal(err)
		}

		if row, _ := readAccount(t, conn, 2); row.Note != nil {
			t.Errorf("got note %q, want NULL", *row.Note)
		}
	})
}

func TestAddInsertsTheRowAndSetsTheKeyAndTheVersion(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		created := &account{Owner: "cid", Balance: 7}

		// act
		if err := session.Add(created); err != nil {
			t.Fatal(err)
		}

		err := session.SaveChanges(context.Background())

		// assert
		if err != nil {
			t.Fatal(err)
		}

		if created.ID != 3 || created.Version != 1 {
			t.Errorf("got id %d and version %d, want 3 and 1", created.ID, created.Version)
		}

		var owner string
		if err := conn.QueryRow(`SELECT owner FROM accounts WHERE id = 3`).Scan(&owner); err != nil || owner != "cid" {
			t.Errorf("got %q and %v, want the new row", owner, err)
		}

		created.Balance = 8
		if err := session.SaveChanges(context.Background()); err != nil || created.Version != 2 {
			t.Errorf("got version %d and %v, want an update that makes it 2", created.Version, err)
		}
	})
}

func TestAddedRowIsFoundByTheNextLoadAsTheSamePointer(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		session := db.NewSession()
		created := &account{Owner: "cid"}
		if err := session.Add(created); err != nil {
			t.Fatal(err)
		}

		if err := session.SaveChanges(context.Background()); err != nil {
			t.Fatal(err)
		}

		// act
		accounts := loadAccounts(t, db, session)

		// assert
		if accounts["cid"] != created {
			t.Errorf("got %p, want %p", accounts["cid"], created)
		}
	})
}

func TestRemoveDeletesTheRow(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		bob := loadAccounts(t, db, session)["bob"]

		// act
		if err := session.Remove(bob); err != nil {
			t.Fatal(err)
		}

		err := session.SaveChanges(context.Background())

		// assert
		if err != nil {
			t.Fatal(err)
		}

		if _, found := readAccount(t, conn, 2); found {
			t.Error("the row is still there")
		}
	})
}

func TestAddThenRemoveBeforeSavingWritesNothing(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		created := &account{Owner: "cid"}
		_ = session.Add(created)

		// act
		_ = session.Remove(created)
		err := session.SaveChanges(context.Background())

		// assert
		if err != nil {
			t.Fatal(err)
		}

		var count int
		if err := conn.QueryRow(`SELECT COUNT(*) FROM accounts`).Scan(&count); err != nil || count != 2 {
			t.Errorf("got %d rows and %v, want 2", count, err)
		}
	})
}

func TestAttachTracksAnEntityThatTheSessionDidNotRead(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		known := &account{ID: 1, Owner: "ann", Balance: 100, Version: 1}
		if err := session.Attach(known); err != nil {
			t.Fatal(err)
		}

		// act
		known.Balance = 90
		err := session.SaveChanges(context.Background())

		// assert
		if err != nil {
			t.Fatal(err)
		}

		if row, _ := readAccount(t, conn, 1); row.Balance != 90 || row.Version != 2 {
			t.Errorf("got balance %d and version %d, want 90 and 2", row.Balance, row.Version)
		}
	})
}

func TestUpdateOfARowThatSomeoneChangedFails(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		first, second := db.NewSession(), db.NewSession()
		firstAnn, secondAnn := loadAccounts(t, db, first)["ann"], loadAccounts(t, db, second)["ann"]
		firstAnn.Balance = 1
		if err := first.SaveChanges(context.Background()); err != nil {
			t.Fatal(err)
		}

		// act
		secondAnn.Balance = 2
		err := second.SaveChanges(context.Background())

		// assert
		if !errors.Is(err, linq.ErrConcurrencyConflict) {
			t.Fatalf("got %v, want a concurrency conflict", err)
		}

		var conflict *linq.ConcurrencyError
		if !errors.As(err, &conflict) || conflict.Entity != "account" || conflict.Key != 1 {
			t.Errorf("got %+v, want the entity account with the key 1", conflict)
		}

		if row, _ := readAccount(t, conn, 1); row.Balance != 1 || row.Version != 2 {
			t.Errorf("got balance %d and version %d, want the first session's 1 and 2", row.Balance, row.Version)
		}

		if secondAnn.Version != 1 {
			t.Errorf("got version %d in memory, a failed save must not change it", secondAnn.Version)
		}
	})
}

func TestDeleteOfARowThatSomeoneChangedFails(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		first, second := db.NewSession(), db.NewSession()
		firstAnn, secondAnn := loadAccounts(t, db, first)["ann"], loadAccounts(t, db, second)["ann"]
		firstAnn.Balance = 1
		if err := first.SaveChanges(context.Background()); err != nil {
			t.Fatal(err)
		}

		// act
		_ = second.Remove(secondAnn)
		err := second.SaveChanges(context.Background())

		// assert
		if !errors.Is(err, linq.ErrConcurrencyConflict) {
			t.Fatalf("got %v, want a concurrency conflict", err)
		}

		if _, found := readAccount(t, conn, 1); !found {
			t.Error("the row was deleted although it had changed")
		}
	})
}

func TestUpdateOfADeletedRowFails(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		ann := loadAccounts(t, db, session)["ann"]
		if _, err := conn.Exec(`DELETE FROM accounts WHERE id = 1`); err != nil {
			t.Fatal(err)
		}

		// act
		ann.Balance = 5
		err := session.SaveChanges(context.Background())

		// assert
		if !errors.Is(err, linq.ErrConcurrencyConflict) {
			t.Errorf("got %v, want a concurrency conflict", err)
		}
	})
}

func TestEntityWithoutVersionFailsWhenItsRowIsGone(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		tags, err := session.Source[tag]().ToList(context.Background())
		if err != nil || len(tags) != 1 {
			t.Fatalf("got %v and %v", tags, err)
		}

		if _, err := conn.Exec(`DELETE FROM tags`); err != nil {
			t.Fatal(err)
		}

		// act
		tags[0].Label = "blue"
		err = session.SaveChanges(context.Background())

		// assert
		if !errors.Is(err, linq.ErrConcurrencyConflict) {
			t.Errorf("got %v, want a concurrency conflict", err)
		}
	})
}

func TestEntityWithoutVersionIsUpdatedByItsKey(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		tags, _ := session.Source[tag]().ToList(context.Background())

		// act
		tags[0].Label = "blue"
		err := session.SaveChanges(context.Background())

		// assert
		var label string
		if err != nil {
			t.Fatal(err)
		}

		if err := conn.QueryRow(`SELECT label FROM tags`).Scan(&label); err != nil || label != "blue" {
			t.Errorf("got %q and %v, want blue", label, err)
		}
	})
}

func TestFailedSaveChangesRollsBackEveryChange(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		accounts := loadAccounts(t, db, session)
		if _, err := conn.Exec(`UPDATE accounts SET version = 2 WHERE id = 2`); err != nil {
			t.Fatal(err)
		}

		// act
		accounts["ann"].Balance = 1
		accounts["bob"].Balance = 2
		err := session.SaveChanges(context.Background())

		// assert
		if !errors.Is(err, linq.ErrConcurrencyConflict) {
			t.Fatalf("got %v, want a concurrency conflict", err)
		}

		if row, _ := readAccount(t, conn, 1); row.Balance != 100 || row.Version != 1 {
			t.Errorf("ann: got balance %d and version %d, want the old 100 and 1", row.Balance, row.Version)
		}
	})
}

func TestLoadRefusesAnEntityWithoutKey(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		_, err := db.NewSession().Source[stockLevel]().ToList(context.Background())

		// assert
		if err == nil {
			t.Error("a keyless entity can't be tracked, but Load returned no error")
		}
	})
}

func TestLoadKeepsTheChangesYouMadeToATrackedRow(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		session := db.NewSession()
		ann := loadAccounts(t, db, session)["ann"]
		ann.Balance = 7

		// act
		again := loadAccounts(t, db, session)["ann"]

		// assert
		if again != ann || again.Balance != 7 {
			t.Errorf("got %p with balance %d, want %p with the unsaved 7", again, again.Balance, ann)
		}
	})
}

func TestSaveChangesRefusesAChangedKey(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		ann := loadAccounts(t, db, session)["ann"]

		// act
		ann.ID = 99
		err := session.SaveChanges(context.Background())

		// assert
		if err == nil {
			t.Error("a changed key must be refused")
		}

		if _, found := readAccount(t, conn, 1); !found {
			t.Error("the row of the old key is gone")
		}
	})
}

func TestRemoveOfAnUntrackedEntityDeletesItsRow(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()

		// act
		if err := session.Remove(&account{ID: 1, Version: 1}); err != nil {
			t.Fatal(err)
		}

		err := session.SaveChanges(context.Background())

		// assert
		if err != nil {
			t.Fatal(err)
		}

		if _, found := readAccount(t, conn, 1); found {
			t.Error("the row is still there")
		}
	})
}

func TestAttachRefusesAnEntityWithoutKey(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		err := db.NewSession().Attach(&account{Owner: "nobody"})

		// assert
		if err == nil {
			t.Error("an attached entity needs its key")
		}
	})
}

func TestAttachRefusesASecondEntityWithTheSameKey(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		session := db.NewSession()
		loadAccounts(t, db, session)

		// act
		err := session.Attach(&account{ID: 1, Version: 1})

		// assert
		if err == nil {
			t.Error("two instances of one row must not be tracked")
		}
	})
}

func TestFindReturnsTheTrackedPointerAndReadsAnUnknownRow(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		session := db.NewSession()
		first, err := session.Source[account]().Find(context.Background(), 1)
		if err != nil {
			t.Fatal(err)
		}

		// act
		second, err := session.Source[account]().Find(context.Background(), 1)

		// assert
		if err != nil || second != first || first.Owner != "ann" {
			t.Errorf("got %p, %v, want the pointer %p of ann", second, err, first)
		}
	})
}

func TestFindReturnsNotFoundForAMissingRow(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		_, err := db.NewSession().Source[account]().Find(context.Background(), 99)

		// assert
		if !errors.Is(err, linq.ErrNotFound) {
			t.Errorf("got %v, want ErrNotFound", err)
		}
	})
}

func TestFindRefusesAKeyOfTheWrongType(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		_, err := db.NewSession().Source[account]().Find(context.Background(), "1")

		// assert
		if err == nil {
			t.Error("got no error for a string key on an int key")
		}
	})
}

func TestFirstTracksTheRow(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		bob, err := session.Source[account]().Where(func(a account) bool { return a.Owner == "bob" }).First(context.Background())
		if err != nil {
			t.Fatal(err)
		}

		bob.Balance = 1

		// act
		err = session.SaveChanges(context.Background())

		// assert
		if row, _ := readAccount(t, conn, 2); err != nil || row.Balance != 1 {
			t.Errorf("got %v and balance %d, want 1", err, row.Balance)
		}
	})
}

func TestAsNoTrackingReadsCopiesThatSaveChangesIgnores(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		accounts, err := session.Source[account]().AsNoTracking().ToList(context.Background())
		if err != nil {
			t.Fatal(err)
		}

		accounts[0].Balance = 1

		// act
		err = session.SaveChanges(context.Background())

		// assert
		if row, _ := readAccount(t, conn, 1); err != nil || row.Balance != 100 {
			t.Errorf("got %v and balance %d, want 100", err, row.Balance)
		}
	})
}

func TestEveryWayOfReadingARowReturnsTheSamePointer(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		session := db.NewSession()
		fromFind, err := session.Source[account]().Find(context.Background(), 1)
		if err != nil {
			t.Fatal(err)
		}

		// act
		fromFirst, errFirst := session.Source[account]().Where(func(a account) bool { return a.Owner == "ann" }).First(context.Background())
		fromList := loadAccounts(t, db, session)["ann"]

		// assert
		if errFirst != nil || fromFirst != fromFind || fromList != fromFind {
			t.Errorf("Find %p, First %p, ToList %p, want one pointer", fromFind, fromFirst, fromList)
		}
	})
}

// documentID is a UUID like the one of github.com/google/uuid: 16 bytes that
// a driver sends as text.
type documentID [16]byte

func (id documentID) Value() (driver.Value, error) {
	text := hex.EncodeToString(id[:])

	return fmt.Sprintf("%s-%s-%s-%s-%s", text[0:8], text[8:12], text[12:16], text[16:20], text[20:]), nil
}

func (id *documentID) Scan(source any) error {
	text, _ := source.(string)
	if bytes, isBytes := source.([]byte); isBytes {
		text = string(bytes)
	}

	clean := make([]byte, 0, 32)

	for _, character := range []byte(text) {
		if character != '-' {
			clean = append(clean, character)
		}
	}

	_, err := hex.Decode(id[:], clean)

	return err
}

type document struct {
	ID       documentID `db:"id,key"`
	Title    string
	ParentID *documentID
}

var (
	firstDocumentID  = documentID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	secondDocumentID = documentID{16, 15, 14, 13, 12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1}
)

func TestUUIDKeyIsInsertedUpdatedFoundAndQueried(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		ctx := context.Background()
		writer := db.NewSession()
		parent := &document{ID: secondDocumentID, Title: "parent"}
		child := &document{ID: firstDocumentID, Title: "child", ParentID: &parent.ID}

		if err := writer.Add(parent); err != nil {
			t.Fatal(err)
		}

		if err := writer.Add(child); err != nil {
			t.Fatal(err)
		}

		if err := writer.SaveChanges(ctx); err != nil {
			t.Fatal(err)
		}

		reader := db.NewSession()

		found, err := reader.Source[document]().Find(ctx, firstDocumentID)
		if err != nil {
			t.Fatal(err)
		}

		found.Title = "renamed"

		if err := reader.SaveChanges(ctx); err != nil {
			t.Fatal(err)
		}

		queried, err := db.Source[document]().Where(func(d document) bool { return d.ID == firstDocumentID }).First(ctx)
		if err != nil {
			t.Fatal(err)
		}

		if queried.Title != "renamed" || queried.ID != firstDocumentID || queried.ParentID == nil || *queried.ParentID != secondDocumentID {
			t.Errorf("got %+v, want the renamed child of the parent", queried)
		}

		orphan, err := db.Source[document]().Where(func(d document) bool { return d.ID == secondDocumentID }).First(ctx)
		if err != nil || orphan.ParentID != nil {
			t.Errorf("got %+v and %v, want a NULL parent to read as nil", orphan, err)
		}
	})
}

func TestAddRefusesAnEmptyUUIDKey(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		err := db.NewSession().Add(&document{Title: "no id"})

		// assert
		if err == nil {
			t.Error("got no error for a UUID key that is empty")
		}
	})
}

type coupon struct {
	Code string `db:"code,key"`
	Uses int
}

func TestAddRefusesAnEmptyKeyThatTheDatabaseDoesNotNumber(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		err := db.NewSession().Add(&coupon{Uses: 1})

		// assert
		if err == nil {
			t.Error("got no error for a string key that is empty")
		}
	})
}

type job struct {
	ID        int
	Title     string
	Status    string    `default:"'new'"`
	Attempts  int       `default:"3"`
	CreatedAt time.Time `default:"now()"`
}

type receipt struct {
	ID   documentID `db:"id,key" default:"gen_random_uuid()"`
	Note string
}

func TestAddLeavesOutEmptyFieldsWithADefaultAndSaveChangesReadsThemBack(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		session := db.NewSession()
		created := &job{Title: "build"}

		if err := session.Add(created); err != nil {
			t.Fatal(err)
		}

		// act
		err := session.SaveChanges(context.Background())

		// assert
		if err != nil || created.ID == 0 || created.Status != "new" || created.Attempts != 3 || created.CreatedAt.IsZero() {
			t.Errorf("got %+v and %v, want the defaults of the database", created, err)
		}
	})
}

func TestAddWritesAFieldWithADefaultThatYouSet(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		created := &job{Title: "build", Status: "done", Attempts: 9}

		if err := session.Add(created); err != nil {
			t.Fatal(err)
		}

		// act
		err := session.SaveChanges(context.Background())

		// assert
		var status string

		var attempts int

		row := conn.QueryRow(`SELECT status, attempts FROM jobs WHERE id = ` + strconv.Itoa(created.ID))
		if scanErr := row.Scan(&status, &attempts); err != nil || scanErr != nil || status != "done" || attempts != 9 {
			t.Errorf("got %q, %d, %v, %v, want done and 9", status, attempts, err, scanErr)
		}
	})
}

func TestSaveChangesDoesNotSeeTheReadBackDefaultsAsChanges(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		created := &job{Title: "build"}
		_ = session.Add(created)
		_ = session.SaveChanges(context.Background())

		// act
		created.Title = "test"
		err := session.SaveChanges(context.Background())

		// assert
		var status string

		_ = conn.QueryRow(`SELECT status FROM jobs WHERE id = ` + strconv.Itoa(created.ID)).Scan(&status)

		if err != nil || status != "new" {
			t.Errorf("got %v and %q, want the title updated and the status as it was", err, status)
		}
	})
}

func TestAKeyWithADefaultIsGivenByTheDatabase(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		session := db.NewSession()
		created := &receipt{Note: "paid"}

		if err := session.Add(created); err != nil {
			t.Fatal(err)
		}

		// act
		err := session.SaveChanges(context.Background())

		// assert
		if strings.HasSuffix(t.Name(), "/mysql") {
			// MySQL can't return a key that it made up, so it asks you to set it.
			if err == nil {
				t.Error("got no error, want one because MySQL can't tell the key")
			}

			return
		}

		found, findErr := db.NewSession().Source[receipt]().Find(context.Background(), created.ID)
		if err != nil || created.ID == (documentID{}) || findErr != nil || found.Note != "paid" {
			t.Errorf("got %+v, %v, %v, want a key from the database", created, err, findErr)
		}
	})
}

// skipOnSQLite skips a test of something that SQLite can't do.
func skipOnSQLite(t *testing.T, reason string) {
	t.Helper()

	if strings.Contains(t.Name(), "/sqlite") || strings.Contains(t.Name(), "/rqlite") {
		t.Skip("SQLite: " + reason)
	}
}

// skipOnRqlite skips the test on rqlite, which runs a save as one batch and can't keep a transaction open.
func skipOnRqlite(t *testing.T, reason string) {
	t.Helper()

	if strings.Contains(t.Name(), "/rqlite") {
		t.Skip("rqlite: " + reason)
	}
}
