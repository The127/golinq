package linq_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/The127/golinq/linq"
)

// accountKey names the key of an account, to find a clash by it.
type accountKey struct{ ID int }

func upsertBalance(db *linq.DB, row *account) (int64, error) {
	return db.Source[account]().Upsert(context.Background(), row,
		func(a account) any { return accountKey{ID: a.ID} },
		func(_, incoming account) account { return account{Balance: incoming.Balance} })
}

func TestUpsertRaisesTheVersionThatItDoesNotSet(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		row := account{ID: 1, Owner: "ann", Balance: 7, Version: 1}

		// act
		_, err := upsertBalance(db, &row)

		// assert
		stored, _ := readAccount(t, conn, 1)
		if err != nil || stored.Balance != 7 || stored.Version != 2 || row.Version != 2 {
			t.Errorf("got %v, stored %+v and row %+v, want version 2", err, stored, row)
		}
	})
}

func TestUpsertKeepsTheVersionThatItSets(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		row := account{ID: 1, Owner: "ann", Version: 1}

		// act
		_, err := db.Source[account]().Upsert(context.Background(), &row,
			func(a account) any { return accountKey{ID: a.ID} },
			func(_, _ account) account { return account{Version: 7} })

		// assert
		stored, _ := readAccount(t, conn, 1)
		if err != nil || stored.Version != 7 {
			t.Errorf("got %v and %+v, want version 7", err, stored)
		}
	})
}

func TestUpsertMakesASessionThatReadTheRowEarlierFail(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		stale := db.NewSession()

		read, err := stale.Source[account]().Find(context.Background(), 1)
		if err != nil {
			t.Fatal(err)
		}

		other := account{ID: 1, Owner: "ann", Balance: 1, Version: 1}
		if _, err := upsertBalance(db, &other); err != nil {
			t.Fatal(err)
		}

		read.Balance = 2

		// act
		err = stale.SaveChanges(context.Background())

		// assert
		stored, _ := readAccount(t, conn, 1)
		if !errors.Is(err, linq.ErrConcurrencyConflict) || stored.Balance != 1 {
			t.Errorf("got %v and %+v, want a conflict and the balance of the upsert", err, stored)
		}
	})
}

func TestExecuteUpdateRaisesTheVersionThatItDoesNotSet(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// act
		_, err := db.Source[account]().Where(func(a account) bool { return a.Owner == "ann" }).
			ExecuteUpdate(context.Background(), func(_ account) account { return account{Balance: 3} })

		// assert
		ann, _ := readAccount(t, conn, 1)
		bob, _ := readAccount(t, conn, 2)
		if err != nil || ann.Version != 2 || bob.Version != 1 {
			t.Errorf("got %v, ann %+v and bob %+v, want version 2 for ann only", err, ann, bob)
		}
	})
}

func TestExecuteUpdateKeepsTheVersionThatItSets(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// act
		_, err := db.Source[account]().Where(func(a account) bool { return a.Owner == "ann" }).
			ExecuteUpdate(context.Background(), func(_ account) account { return account{Version: 9} })

		// assert
		ann, _ := readAccount(t, conn, 1)
		if err != nil || ann.Version != 9 {
			t.Errorf("got %v and %+v, want version 9", err, ann)
		}
	})
}
