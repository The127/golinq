package linq_test

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/The127/golinq/linq"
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
		skipOnRqlite(t, "it can't keep a transaction open between statements")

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
		skipOnRqlite(t, "it can't keep a transaction open between statements")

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
		skipOnRqlite(t, "it can't keep a transaction open between statements")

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
		skipOnRqlite(t, "it can't keep a transaction open between statements")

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
		skipOnRqlite(t, "it can't keep a transaction open between statements")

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
		skipOnRqlite(t, "it can't keep a transaction open between statements")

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
		skipOnRqlite(t, "it can't keep a transaction open between statements")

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

func isolationOf(ctx context.Context, t *testing.T, tx *linq.DB, query string) string {
	t.Helper()

	// The statement returns one row that the tag struct can hold.
	found, err := tx.FromSQL[tag](query).First(ctx)
	if err != nil {
		t.Fatal(err)
	}

	return found.Label
}

func TestATransactionTakesAnIsolationLevel(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		skipOnSQLite(t, "it has no isolation levels to read back")

		query := `SELECT 1 AS id, current_setting('transaction_isolation') AS label`
		if strings.Contains(t.Name(), "mysql") {
			// The variable shows the level of the session. The level of this transaction is in the list of transactions.
			query = `SELECT 1 AS id, (SELECT trx_isolation_level FROM information_schema.innodb_trx WHERE trx_mysql_thread_id = CONNECTION_ID()) AS label`
		}

		var level string

		err := db.Transaction(context.Background(), func(ctx context.Context, tx *linq.DB) error {
			// MySQL lists a transaction once it has read a table.
			_, _ = tx.Source[tag]().CountRows(ctx)
			level = isolationOf(ctx, t, tx, query)
			return nil
		}, linq.WithIsolation(sql.LevelSerializable))

		if err != nil || !strings.EqualFold(strings.ReplaceAll(level, "-", " "), "serializable") {
			t.Errorf("got %q and %v", level, err)
		}
	})
}

func TestAReadOnlyTransactionRefusesAWrite(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		skipOnSQLite(t, "the driver can't make a transaction read only")

		var read int

		err := db.Transaction(context.Background(), func(ctx context.Context, tx *linq.DB) error {
			read, _ = tx.Source[tag]().CountRows(ctx)

			return addTag(ctx, tx, "green")
		}, linq.ReadOnly())

		if err == nil || read != 1 || countTags(t, conn) != 1 {
			t.Errorf("got %v, read %d and %d tags, want the write to fail", err, read, countTags(t, conn))
		}
	})
}

func TestANestedTransactionTakesNoOptions(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		skipOnRqlite(t, "it can't keep a transaction open between statements")

		var nested error

		_ = db.Transaction(context.Background(), func(ctx context.Context, tx *linq.DB) error {
			nested = tx.Transaction(ctx, func(context.Context, *linq.DB) error { return nil }, linq.ReadOnly())

			return nil
		})

		if nested == nil || !strings.Contains(nested.Error(), "nested") {
			t.Errorf("got %v, want an error that says a nested transaction takes no options", nested)
		}
	})
}

func TestMigrateRefusesToRunInATransaction(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		skipOnRqlite(t, "it can't keep a transaction open between statements")

		var migrated error

		_ = db.Transaction(context.Background(), func(ctx context.Context, tx *linq.DB) error {
			migrated = tx.Migrate(ctx)
			return nil
		})

		if migrated == nil || !strings.Contains(migrated.Error(), "transaction") {
			t.Errorf("got %v", migrated)
		}
	})
}

func TestARolledBackNestedTransactionLeavesTheSessionReadyToSaveAgain(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		skipOnRqlite(t, "it can't keep a transaction open between statements")

		var (
			nested      error
			keyInside   int
			keyAfter    int
			addedInside = &tag{Label: "green"}
		)

		err := db.Transaction(context.Background(), func(ctx context.Context, tx *linq.DB) error {
			session := tx.NewSession()
			_ = session.Add(addedInside)

			nested = tx.Transaction(ctx, func(ctx context.Context, _ *linq.DB) error {
				if err := session.SaveChanges(ctx); err != nil {
					return err
				}

				keyInside = addedInside.ID

				return errStop
			})
			keyAfter = addedInside.ID

			// The insert was rolled back, so the session has it to do again.
			return session.SaveChanges(ctx)
		})

		if !errors.Is(nested, errStop) || err != nil || keyInside == 0 || keyAfter != 0 || addedInside.ID == 0 || countTags(t, conn) != 2 {
			t.Errorf("got %v and %v, key %d inside and %d after, %d tags", nested, err, keyInside, keyAfter, countTags(t, conn))
		}
	})
}

func TestSessionsOfOneTransactionCanSaveFromSeveralGoroutines(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		skipOnRqlite(t, "it can't keep a transaction open between statements")

		err := db.Transaction(context.Background(), func(ctx context.Context, tx *linq.DB) error {
			var group sync.WaitGroup

			failures := make(chan error, 8)

			for index := range 8 {
				group.Add(1)

				go func() {
					defer group.Done()

					failures <- addTag(ctx, tx, "tag"+strconv.Itoa(index))
				}()
			}

			group.Wait()
			close(failures)

			return errors.Join(slices.Collect(func(yield func(error) bool) {
				for failure := range failures {
					if failure != nil && !yield(failure) {
						return
					}
				}
			})...)
		})

		if err != nil || countTags(t, conn) != 9 {
			t.Errorf("got %v and %d tags, want the eight saves and the one from before", err, countTags(t, conn))
		}
	})
}
