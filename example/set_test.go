package example

import (
	"context"
	"slices"
	"testing"

	"github.com/The127/golinq/linq"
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

func TestSetIncludeReturnsTheTrackedPointersOfTheRelatedRows(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)
			session := db.NewSession()
			firstOrder, _ := session.Source[Order]().OrderBy(func(o Order) any { return o.Total }).First(ctx)

			// act
			ann, err := session.Source[User]().
				Where(func(u User) bool { return u.Name == "Ann" }).
				Include(func(u User) any { return u.Orders }).
				First(ctx)
			if err != nil {
				t.Fatal(err)
			}

			order := ann.Orders.Rows[0]
			order.Total = 999
			saveError := session.SaveChanges(ctx)

			// assert
			found, _ := db.Source[Order]().Where(func(o Order) bool { return o.ID == order.ID }).First(ctx)
			if saveError != nil || found.Total != 999 {
				t.Errorf("got %v and total %d, want the change of the included order saved", saveError, found.Total)
			}

			byFind, _ := session.Source[Order]().Find(ctx, order.ID)
			if byFind != order || firstOrder == order {
				t.Errorf("Find returned the included pointer: %v. The order that was tracked before is another row: %v", byFind == order, firstOrder != order)
			}
		})
	}
}

func TestSetIncludeReusesAnOrderThatTheSessionTracksAlready(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			session := fixture.withDatabase(t).NewSession()
			cheapest, _ := session.Source[Order]().OrderBy(func(o Order) any { return o.Total }).First(ctx)
			cheapest.Total = 11

			// act
			users, err := session.Source[User]().
				Where(func(u User) bool { return u.ID == cheapest.UserID }).
				Include(func(u User) any { return u.Orders }).
				ToList(ctx)

			// assert
			if err != nil || len(users) != 1 || len(users[0].Orders.Rows) != 1 || users[0].Orders.Rows[0] != cheapest || cheapest.Total != 11 {
				t.Errorf("got %v and %v, want the tracked order itself, with its change", err, users)
			}
		})
	}
}

func TestSetIncludeOfAReferenceReturnsTheTrackedUser(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			session := fixture.withDatabase(t).NewSession()

			// act
			orders, err := session.Source[Order]().
				Include(func(o Order) any { return o.User }).
				OrderBy(func(o Order) any { return o.Total }).
				ToList(ctx)

			// assert
			if err != nil {
				t.Fatal(err)
			}

			ann, _ := session.Source[User]().Find(ctx, orders[1].UserID)
			if orders[1].User.Row != ann || orders[1].User.Row != orders[2].User.Row {
				t.Errorf("want one tracked pointer for Ann, got %p, %p and %p", orders[1].User.Row, orders[2].User.Row, ann)
			}
		})
	}
}

func TestIncludeOfAQueryStillGivesPointersToCopies(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			users, err := db.Source[User]().Include(func(u User) any { return u.Orders }).ToList(ctx)

			// assert
			if err != nil || len(users[0].Orders.Rows) == 0 || users[0].Orders.Rows[0] == nil {
				t.Errorf("got %v and %v, want pointers to the loaded rows", err, users)
			}
		})
	}
}
