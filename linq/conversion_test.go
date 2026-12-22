package linq_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/The127/golinq/linq"
)

type balanceMath struct {
	Third    float64
	Dropped  int
	Opposite int
}

// The accounts are ann with a balance of 100 and bob with 50.
func TestAConversionAndANegationWorkOnEveryDatabase(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		ctx := context.Background()

		// act
		rows, err := db.Source[account]().
			OrderBy(func(a account) any { return a.ID }).
			Select(func(a account) balanceMath {
				return balanceMath{Third: float64(a.Balance) / 8, Dropped: int(float64(a.Balance) * 0.45), Opposite: -a.Balance}
			}).
			ToList(ctx)

		// assert
		want := []balanceMath{{12.5, 45, -100}, {6.25, 22, -50}}
		if err != nil || len(rows) != 2 || rows[0] != want[0] || rows[1] != want[1] {
			t.Errorf("got %v (%v), want %v", rows, err, want)
		}
	})
}
