package example

import (
	"context"
	"testing"
)

func TestAnyAndCountTakeTheConditionDirectly(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)
			limit := 60

			// act
			anyBig, anyErr := db.Source[User]().Where(func(u User) bool { return u.Orders.Any(func(o Order) bool { return o.Total > limit }) }).CountRows(ctx)
			countBig, countErr := db.Source[User]().Where(func(u User) bool { return u.Orders.Count(func(o Order) bool { return o.Total >= 10 }) == 2 }).CountRows(ctx)
			nested, nestedErr := db.Source[User]().Where(func(u User) bool {
				return u.Orders.Any(func(o Order) bool { return o.Lines.Any(func(l OrderLine) bool { return l.Product == "pad" }) })
			}).CountRows(ctx)
			inSubquery, subqueryErr := db.Source[Order]().Where(func(o Order) bool {
				return db.Source[OrderLine]().Any(func(l OrderLine) bool { return l.OrderID == o.ID && l.Product == "cap" })
			}).CountRows(ctx)
			both, bothErr := db.Source[User]().Where(func(u User) bool {
				return u.Orders.Where(func(o Order) bool { return o.Total > 5 }).Any(func(o Order) bool { return o.Total < 60 })
			}).CountRows(ctx)

			// assert
			for _, err := range []error{anyErr, countErr, nestedErr, subqueryErr, bothErr} {
				if err != nil {
					t.Fatal(err)
				}
			}

			if anyBig != 1 || countBig != 1 || nested != 1 || inSubquery != 1 || both != 2 {
				t.Errorf("got %d, %d, %d, %d and %d, want 1, 1, 1, 1 and 2", anyBig, countBig, nested, inSubquery, both)
			}
		})
	}
}
