package linq_test

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"testing"

	"github.com/The127/golinq/linq"
)

type bookmark struct {
	ID      int
	Owner   string
	URL     string
	Title   string
	Hits    int
	Version int
}

type bookmarkConfiguration struct{}

func (bookmarkConfiguration) Configure(builder *linq.EntityBuilder[bookmark]) {
	builder.HasIndex(func(b bookmark) any { return bookmarkTarget{Owner: b.Owner, URL: b.URL} }).IsUnique()
}

// bookmarkTarget names the fields of the unique index of a bookmark.
type bookmarkTarget struct{ Owner, URL string }

func onEveryDatabaseWithBookmarks(t *testing.T, test func(t *testing.T, db *linq.DB, conn *sql.DB)) {
	t.Helper()

	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		if err := db.Apply(bookmarkConfiguration{}); err != nil {
			t.Fatal(err)
		}

		test(t, db, conn)
	})
}

func upsertBookmark(db *linq.DB, row *bookmark) (int64, error) {
	return db.Source[bookmark]().Upsert(context.Background(), row,
		func(b bookmark) any { return bookmarkTarget{Owner: b.Owner, URL: b.URL} },
		func(existing, incoming bookmark) bookmark {
			return bookmark{Title: incoming.Title, Hits: existing.Hits + 1, Version: existing.Version + 1}
		})
}

func insertIgnoreBookmark(db *linq.DB, row *bookmark) (int64, error) {
	return db.Source[bookmark]().InsertIgnore(context.Background(), row, func(b bookmark) any { return bookmarkTarget{Owner: b.Owner, URL: b.URL} })
}

func bookmarksOf(t *testing.T, conn *sql.DB) []bookmark {
	t.Helper()

	rows, err := conn.Query(`SELECT id, owner, url, title, hits, version FROM bookmarks ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	var found []bookmark

	for rows.Next() {
		var row bookmark
		if err := rows.Scan(&row.ID, &row.Owner, &row.URL, &row.Title, &row.Hits, &row.Version); err != nil {
			t.Fatal(err)
		}

		found = append(found, row)
	}

	return found
}

func TestUpsertInsertsARowThatIsNew(t *testing.T) {
	onEveryDatabaseWithBookmarks(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		row := bookmark{Owner: "ann", URL: "https://a.example", Title: "A", Version: 1}

		// act
		written, err := upsertBookmark(db, &row)

		// assert
		found := bookmarksOf(t, conn)
		if err != nil || written != 1 || len(found) != 1 || found[0] != (bookmark{ID: 1, Owner: "ann", URL: "https://a.example", Title: "A", Version: 1}) || row != found[0] {
			t.Errorf("got %d (%v), %+v and the row %+v", written, err, found, row)
		}
	})
}

func TestUpsertUpdatesTheRowOnAClashAndReturnsTheStoredRow(t *testing.T) {
	onEveryDatabaseWithBookmarks(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		first := bookmark{Owner: "ann", URL: "https://a.example", Title: "A", Hits: 4, Version: 1}
		if _, err := upsertBookmark(db, &first); err != nil {
			t.Fatal(err)
		}

		second := bookmark{Owner: "ann", URL: "https://a.example", Title: "Renamed", Version: 1}

		// act
		written, err := upsertBookmark(db, &second)

		// assert
		found := bookmarksOf(t, conn)
		want := bookmark{ID: first.ID, Owner: "ann", URL: "https://a.example", Title: "Renamed", Hits: 5, Version: 2}

		if err != nil || written != 1 || len(found) != 1 || found[0] != want || second != want {
			t.Errorf("got %d (%v), %+v and the row %+v, want one row %+v that the row holds too, with the id of the first insert", written, err, found, second, want)
		}
	})
}

func TestInsertIgnoreKeepsTheRowThatExistsAndReturnsIt(t *testing.T) {
	onEveryDatabaseWithBookmarks(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		stored := bookmark{Owner: "ann", URL: "https://a.example", Title: "Kept", Version: 1}

		if written, err := insertIgnoreBookmark(db, &stored); err != nil || written != 1 {
			t.Fatalf("got %d and %v, want the first insert to write one row", written, err)
		}

		again := bookmark{Owner: "ann", URL: "https://a.example", Title: "Ignored", Version: 1}

		// act
		written, err := insertIgnoreBookmark(db, &again)

		// assert
		found := bookmarksOf(t, conn)
		if err != nil || written != 0 || len(found) != 1 || found[0].Title != "Kept" || again != found[0] {
			t.Errorf("got %d (%v), %+v and the row %+v, want the kept row and no row written", written, err, found, again)
		}
	})
}

func TestUpsertRefusesATargetThatNoUniqueIndexHas(t *testing.T) {
	onEveryDatabaseWithBookmarks(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		row := bookmark{Owner: "ann", URL: "https://a.example", Title: "A", Version: 1}

		// act
		_, err := db.Source[bookmark]().InsertIgnore(context.Background(), &row, func(b bookmark) any { return b.Title })

		// assert
		if err == nil || !strings.Contains(err.Error(), "unique") {
			t.Errorf("got %v, want an error that says no unique index has the Title field", err)
		}
	})
}

func TestUpsertRefusesAnUpdateThatSetsTheTarget(t *testing.T) {
	onEveryDatabaseWithBookmarks(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		row := bookmark{Owner: "ann", URL: "https://a.example", Title: "A", Version: 1}

		// act
		_, err := db.Source[bookmark]().Upsert(context.Background(), &row,
			func(b bookmark) any { return bookmarkTarget{Owner: b.Owner, URL: b.URL} },
			func(_, incoming bookmark) bookmark { return bookmark{URL: incoming.URL} })

		// assert
		if err == nil || !strings.Contains(err.Error(), "URL") {
			t.Errorf("got %v, want an error that says the update can't set URL", err)
		}
	})
}

func TestUpsertsAtTheSameTimeLeaveOneRowAndLoseNoCount(t *testing.T) {
	onEveryDatabaseWithBookmarks(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		if strings.HasSuffix(t.Name(), "/sqlite") {
			t.Skip("SQLite takes one writer at a time, so the callers wait for each other")
		}

		// arrange
		const callers = 8

		var wait sync.WaitGroup

		failures := make(chan error, callers)

		// act
		for range callers {
			wait.Add(1)

			go func() {
				defer wait.Done()

				row := bookmark{Owner: "ann", URL: "https://a.example", Title: "A", Version: 1}
				if _, err := upsertBookmark(db, &row); err != nil {
					failures <- err
				}
			}()
		}

		wait.Wait()
		close(failures)

		// assert
		found := bookmarksOf(t, conn)
		for err := range failures {
			t.Errorf("an upsert failed: %v", err)
		}

		if len(found) != 1 || found[0].Hits != callers-1 || found[0].Version != callers {
			t.Errorf("got %+v, want one row that the first caller inserted and the other %d raised", found, callers-1)
		}
	})
}
