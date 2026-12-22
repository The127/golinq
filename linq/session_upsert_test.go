package linq_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/The127/golinq/linq"
)

func upsertBookmarkInSession(session *linq.Session, row *bookmark) error {
	return session.Upsert(row,
		func(b bookmark) any { return bookmarkTarget{Owner: b.Owner, URL: b.URL} },
		func(existing, incoming bookmark) bookmark {
			return bookmark{Title: incoming.Title, Hits: existing.Hits + 1, Version: existing.Version + 1}
		})
}

func insertIgnoreBookmarkInSession(session *linq.Session, row *bookmark) error {
	return session.InsertIgnore(row, func(b bookmark) any { return bookmarkTarget{Owner: b.Owner, URL: b.URL} })
}

func TestSessionUpsertWritesWhenSaveChangesRunsAndFillsTheRow(t *testing.T) {
	onEveryDatabaseWithBookmarks(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		row := bookmark{Owner: "ann", URL: "https://a.example", Title: "A", Version: 1}

		// act
		queueErr := upsertBookmarkInSession(session, &row)
		beforeSave := bookmarksOf(t, conn)
		saveErr := session.SaveChanges(context.Background())

		// assert
		found := bookmarksOf(t, conn)
		want := bookmark{ID: 1, Owner: "ann", URL: "https://a.example", Title: "A", Version: 1}

		if queueErr != nil || saveErr != nil || len(beforeSave) != 0 || len(found) != 1 || found[0] != want || row != want {
			t.Errorf("got %v and %v, %d rows before the save, %+v after it and the row %+v, want one row %+v after the save", queueErr, saveErr, len(beforeSave), found, row, want)
		}
	})
}

func TestSessionUpsertUpdatesTheRowOnAClash(t *testing.T) {
	onEveryDatabaseWithBookmarks(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		first := bookmark{Owner: "ann", URL: "https://a.example", Title: "A", Hits: 4, Version: 1}
		if _, err := upsertBookmark(db, &first); err != nil {
			t.Fatal(err)
		}

		session := db.NewSession()
		second := bookmark{Owner: "ann", URL: "https://a.example", Title: "Renamed", Version: 1}

		// act
		queueErr := upsertBookmarkInSession(session, &second)
		saveErr := session.SaveChanges(context.Background())

		// assert
		found := bookmarksOf(t, conn)
		want := bookmark{ID: first.ID, Owner: "ann", URL: "https://a.example", Title: "Renamed", Hits: 5, Version: 2}

		if queueErr != nil || saveErr != nil || len(found) != 1 || found[0] != want || second != want {
			t.Errorf("got %v and %v, %+v and the row %+v, want one row %+v that the row holds too", queueErr, saveErr, found, second, want)
		}
	})
}

func TestSessionInsertIgnoreKeepsTheRowThatExistsAndReturnsIt(t *testing.T) {
	onEveryDatabaseWithBookmarks(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		stored := bookmark{Owner: "ann", URL: "https://a.example", Title: "Kept", Version: 1}
		if _, err := insertIgnoreBookmark(db, &stored); err != nil {
			t.Fatal(err)
		}

		session := db.NewSession()
		again := bookmark{Owner: "ann", URL: "https://a.example", Title: "Ignored", Version: 1}

		// act
		queueErr := insertIgnoreBookmarkInSession(session, &again)
		saveErr := session.SaveChanges(context.Background())

		// assert
		found := bookmarksOf(t, conn)
		if queueErr != nil || saveErr != nil || len(found) != 1 || found[0].Title != "Kept" || again != found[0] {
			t.Errorf("got %v and %v, %+v and the row %+v, want the kept row", queueErr, saveErr, found, again)
		}
	})
}

func TestSessionUpsertRefusesATargetThatNoUniqueIndexHasWhenItIsQueued(t *testing.T) {
	onEveryDatabaseWithBookmarks(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		session := db.NewSession()
		row := bookmark{Owner: "ann", URL: "https://a.example", Title: "A", Version: 1}

		// act
		err := session.InsertIgnore(&row, func(b bookmark) any { return struct{ Title string }{Title: b.Title} })

		// assert
		if err == nil || !strings.Contains(err.Error(), "Title") {
			t.Errorf("got %v, want an error that names Title", err)
		}
	})
}

func TestSessionUpsertRunsAfterTheInsertsAndRollsBackWithThem(t *testing.T) {
	onEveryDatabaseWithBookmarks(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		skipOnRqlite(t, "a SavedInterceptor runs before the batch, and it is refused for an upsert, whose row is filled after the batch")

		// arrange
		refused := errors.New("refused")
		db.OnSaved(func(context.Context, *linq.SaveContext) error { return refused })

		session := db.NewSession()
		row := bookmark{Owner: "ann", URL: "https://a.example", Title: "A", Version: 1}

		if err := upsertBookmarkInSession(session, &row); err != nil {
			t.Fatal(err)
		}

		// act
		err := session.SaveChanges(context.Background())

		// assert
		found := bookmarksOf(t, conn)
		if !errors.Is(err, refused) || len(found) != 0 || row.ID != 0 {
			t.Errorf("got %v, %+v and the row %+v, want the refusal, no row in the table and the row as it was passed", err, found, row)
		}
	})
}

func TestSessionUpsertShowsInTheChangesOfAnInterceptor(t *testing.T) {
	onEveryDatabaseWithBookmarks(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		skipOnRqlite(t, "a SavedInterceptor runs before the batch, and it is refused for an upsert, whose row is filled after the batch")

		// arrange
		var kinds []linq.ChangeKind

		db.OnSaved(func(_ context.Context, save *linq.SaveContext) error {
			for _, change := range save.Changes {
				kinds = append(kinds, change.Kind)
			}

			return nil
		})

		session := db.NewSession()
		upserted := bookmark{Owner: "ann", URL: "https://a.example", Title: "A", Version: 1}
		ignored := bookmark{Owner: "bob", URL: "https://b.example", Title: "B", Version: 1}

		if err := upsertBookmarkInSession(session, &upserted); err != nil {
			t.Fatal(err)
		}

		if err := insertIgnoreBookmarkInSession(session, &ignored); err != nil {
			t.Fatal(err)
		}

		// act
		err := session.SaveChanges(context.Background())

		// assert
		if err != nil || len(kinds) != 2 || kinds[0] != linq.ChangeUpsert || kinds[1] != linq.ChangeInsertIgnore {
			t.Errorf("got %v and the kinds %v, want an upsert and an insert ignore", err, kinds)
		}
	})
}

func TestSessionUpsertsAtTheSameTimeLeaveOneRowAndLoseNoCount(t *testing.T) {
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

				session := db.NewSession()
				row := bookmark{Owner: "ann", URL: "https://a.example", Title: "A", Version: 1}

				if err := upsertBookmarkInSession(session, &row); err != nil {
					failures <- err

					return
				}

				if err := session.SaveChanges(context.Background()); err != nil {
					failures <- err
				}
			}()
		}

		wait.Wait()
		close(failures)

		// assert
		found := bookmarksOf(t, conn)
		for err := range failures {
			t.Errorf("a session failed: %v", err)
		}

		if len(found) != 1 || found[0].Hits != callers-1 || found[0].Version != callers {
			t.Errorf("got %+v, want one row that the first session inserted and the other %d raised", found, callers-1)
		}
	})
}
