package linq_test

import (
	"context"
	"database/sql"
	"slices"
	"testing"

	"github.com/The127/golinq/linq"
)

// The accounts are ann with a balance of 100 and bob with 50.
func TestAnIfAndASwitchWorkOnEveryDatabase(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		sizes, err := db.Source[account]().OrderBy(func(a account) any { return a.ID }).Select(func(a account) string {
			if a.Balance >= 100 {
				return "big"
			}

			return "small"
		}).ToList(context.Background())
		flags, flagsErr := db.Source[account]().OrderBy(func(a account) any { return a.ID }).Select(func(a account) bool {
			switch a.Owner {
			case "ann":
				return true
			default:
				return false
			}
		}).ToList(context.Background())

		// assert
		if err != nil || flagsErr != nil || !slices.Equal(sizes, []string{"big", "small"}) || !slices.Equal(flags, []bool{true, false}) {
			t.Errorf("got %v (%v) and %v (%v), want big and small, then true and false", sizes, err, flags, flagsErr)
		}
	})
}
