package example

import (
	"context"
	"testing"

	"github.com/The127/golinq/linq"
)

// The totals of the orders are 50, 70 and 10, so their average is 43.333... in every database.
const averageOfTheTotals = 130.0 / 3

type averageRow struct{ Average float64 }

func TestAnAverageOfWholeNumbersKeepsItsFraction(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			direct, directErr := db.Source[Order]().AvgOf(ctx, func(o Order) int { return o.Total })
			grouped, groupedErr := db.Source[Order]().
				GroupBy(func(o Order) bool { return o.Total >= 0 }).
				Select(func(g linq.Group[bool, Order]) averageRow {
					return averageRow{Average: g.Avg(func(o Order) int { return o.Total })}
				}).
				First(ctx)
			inSubquery, subqueryErr := db.Source[User]().
				Where(func(u User) bool { return u.ID == 1 }).
				Select(func(u User) averageRow {
					return averageRow{Average: db.Source[Order]().Avg(func(o Order) int { return o.Total })}
				}).
				First(ctx)
			inWindow, windowErr := db.Source[Order]().
				Select(func(o Order) averageRow { return averageRow{Average: linq.Over().Avg(o.Total)} }).
				First(ctx)

			// assert
			for _, err := range []error{directErr, groupedErr, subqueryErr, windowErr} {
				if err != nil {
					t.Fatal(err)
				}
			}

			if direct != averageOfTheTotals || grouped.Average != averageOfTheTotals || inSubquery.Average != averageOfTheTotals || inWindow.Average != averageOfTheTotals {
				t.Errorf("got %v, %v, %v and %v, want %v each", direct, grouped.Average, inSubquery.Average, inWindow.Average, averageOfTheTotals)
			}
		})
	}
}
