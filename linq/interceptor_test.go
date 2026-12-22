package linq_test

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"testing"

	"github.com/The127/golinq/linq"
)

func countRows(t *testing.T, conn *sql.DB, table string) int {
	t.Helper()

	var count int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&count); err != nil {
		t.Fatal(err)
	}

	return count
}

func TestSavingSeesTheInsertsUpdatesAndDeletesWithTheirOldValues(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		var seen []linq.Change

		db.OnSaving(func(_ context.Context, save *linq.SaveContext) error {
			seen = append(seen, save.Changes...)
			return nil
		})

		session := db.NewSession()
		accounts := loadAccounts(t, db, session)
		accounts["ann"].Balance = 1
		_ = session.Remove(accounts["bob"])
		created := &account{Owner: "cid"}
		_ = session.Add(created)

		// act
		err := session.SaveChanges(context.Background())

		// assert
		if err != nil || len(seen) != 3 {
			t.Fatalf("got %v and %d changes, want an insert, an update and a delete", err, len(seen))
		}

		insert, update, remove := seen[0], seen[1], seen[2]
		_, oldAnn, isAccount := linq.As[account](update)

		if insert.Kind != linq.ChangeInsert || insert.Old != nil || update.Kind != linq.ChangeUpdate || remove.Kind != linq.ChangeDelete ||
			!isAccount || oldAnn.Balance != 100 || update.Table != "accounts" {
			t.Errorf("got %+v, %+v and %+v", insert, update, remove)
		}

		if !update.Changed("Balance") || update.Changed("Owner") || !insert.Changed("Owner") || update.Changed("Nope") {
			t.Error("Changed says the wrong fields changed")
		}
	})
}

func TestSavingCanChangeAnEntityAndAddAnother(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		rounds := 0

		db.OnSaving(func(_ context.Context, save *linq.SaveContext) error {
			rounds = save.Round

			for _, change := range save.Changes {
				if created, _, isAccount := linq.As[account](change); isAccount && change.Kind == linq.ChangeInsert {
					created.Balance = 77

					if err := save.Session.Add(&tag{Label: "audit " + created.Owner}); err != nil {
						return err
					}
				}
			}

			return nil
		})

		session := db.NewSession()
		created := &account{Owner: "cid"}
		_ = session.Add(created)

		// act
		err := session.SaveChanges(context.Background())

		// assert
		row, _ := readAccount(t, conn, created.ID)
		if err != nil || row.Balance != 77 || countRows(t, conn, "tags") != 2 || rounds != 2 {
			t.Errorf("got %v, balance %d, %d tags and %d rounds, want the changed balance, the audit tag and a second round for it", err, row.Balance, countRows(t, conn, "tags"), rounds)
		}
	})
}

func TestSavingErrorWritesNothing(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		refused := errors.New("refused")
		db.OnSaving(func(context.Context, *linq.SaveContext) error { return refused })

		session := db.NewSession()
		_ = session.Add(&account{Owner: "cid"})

		// act
		err := session.SaveChanges(context.Background())

		// assert
		if !errors.Is(err, refused) || countRows(t, conn, "accounts") != 2 {
			t.Errorf("got %v and %d accounts, want the error and no insert", err, countRows(t, conn, "accounts"))
		}
	})
}

func TestSavingThatAddsAnEntityEachRoundStops(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		db.OnSaving(func(_ context.Context, save *linq.SaveContext) error {
			return save.Session.Add(&tag{Label: "again"})
		})

		session := db.NewSession()
		_ = session.Add(&tag{Label: "first"})

		// act
		err := session.SaveChanges(context.Background())

		// assert
		if err == nil || countRows(t, conn, "tags") != 1 {
			t.Errorf("got %v and %d tags, want an error and nothing written", err, countRows(t, conn, "tags"))
		}
	})
}

func TestSavedSeesTheGeneratedKeyAndCanRunStatements(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		skipOnRqlite(t, "a Saved interceptor can't see the keys that the database gives before the batch is sent")

		// arrange
		var keySeen, versionSeen int

		db.OnSaved(func(ctx context.Context, save *linq.SaveContext) error {
			for _, change := range save.Changes {
				if created, _, isAccount := linq.As[account](change); isAccount {
					keySeen, versionSeen = created.ID, created.Version
					_, err := save.Tx.ExecContext(ctx, `INSERT INTO tags (label) VALUES ('account `+strconv.Itoa(created.ID)+`')`)

					return err
				}
			}

			return nil
		})

		session := db.NewSession()
		created := &account{Owner: "cid"}
		_ = session.Add(created)

		// act
		err := session.SaveChanges(context.Background())

		// assert
		if err != nil || keySeen == 0 || keySeen != created.ID || versionSeen != 1 || countRows(t, conn, "tags") != 2 {
			t.Errorf("got %v, key %d, version %d and %d tags", err, keySeen, versionSeen, countRows(t, conn, "tags"))
		}
	})
}

func TestSavedErrorRollsBackAndPutsTheGeneratedValuesBack(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		skipOnRqlite(t, "a Saved interceptor can't see the keys that the database gives before the batch is sent")

		// arrange
		refused := errors.New("refused")
		db.OnSaved(func(context.Context, *linq.SaveContext) error { return refused })

		session := db.NewSession()
		accounts := loadAccounts(t, db, session)
		accounts["ann"].Balance = 5
		created := &account{Owner: "cid"}
		_ = session.Add(created)

		// act
		err := session.SaveChanges(context.Background())

		// assert
		ann, _ := readAccount(t, conn, accounts["ann"].ID)
		if !errors.Is(err, refused) || countRows(t, conn, "accounts") != 2 || ann.Balance != 100 {
			t.Fatalf("got %v, %d accounts and balance %d, want a rollback", err, countRows(t, conn, "accounts"), ann.Balance)
		}

		if created.ID != 0 || created.Version != 0 || accounts["ann"].Version != 1 {
			t.Errorf("got ID %d, version %d and %d, want the values from before the save", created.ID, created.Version, accounts["ann"].Version)
		}
	})
}

func TestSavedErrorLetsYouSaveAgainWhenTheInterceptorIsFine(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		skipOnRqlite(t, "a Saved interceptor can't see the keys that the database gives before the batch is sent")

		// arrange
		failing := true
		db.OnSaved(func(context.Context, *linq.SaveContext) error {
			if failing {
				return errors.New("not now")
			}

			return nil
		})

		session := db.NewSession()
		created := &account{Owner: "cid"}
		_ = session.Add(created)
		_ = session.SaveChanges(context.Background())
		failing = false

		// act
		err := session.SaveChanges(context.Background())

		// assert
		if err != nil || created.ID == 0 || countRows(t, conn, "accounts") != 3 {
			t.Errorf("got %v, ID %d and %d accounts, want the account saved the second time", err, created.ID, countRows(t, conn, "accounts"))
		}
	})
}

func TestCommittedRunsAfterTheCommitAndNotOnFailure(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		var committedKeys []int

		db.OnCommitted(func(_ context.Context, save *linq.SaveContext) {
			for _, change := range save.Changes {
				if created, _, isAccount := linq.As[account](change); isAccount {
					committedKeys = append(committedKeys, created.ID)
				}
			}
		})

		good := db.NewSession()
		created := &account{Owner: "cid"}
		_ = good.Add(created)

		// act
		err := good.SaveChanges(context.Background())

		bad := db.NewSession()
		_ = bad.Add(&account{Owner: "dan"})
		_, _ = conn.Exec(`DROP TABLE accounts`)
		failed := bad.SaveChanges(context.Background())

		// assert
		if err != nil || failed == nil || len(committedKeys) != 1 || committedKeys[0] != created.ID {
			t.Errorf("got %v, %v and %v, want one call, for the save that worked", err, failed, committedKeys)
		}
	})
}

type recordingInterceptor struct{ phases []string }

func (recorder *recordingInterceptor) Saving(context.Context, *linq.SaveContext) error {
	recorder.phases = append(recorder.phases, "saving")
	return nil
}

func (recorder *recordingInterceptor) Saved(context.Context, *linq.SaveContext) error {
	recorder.phases = append(recorder.phases, "saved")
	return nil
}

func (recorder *recordingInterceptor) Committed(context.Context, *linq.SaveContext) {
	recorder.phases = append(recorder.phases, "committed")
}

func TestAnInterceptorTypeRunsEachPhaseInOrder(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		skipOnRqlite(t, "a Saved interceptor can't see the keys that the database gives before the batch is sent")

		// arrange
		recorder := &recordingInterceptor{}
		if err := db.Intercept(recorder); err != nil {
			t.Fatal(err)
		}

		session := db.NewSession()
		_ = session.Add(&tag{Label: "x"})

		// act
		err := session.SaveChanges(context.Background())

		// assert
		if err != nil || len(recorder.phases) != 3 || recorder.phases[0] != "saving" || recorder.phases[1] != "saved" || recorder.phases[2] != "committed" {
			t.Errorf("got %v and %v, want saving, saved and committed once each, in order", err, recorder.phases)
		}
	})
}

func TestInterceptRefusesAValueThatIsNotAnInterceptor(t *testing.T) {
	db := linq.Open(nil, sessionDialects["postgres"])

	if err := db.Intercept(struct{}{}); err == nil {
		t.Error("got no error for a value without a Saving, Saved or Committed method")
	}
}

func TestInterceptorsDoNotRunWhenThereIsNothingToSave(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		called := false

		db.OnSaved(func(context.Context, *linq.SaveContext) error {
			called = true
			return nil
		})

		// act
		err := db.NewSession().SaveChanges(context.Background())

		// assert
		if err != nil || called {
			t.Errorf("got %v and called %v", err, called)
		}
	})
}
