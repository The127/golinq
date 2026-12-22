package example

import (
	"context"
	"testing"

	"github.com/The127/golinq/linq"
)

type wholeSet struct {
	Orders int
	Total  int
}

func TestAGroupByAConstantAggregatesTheWholeSet(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			constant, constantErr := db.Source[Order]().
				GroupBy(func(o Order) int { return 0 }).
				Select(func(g linq.Group[int, Order]) wholeSet {
					return wholeSet{Orders: g.Count(), Total: g.Sum(func(o Order) int { return o.Total })}
				}).
				ToList(ctx)
			captured := 7
			fromVariable, variableErr := db.Source[Order]().
				GroupBy(func(o Order) int { return captured }).
				Select(func(g linq.Group[int, Order]) wholeSet {
					return wholeSet{Orders: g.Count(), Total: g.Sum(func(o Order) int { return o.Total })}
				}).
				ToList(ctx)
			empty, emptyErr := db.Source[Order]().
				Where(func(o Order) bool { return o.Total > 1000 }).
				GroupBy(func(o Order) int { return 0 }).
				Select(func(g linq.Group[int, Order]) wholeSet { return wholeSet{Orders: g.Count()} }).
				ToList(ctx)

			// assert
			for _, err := range []error{constantErr, variableErr, emptyErr} {
				if err != nil {
					t.Fatal(err)
				}
			}

			if len(constant) != 1 || constant[0] != (wholeSet{3, 130}) || len(fromVariable) != 1 || fromVariable[0] != (wholeSet{3, 130}) || len(empty) != 0 {
				t.Errorf("got %v, %v and %v, want one group of 3 orders and 130, twice, and no group for no rows", constant, fromVariable, empty)
			}
		})
	}
}
