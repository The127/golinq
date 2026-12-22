package example

import (
	"context"
	"testing"

	"github.com/The127/golinq/linq"
)

const adultAge = 18

func isAdult(u User) bool { return u.Age >= adultAge }

func byName(u User) any { return u.Name }

func summaryOf(u User) UserSummary { return UserSummary{Label: u.Name, Years: u.Age} }

func totalOf(o Order) int { return o.Total }

func TestANamedFunctionCanStandInForALiteral(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			summaries, err := db.Source[User]().Where(isAdult).OrderBy(byName).Select(summaryOf).ToList(ctx)
			total, totalErr := db.Source[Order]().SumOf(ctx, totalOf)
			chained, chainedErr := linq.Join(db.Source[User](), db.Source[Order](), func(u User) int { return u.ID }, func(o Order) int { return o.UserID }).CountRows(ctx)

			// assert
			for _, failure := range []error{err, totalErr, chainedErr} {
				if failure != nil {
					t.Fatal(failure)
				}
			}

			if len(summaries) != 3 || summaries[0] != (UserSummary{"Ann", 30}) || summaries[1] != (UserSummary{"Cid", 45}) || summaries[2] != (UserSummary{"Dee", 22}) || total != 130 || chained != 3 {
				t.Errorf("got %v, %d and %d, want Ann, Cid and Dee, 130 and 3", summaries, total, chained)
			}
		})
	}
}
