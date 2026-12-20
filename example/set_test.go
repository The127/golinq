package example

import (
	"context"
	"slices"
	"testing"

	"golinq/linq"
)

func TestSetCountsAndAggregatesLikeAQuery(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			orders := fixture.withDatabase(t).NewSession().Source[Order]().Where(func(o Order) bool { return o.Total > 10 })

			// act
			count, countError := orders.CountRows(ctx)
			exists, existsError := orders.Exists(ctx)
			sum, sumError := orders.SumOf(ctx, func(o Order) int { return o.Total })
			average, averageError := orders.AvgOf(ctx, func(o Order) int { return o.Total })
			smallest, minError := orders.MinOf(ctx, func(o Order) int { return o.Total })
			largest, maxError := orders.MaxOf(ctx, func(o Order) int { return o.Total })

			// assert
			for _, err := range []error{countError, existsError, sumError, averageError, minError, maxError} {
				if err != nil {
					t.Fatal(err)
				}
			}

			if count != 2 || !exists || sum != 120 || average != 60 || smallest != 50 || largest != 70 {
				t.Errorf("got %d, %v, %d, %v, %d and %d, want 2, true, 120, 60, 50 and 70", count, exists, sum, average, smallest, largest)
			}
		})
	}
}

func TestSetSelectsAndGroupsLikeAQuery(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			session := fixture.withDatabase(t).NewSession()

			// act
			names, selectError := session.Source[User]().
				OrderBy(func(u User) any { return u.Name }).
				Select(func(u User) string { return u.Name }).
				ToList(ctx)
			totals, groupError := session.Source[Order]().
				GroupBy(func(o Order) int { return o.UserID }).
				Select(func(g linq.Group[int, Order]) UserTotals {
					return UserTotals{UserID: g.Key, Orders: g.Count()}
				}).
				ToList(ctx)

			// assert
			if selectError != nil || groupError != nil {
				t.Fatal(selectError, groupError)
			}

			if !slices.Equal(names, []string{"Ann", "Bob", "Cid", "Dee"}) || len(totals) != 2 || totals[0].Orders+totals[1].Orders != 3 {
				t.Errorf("got %v and %v", names, totals)
			}
		})
	}
}

func TestSetIncludeFillsTheRelatedRowsOfTrackedEntities(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			session := fixture.withDatabase(t).NewSession()

			// act
			users, err := session.Source[User]().
				Include(func(u User) any { return u.Orders }).
				OrderBy(func(u User) any { return u.Name }).
				ToList(ctx)

			// assert
			if err != nil {
				t.Fatal(err)
			}

			again, _ := session.Source[User]().Where(func(u User) bool { return u.Name == "Ann" }).First(ctx)
			if got := describeOrders([]User{*users[0]}); got != "Ann=loaded[50,70]" || again != users[0] {
				t.Errorf("got %s, and the same pointer: %v", got, again == users[0])
			}
		})
	}
}

func TestSetIncludeFillsAnEntityTheSessionTracksAlready(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			session := fixture.withDatabase(t).NewSession()
			ann, _ := session.Source[User]().Where(func(u User) bool { return u.Name == "Ann" }).First(ctx)
			ann.Age = 99

			// act
			again, err := session.Source[User]().
				Where(func(u User) bool { return u.Name == "Ann" }).
				Include(func(u User) any { return u.Orders }).
				First(ctx)

			// assert
			if err != nil {
				t.Fatal(err)
			}

			if again != ann || len(ann.Orders.Rows) != 2 || ann.Age != 99 {
				t.Errorf("got the same pointer %v, %d orders and age %d, want it with its orders and the change kept", again == ann, len(ann.Orders.Rows), ann.Age)
			}
		})
	}
}

func TestSetThenIncludeLoadsTheLevelBelow(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			session := fixture.withDatabase(t).NewSession()

			// act
			orders, err := session.Source[Order]().
				Include(func(o Order) any { return o.User }).
				ThenInclude(func(u User) any { return u.Orders }).
				OrderBy(func(o Order) any { return o.Total }).
				ToList(ctx)

			// assert
			if err != nil {
				t.Fatal(err)
			}

			if len(orders) != 3 || orders[1].User.Row == nil || len(orders[1].User.Row.Orders.Rows) != 2 {
				t.Errorf("got %+v, want the user of the second order with its two orders", orders)
			}
		})
	}
}
