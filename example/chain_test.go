package example

import (
	"context"
	"slices"
	"strings"
	"testing"

	"golinq/linq"
)

// OrderSummary is a projection of Order with a computed column.
type OrderSummary struct {
	ID     int
	Double int
}

// SpenderName is a projection of UserTotals.
type SpenderName struct {
	UserID int
	Spent  int
}

func totalsPerUser(db *linq.DB) linq.Query[UserTotals] {
	return db.Source[Order]().
		GroupBy(func(o Order) int { return o.UserID }).
		Select(func(g linq.Group[int, Order]) UserTotals {
			return UserTotals{UserID: g.Key, Orders: g.Count(), Total: g.Sum(func(o Order) int { return o.Total })}
		})
}

func TestWhereAfterSelectFiltersTheProjectedValues(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)
			minimum := 100

			// act
			big, bigError := totalsPerUser(db).Where(func(t UserTotals) bool { return t.Total > minimum }).ToList(ctx)
			both, bothError := totalsPerUser(db).
				Where(func(t UserTotals) bool { return t.Total > 5 }).
				Where(func(t UserTotals) bool { return t.Orders == 1 }).
				ToList(ctx)

			// assert
			if bigError != nil || bothError != nil {
				t.Fatal(bigError, bothError)
			}

			if len(big) != 1 || big[0].UserID != 1 || big[0].Total != 120 || len(both) != 1 || both[0].UserID != 3 {
				t.Errorf("got %v and %v, want user 1 for the first and user 3 for the second", big, both)
			}
		})
	}
}

func TestWhereAfterSelectOfAComputedColumn(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			summaries, err := db.Source[Order]().
				Where(func(o Order) bool { return o.Total > 5 }).
				Select(func(o Order) OrderSummary { return OrderSummary{ID: o.ID, Double: o.Total * 2} }).
				Where(func(s OrderSummary) bool { return s.Double > 100 }).
				ToList(ctx)

			// assert
			if err != nil || len(summaries) != 1 || summaries[0].Double != 140 {
				t.Errorf("got %v and %v, want the order with the double 140", summaries, err)
			}
		})
	}
}

func TestOrderingAndPagingAfterSelect(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			first, firstError := totalsPerUser(db).OrderByDescending(func(t UserTotals) any { return t.Total }).First(ctx)
			second, secondError := totalsPerUser(db).OrderByDescending(func(t UserTotals) any { return t.Total }).Skip(1).Take(1).ToList(ctx)

			// assert
			if firstError != nil || secondError != nil {
				t.Fatal(firstError, secondError)
			}

			if first.UserID != 1 || len(second) != 1 || second[0].UserID != 3 {
				t.Errorf("got %v and %v, want user 1 first and user 3 second", first, second)
			}
		})
	}
}

func TestCountingAndAggregatingAfterSelect(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			count, countError := totalsPerUser(db).CountRows(ctx)
			exists, existsError := totalsPerUser(db).Where(func(t UserTotals) bool { return t.Total > 1000 }).Exists(ctx)
			sum, sumError := totalsPerUser(db).SumOf(ctx, func(t UserTotals) int { return t.Total })
			largest, maxError := totalsPerUser(db).MaxOf(ctx, func(t UserTotals) int { return t.Total })

			// assert
			for _, err := range []error{countError, existsError, sumError, maxError} {
				if err != nil {
					t.Fatal(err)
				}
			}

			if count != 2 || exists || sum != 130 || largest != 120 {
				t.Errorf("got %d, %v, %d and %d, want 2 groups, none above 1000, 130 and 120", count, exists, sum, largest)
			}
		})
	}
}

func TestSelectAfterSelect(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			spenders, err := totalsPerUser(db).
				Where(func(t UserTotals) bool { return t.Orders > 1 }).
				Select(func(t UserTotals) SpenderName { return SpenderName{UserID: t.UserID, Spent: t.Total} }).
				ToList(ctx)

			// assert
			if err != nil || len(spenders) != 1 || spenders[0].Spent != 120 {
				t.Errorf("got %v and %v, want user 1 who spent 120", spenders, err)
			}
		})
	}
}

func TestSelectOfASingleValueCanNotBeChained(t *testing.T) {
	db := fixtures[0].withoutConnection()

	_, _, err := db.Source[User]().Select(func(u User) int { return u.Age }).Take(1).ToSQL()

	if err == nil || !strings.Contains(err.Error(), "single value") {
		t.Errorf("got %v, want an error that says a single value can't be chained", err)
	}
}

func TestChainAfterSelectWritesADerivedTableAndNumbersTheArgumentsInOrder(t *testing.T) {
	for _, fixture := range fixtures {
		quote := fixture.dialect.QuoteIdentifier
		placeholder := fixture.dialect.Placeholder

		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			db := fixture.withoutConnection()

			// act
			statement, arguments, err := db.Source[Order]().
				Where(func(o Order) bool { return o.Total > 5 }).
				Select(func(o Order) OrderSummary { return OrderSummary{ID: o.ID, Double: o.Total * 2} }).
				Where(func(s OrderSummary) bool { return s.Double > 100 }).
				ToSQL()

			// assert
			if err != nil {
				t.Fatal(err)
			}

			want := "SELECT " + quote("t0") + "." + quote("ID") + ", " + quote("t0") + "." + quote("Double") +
				" FROM (SELECT " + quote("t0") + "." + quote("id") + " AS " + quote("ID") + ", (" + quote("t0") + "." + quote("total") + " * " + placeholder(1) + ") AS " + quote("Double") +
				" FROM " + quote("orders") + " AS " + quote("t0") + " WHERE (" + quote("t0") + "." + quote("total") + " > " + placeholder(2) + ")) AS " + quote("t0") +
				" WHERE (" + quote("t0") + "." + quote("Double") + " > " + placeholder(3) + ")"
			if statement != want {
				t.Errorf("got:  %s\nwant: %s", statement, want)
			}

			if !slices.Equal(arguments, []any{2, 5, 100}) {
				t.Errorf("got arguments %v, want [2 5 100]", arguments)
			}
		})
	}
}

// OrderRow is a projection of Order.
type OrderRow struct {
	UserID int
	Total  int
}

func TestGroupByAfterSelect(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			totals, err := db.Source[Order]().
				Select(func(o Order) OrderRow { return OrderRow{UserID: o.UserID, Total: o.Total} }).
				Where(func(r OrderRow) bool { return r.Total > 5 }).
				GroupBy(func(r OrderRow) int { return r.UserID }).
				Select(func(g linq.Group[int, OrderRow]) UserTotals {
					return UserTotals{UserID: g.Key, Total: g.Sum(func(r OrderRow) int { return r.Total })}
				}).
				OrderBy(func(t UserTotals) any { return t.UserID }).
				ToList(ctx)

			// assert
			if err != nil || len(totals) != 2 || totals[0].Total != 120 || totals[1].Total != 10 {
				t.Errorf("got %v and %v, want the totals 120 and 10", totals, err)
			}
		})
	}
}

func TestDistinctOfAQueryOfEntities(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			users, err := db.Source[User]().Distinct().CountRows(ctx)

			// assert
			if err != nil || users != 4 {
				t.Errorf("got %d and %v, want 4 users", users, err)
			}
		})
	}
}

func TestJoinAfterSelectSaysItIsNotSupported(t *testing.T) {
	db := fixtures[0].withoutConnection()

	_, _, err := linq.Join(
		db.Source[Order]().Select(func(o Order) OrderRow { return OrderRow{UserID: o.UserID} }),
		db.Source[User](),
		func(r OrderRow) int { return r.UserID },
		func(u User) int { return u.ID },
	).ToSQL()

	if err == nil || !strings.Contains(err.Error(), "after Select") {
		t.Errorf("got %v, want an error that says a join can't have a Select on a side", err)
	}
}
