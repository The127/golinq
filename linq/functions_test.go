package linq_test

import (
	"context"
	"database/sql"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/The127/golinq/linq"
)

// The accounts are ann with a balance of 100 and bob with 50.
func TestReplaceAndAbsWorkOnEveryDatabase(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		replaced, replacedErr := db.Source[account]().OrderBy(func(a account) any { return a.ID }).
			Select(func(a account) string { return strings.ReplaceAll(a.Owner, "n", "N") }).ToList(context.Background())
		oldStyle, oldStyleErr := db.Source[account]().OrderBy(func(a account) any { return a.ID }).
			Select(func(a account) string { return strings.Replace(a.Owner, "b", "B", -1) }).ToList(context.Background())
		distance, distanceErr := db.Source[account]().Where(func(a account) bool { return math.Abs(float64(a.Balance-80)) < 25 }).CountRows(context.Background())

		// assert
		for _, failure := range []error{replacedErr, oldStyleErr, distanceErr} {
			if failure != nil {
				t.Fatal(failure)
			}
		}

		if !slices.Equal(replaced, []string{"aNN", "bob"}) || !slices.Equal(oldStyle, []string{"ann", "Bo" + "B"}) || distance != 1 {
			t.Errorf("got %v, %v and %d, want aNN bob, ann BoB and 1", replaced, oldStyle, distance)
		}
	})
}
