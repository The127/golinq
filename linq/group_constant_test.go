package linq_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/The127/golinq/linq"
)

type accountTotals struct {
	Accounts int
	Balance  int
}

func TestAGroupByAConstantWorksOnEveryDatabase(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		rows, err := db.Source[account]().
			GroupBy(func(a account) int { return 1 }).
			Select(func(g linq.Group[int, account]) accountTotals {
				return accountTotals{Accounts: g.Count(), Balance: g.Sum(func(a account) int { return a.Balance })}
			}).
			ToList(context.Background())

		// assert
		if err != nil || len(rows) != 1 || rows[0] != (accountTotals{2, 150}) {
			t.Errorf("got %v (%v), want one group of 2 accounts and 150", rows, err)
		}
	})
}
