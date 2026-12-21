package example

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/The127/golinq/linq"
)

func TestJoinTakesTheFirstRowsOfTheInnerQueryAlone(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)
			minimum := 5

			// act
			totals, err := linq.Join(
				db.Source[User](),
				db.Source[Order]().Where(func(o Order) bool { return o.Total > minimum }).OrderByDescending(func(o Order) any { return o.Total }).Take(2),
				func(u User) int { return u.ID },
				func(o Order) int { return o.UserID },
			).
				OrderBy(func(p userOrder) any { return p.Right.Total }).
				Select(func(p userOrder) int { return p.Right.Total }).
				ToList(ctx)

			// assert
			if err != nil || !slices.Equal(totals, []int{50, 70}) {
				t.Errorf("got %v and %v, want the two biggest orders, 50 and 70", totals, err)
			}
		})
	}
}

func TestLeftJoinKeepsTheUsersWhoseOrdersAreCutOff(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			names, err := linq.LeftJoin(
				db.Source[User](),
				db.Source[Order]().OrderByDescending(func(o Order) any { return o.Total }).Take(1),
				func(u User) int { return u.ID },
				func(o Order) int { return o.UserID },
			).
				Where(func(p userMaybeOrder) bool { return p.Right != nil }).
				Select(func(p userMaybeOrder) string { return p.Left.Name }).
				ToList(ctx)

			// assert
			if err != nil || !slices.Equal(names, []string{"Ann"}) {
				t.Errorf("got %v and %v, want only Ann, who has the biggest order", names, err)
			}
		})
	}
}

func TestJoinCountsTheRowsOfTheFirstQueryForItsTake(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			totals, err := linq.Join(
				db.Source[User]().OrderBy(func(u User) any { return u.ID }).Take(1),
				db.Source[Order](),
				func(u User) int { return u.ID },
				func(o Order) int { return o.UserID },
			).
				OrderBy(func(p userOrder) any { return p.Right.Total }).
				Select(func(p userOrder) int { return p.Right.Total }).
				ToList(ctx)

			// assert
			if err != nil || !slices.Equal(totals, []int{50, 70}) {
				t.Errorf("got %v and %v, want both orders of the first user, and not the first joined row", totals, err)
			}
		})
	}
}

func TestPagingAfterTheJoinStillCountsTheJoinedRows(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			totals, err := linq.Join(db.Source[User](), db.Source[Order](), func(u User) int { return u.ID }, func(o Order) int { return o.UserID }).
				OrderBy(func(p userOrder) any { return p.Right.Total }).
				Skip(1).Take(1).
				Select(func(p userOrder) int { return p.Right.Total }).
				ToList(ctx)

			// assert
			if err != nil || !slices.Equal(totals, []int{50}) {
				t.Errorf("got %v and %v, want the second smallest order, 50", totals, err)
			}
		})
	}
}

func TestJoinWithPagedQueriesNumbersTheArgumentsInOrder(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			db := fixture.withoutConnection()
			quote := fixture.dialect.QuoteIdentifier
			age, minimum := 18, 5

			// act
			statement, arguments, err := linq.Join(
				db.Source[User]().Where(func(u User) bool { return u.Age > age }).OrderBy(func(u User) any { return u.ID }).Skip(1),
				db.Source[Order]().Where(func(o Order) bool { return o.Total > minimum }).Take(2),
				func(u User) int { return u.ID },
				func(o Order) int { return o.UserID },
			).
				Where(func(p userOrder) bool { return p.Right.Total > 40 }).
				Select(func(p userOrder) int { return p.Right.Total }).
				ToSQL()

			// assert
			if err != nil {
				t.Fatal(err)
			}

			on := quote("t0") + "." + quote("id") + " = " + quote("t1") + "." + quote("user_id")
			if strings.Count(statement, "(SELECT") != 2 || !strings.Contains(statement, on) {
				t.Errorf("got %s, want two derived tables joined on the key", statement)
			}

			if !slices.Equal(arguments, []any{18, 5, 40}) {
				t.Errorf("got arguments %v, want [18 5 40]", arguments)
			}
		})
	}
}

func TestJoinAfterAPagedJoinSaysWhereToPutThePaging(t *testing.T) {
	// arrange
	db := fixtures[0].withoutConnection()
	joined := linq.Join(db.Source[User](), db.Source[Order](), func(u User) int { return u.ID }, func(o Order) int { return o.UserID }).Take(3)

	// act
	_, _, err := linq.Join(joined, db.Source[OrderLine](), func(p userOrder) int { return p.Right.ID }, func(l OrderLine) int { return l.OrderID }).
		Select(func(p linq.Pair[userOrder, OrderLine]) string { return p.Right.Product }).
		ToSQL()

	// assert
	if err == nil || !strings.Contains(err.Error(), "after the last Join") {
		t.Errorf("got %v, want an error that says where to put Skip and Take", err)
	}
}
