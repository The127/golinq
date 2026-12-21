package linq_test

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/The127/golinq/linq"
)

// The accounts of onEveryDatabase are ann (id 1) and bob (id 2). The tests lock by id, because MySQL
// also locks the other rows that it scans when the condition has no index.

func onLockingDatabase(t *testing.T, test func(t *testing.T, db *linq.DB)) {
	t.Helper()

	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		skipOnSQLite(t, "it has no row locks")

		test(t, db)
	})
}

func TestARowLockIsWrittenAfterThePaging(t *testing.T) {
	for provider, wants := range map[string][]string{
		"postgres": {" LIMIT 1 FOR UPDATE", " FOR SHARE", " FOR UPDATE NOWAIT", " FOR SHARE SKIP LOCKED"},
		"mysql":    {" LIMIT 1 FOR UPDATE", " FOR SHARE", " FOR UPDATE NOWAIT", " FOR SHARE SKIP LOCKED"},
	} {
		t.Run(provider, func(t *testing.T) {
			// arrange
			db := linq.Open(nil, sessionDialects[provider])
			queries := []linq.Query[account]{
				db.Source[account]().Take(1).ForUpdate(),
				db.Source[account]().ForShare(),
				db.Source[account]().ForUpdate().NoWait(),
				db.Source[account]().ForShare().SkipLocked(),
			}

			for index, query := range queries {
				// act
				statement, _, err := query.ToSQL()

				// assert
				if err != nil || !strings.HasSuffix(statement, wants[index]) {
					t.Errorf("got %s (%v), want it to end with %s", statement, err, wants[index])
				}
			}
		})
	}
}

func TestSQLiteRefusesARowLock(t *testing.T) {
	// arrange
	db := linq.Open(nil, sessionDialects["sqlite"])

	// act
	_, _, err := db.Source[account]().ForUpdate().ToSQL()

	// assert
	if err == nil || !strings.Contains(err.Error(), "row lock") {
		t.Errorf("got %v, want an error that says row lock", err)
	}
}

func TestNoWaitAndSkipLockedNeedALock(t *testing.T) {
	// arrange
	db := linq.Open(nil, sessionDialects["postgres"])

	// act
	_, _, noWaitErr := db.Source[account]().NoWait().ToSQL()
	_, _, skipErr := db.Source[account]().SkipLocked().ToSQL()

	// assert
	if noWaitErr == nil || !strings.Contains(noWaitErr.Error(), "ForUpdate") || skipErr == nil {
		t.Errorf("got %v and %v, want errors that name ForUpdate", noWaitErr, skipErr)
	}
}

func TestSkipLockedLeavesOutTheRowsThatAnotherTransactionLocked(t *testing.T) {
	onLockingDatabase(t, func(t *testing.T, db *linq.DB) {
		// arrange
		ctx := context.Background()

		var seen []string

		// act
		err := db.Transaction(ctx, func(ctx context.Context, tx *linq.DB) error {
			if _, err := tx.Source[account]().Where(func(a account) bool { return a.ID == 1 }).ForUpdate().ToList(ctx); err != nil {
				return err
			}

			// The outer db uses another connection, so this is another transaction.
			return db.Transaction(ctx, func(ctx context.Context, other *linq.DB) error {
				free, err := other.Source[account]().OrderBy(func(a account) any { return a.ID }).ForUpdate().SkipLocked().ToList(ctx)
				for _, row := range free {
					seen = append(seen, row.Owner)
				}

				return err
			})
		})

		// assert
		if err != nil || !slices.Equal(seen, []string{"bob"}) {
			t.Errorf("got %v (%v), want bob only", seen, err)
		}
	})
}

func TestNoWaitFailsOnARowThatAnotherTransactionLocked(t *testing.T) {
	onLockingDatabase(t, func(t *testing.T, db *linq.DB) {
		// arrange
		ctx := context.Background()

		// act
		err := db.Transaction(ctx, func(ctx context.Context, tx *linq.DB) error {
			if _, err := tx.Source[account]().Where(func(a account) bool { return a.ID == 1 }).ForUpdate().ToList(ctx); err != nil {
				return err
			}

			return db.Transaction(ctx, func(ctx context.Context, other *linq.DB) error {
				_, err := other.Source[account]().Where(func(a account) bool { return a.ID == 1 }).ForUpdate().NoWait().ToList(ctx)

				return err
			})
		})

		// assert
		if !errors.Is(err, linq.ErrLockTimeout) {
			t.Errorf("got %v, want ErrLockTimeout", err)
		}
	})
}

func TestACountOrAnExistsLeavesTheLockOut(t *testing.T) {
	onLockingDatabase(t, func(t *testing.T, db *linq.DB) {
		// arrange
		ctx := context.Background()

		// act
		count, countErr := db.Source[account]().ForUpdate().CountRows(ctx)
		exists, existsErr := db.Source[account]().ForUpdate().Exists(ctx)
		total, totalErr := db.Source[account]().ForUpdate().SumOf(ctx, func(a account) int { return a.Balance })

		// assert
		if countErr != nil || count != 2 || existsErr != nil || !exists || totalErr != nil || total != 150 {
			t.Errorf("got %d (%v), %v (%v) and %d (%v)", count, countErr, exists, existsErr, total, totalErr)
		}
	})
}

func TestASetCanLockItsRows(t *testing.T) {
	onLockingDatabase(t, func(t *testing.T, db *linq.DB) {
		// act
		found, err := db.NewSession().Source[account]().Where(func(a account) bool { return a.Owner == "bob" }).ForUpdate().First(context.Background())

		// assert
		if err != nil || found.Owner != "bob" {
			t.Errorf("got %+v (%v)", found, err)
		}
	})
}

func TestARowLockCantGoIntoASetOperation(t *testing.T) {
	// arrange
	db := linq.Open(nil, sessionDialects["postgres"])

	// act
	_, _, left := db.Source[account]().ForUpdate().Union(db.Source[account]()).ToSQL()
	_, _, right := db.Source[account]().Union(db.Source[account]().ForShare()).ToSQL()

	// assert
	if left == nil || !strings.Contains(left.Error(), "lock") || right == nil || !strings.Contains(right.Error(), "lock") {
		t.Errorf("got %v and %v, want errors about the lock", left, right)
	}
}
