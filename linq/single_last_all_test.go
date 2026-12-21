package linq_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/The127/golinq/linq"
)

// The accounts of onEveryDatabase are ann (balance 100) and bob (balance 50).

func TestSingleReturnsTheOnlyRow(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		found, err := db.Source[account]().Where(func(a account) bool { return a.Owner == "bob" }).Single(context.Background())

		// assert
		if err != nil || found.Owner != "bob" {
			t.Errorf("got %+v (%v)", found, err)
		}
	})
}

func TestSingleOfNoRowIsNotFound(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		_, err := db.Source[account]().Where(func(a account) bool { return a.Owner == "nobody" }).Single(context.Background())

		// assert
		if !errors.Is(err, linq.ErrNotFound) {
			t.Errorf("got %v, want ErrNotFound", err)
		}
	})
}

func TestSingleOfTwoRowsIsAnError(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		_, err := db.Source[account]().Single(context.Background())

		// assert
		if !errors.Is(err, linq.ErrMoreThanOne) {
			t.Errorf("got %v, want ErrMoreThanOne", err)
		}
	})
}

func TestLastReturnsTheLastRowOfTheOrder(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		byBalance, err := db.Source[account]().OrderBy(func(a account) any { return a.Balance }).Last(context.Background())
		byBalanceDescending, descendingErr := db.Source[account]().OrderByDescending(func(a account) any { return a.Balance }).Last(context.Background())

		// assert
		if err != nil || byBalance.Owner != "ann" || descendingErr != nil || byBalanceDescending.Owner != "bob" {
			t.Errorf("got %+v (%v) and %+v (%v)", byBalance, err, byBalanceDescending, descendingErr)
		}
	})
}

func TestLastReversesEveryKeyOfTheOrder(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		found, err := db.Source[account]().
			OrderBy(func(a account) any { return a.Note != nil }).
			ThenByDescending(func(a account) any { return a.Balance }).
			Last(context.Background())

		// assert
		if err != nil || found.Owner != "bob" {
			t.Errorf("got %+v (%v), want bob, who has a note and the lowest balance", found, err)
		}
	})
}

func TestLastNeedsAnOrder(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		_, err := db.Source[account]().Last(context.Background())

		// assert
		if err == nil || !strings.Contains(err.Error(), "OrderBy") {
			t.Errorf("got %v, want an error that names OrderBy", err)
		}
	})
}

func TestLastOfNoRowIsNotFound(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		_, err := db.Source[account]().
			Where(func(a account) bool { return a.Owner == "nobody" }).
			OrderBy(func(a account) any { return a.Balance }).
			Last(context.Background())

		// assert
		if !errors.Is(err, linq.ErrNotFound) {
			t.Errorf("got %v, want ErrNotFound", err)
		}
	})
}

func TestAllIsTrueIfNoRowBreaksTheCondition(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		minimum := 10
		above, err := db.Source[account]().All(context.Background(), func(a account) bool { return a.Balance > minimum })
		minimum = 60
		aboveSixty, sixtyErr := db.Source[account]().All(context.Background(), func(a account) bool { return a.Balance > minimum })

		// assert
		if err != nil || !above || sixtyErr != nil || aboveSixty {
			t.Errorf("got %v (%v) and %v (%v)", above, err, aboveSixty, sixtyErr)
		}
	})
}

func TestAllOfNoRowIsTrue(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		all, err := db.Source[account]().
			Where(func(a account) bool { return a.Owner == "nobody" }).
			All(context.Background(), func(a account) bool { return a.Balance > 1000 })

		// assert
		if err != nil || !all {
			t.Errorf("got %v (%v)", all, err)
		}
	})
}

func TestASetHasSingleLastAndAll(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		session := db.NewSession()
		ctx := context.Background()

		// act
		single, singleErr := session.Source[account]().Where(func(a account) bool { return a.Owner == "ann" }).Single(ctx)
		last, lastErr := session.Source[account]().OrderBy(func(a account) any { return a.Balance }).Last(ctx)
		all, allErr := session.Source[account]().All(ctx, func(a account) bool { return a.Balance > 10 })
		_, manyErr := session.Source[account]().Single(ctx)

		// assert
		if singleErr != nil || single.Owner != "ann" || lastErr != nil || last != single || allErr != nil || !all || !errors.Is(manyErr, linq.ErrMoreThanOne) {
			t.Errorf("got %+v (%v), %+v (%v), %v (%v) and %v", single, singleErr, last, lastErr, all, allErr, manyErr)
		}
	})
}
