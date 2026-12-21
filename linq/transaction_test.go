package linq_test

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"

	"golinq/linq"
)

func countTags(t *testing.T, conn *sql.DB) int {
	t.Helper()

	var count int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM tags`).Scan(&count); err != nil {
		t.Fatal(err)
	}

	return count
}

func addTag(ctx context.Context, tx *linq.DB, label string) error {
	session := tx.NewSession()
	if err := session.Add(&tag{Label: label}); err != nil {
		return err
	}

	return session.SaveChanges(ctx)
}

var errStop = errors.New("stop")

func TestSeveralSavesInATransactionCommitTogether(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		ctx := context.Background()
		var seenInside, seenOutside int

		err := db.Transaction(ctx, func(ctx context.Context, tx *linq.DB) error {
			if err := addTag(ctx, tx, "green"); err != nil {
				return err
			}

			if err := addTag(ctx, tx, "blue"); err != nil {
				return err
			}

			seenInside, _ = tx.Source[tag]().CountRows(ctx)
			seenOutside = countTags(t, conn)

			return nil
		})

		if err != nil || seenInside != 3 || seenOutside != 1 || countTags(t, conn) != 3 {
			t.Errorf("got %v, %d inside and %d outside before the commit, %d after", err, seenInside, seenOutside, countTags(t, conn))
		}
	})
}

func TestAnErrorRollsBackEverySaveOfTheTransaction(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		err := db.Transaction(context.Background(), func(ctx context.Context, tx *linq.DB) error {
			if err := addTag(ctx, tx, "green"); err != nil {
				return err
			}

			return errStop
		})

		if !errors.Is(err, errStop) || countTags(t, conn) != 1 {
			t.Errorf("got %v and %d tags, want the error and the one tag from before", err, countTags(t, conn))
		}
	})
}

func TestAPanicRollsBackTheTransactionAndGoesOn(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		var recovered any

		func() {
			defer func() { recovered = recover() }()

			_ = db.Transaction(context.Background(), func(ctx context.Context, tx *linq.DB) error {
				_ = addTag(ctx, tx, "green")
				panic("boom")
			})
		}()

		if recovered != "boom" || countTags(t, conn) != 1 {
			t.Errorf("got %v and %d tags", recovered, countTags(t, conn))
		}
	})
}

func TestAFailedSaveInATransactionLeavesItUsable(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		if err := db.Apply(ticketConfiguration{}); err != nil {
			t.Fatal(err)
		}

		var failed error

		err := db.Transaction(context.Background(), func(ctx context.Context, tx *linq.DB) error {
			if err := addTag(ctx, tx, "green"); err != nil {
				return err
			}

			bad := tx.NewSession()
			_ = bad.Add(&ticket{Price: -1})
			failed = bad.SaveChanges(ctx)

			return addTag(ctx, tx, "blue")
		})

		var tickets int
		_ = conn.QueryRow(`SELECT COUNT(*) FROM tickets`).Scan(&tickets)

		if !errors.Is(failed, linq.ErrCheckViolation) || err != nil || countTags(t, conn) != 3 || tickets != 0 {
			t.Errorf("got %v and %v, %d tags and %d tickets, want the later saves to work", failed, err, countTags(t, conn), tickets)
		}
	})
}

func TestANestedTransactionRollsBackToItsStart(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		var inner error

		err := db.Transaction(context.Background(), func(ctx context.Context, tx *linq.DB) error {
			if err := addTag(ctx, tx, "green"); err != nil {
				return err
			}

			inner = tx.Transaction(ctx, func(ctx context.Context, nested *linq.DB) error {
				_ = addTag(ctx, nested, "blue")
				return errStop
			})

			return nil
		})

		if !errors.Is(inner, errStop) || err != nil || countTags(t, conn) != 2 {
			t.Errorf("got %v and %v, %d tags, want green kept and blue gone", inner, err, countTags(t, conn))
		}
	})
}

func TestCommittedInterceptorsRunAfterTheTransactionCommits(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		var visibleWhenCalled []int

		db.OnCommitted(func(context.Context, *linq.SaveContext) {
			visibleWhenCalled = append(visibleWhenCalled, countTags(t, conn))
		})

		_ = db.Transaction(context.Background(), func(ctx context.Context, tx *linq.DB) error {
			if err := addTag(ctx, tx, "green"); err != nil {
				return err
			}

			return addTag(ctx, tx, "blue")
		})
		_ = db.Transaction(context.Background(), func(ctx context.Context, tx *linq.DB) error {
			_ = addTag(ctx, tx, "red")
			return errStop
		})

		if !slices.Equal(visibleWhenCalled, []int{3, 3}) {
			t.Errorf("got %v, want one call for each save of the committed transaction, after the commit, and none for the rolled back one", visibleWhenCalled)
		}
	})
}

func TestASessionOfATransactionReadsItsOwnWrites(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		var found []*tag

		err := db.Transaction(context.Background(), func(ctx context.Context, tx *linq.DB) error {
			if _, err := tx.Source[tag]().ExecuteUpdate(ctx, func(g tag) tag { return tag{Label: "changed"} }); err != nil {
				return err
			}

			var err error
			found, err = tx.NewSession().Source[tag]().Where(func(g tag) bool { return g.Label == "changed" }).ToList(ctx)

			return err
		})

		if err != nil || len(found) != 1 {
			t.Errorf("got %v and %v", found, err)
		}
	})
}
