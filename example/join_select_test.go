package example

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/The127/golinq/linq"
)

// SpenderRow is what the joins of a query after Select pick.
type SpenderRow struct {
	Name  string
	Total int
}

type (
	userTotals      = linq.Pair[User, UserTotals]
	userMaybeTotals = linq.Pair[User, *UserTotals]
	totalsUser      = linq.Pair[UserTotals, User]
)

func TestJoinWithAQueryAfterSelectOnTheInnerSide(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)
			minimum := 100

			// act
			rows, err := linq.Join(
				db.Source[User](),
				totalsPerUser(db).Where(func(s UserTotals) bool { return s.Total > minimum }),
				func(u User) int { return u.ID },
				func(s UserTotals) int { return s.UserID },
			).
				Select(func(p userTotals) SpenderRow { return SpenderRow{Name: p.Left.Name, Total: p.Right.Total} }).
				ToList(ctx)

			// assert
			if err != nil || len(rows) != 1 || rows[0] != (SpenderRow{Name: "Ann", Total: 120}) {
				t.Errorf("got %v and %v, want Ann with 120", rows, err)
			}
		})
	}
}

func TestLeftJoinWithAQueryAfterSelectKeepsTheRowsWithoutAMatch(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			names, err := linq.LeftJoin(
				db.Source[User](),
				totalsPerUser(db),
				func(u User) int { return u.ID },
				func(s UserTotals) int { return s.UserID },
			).
				Where(func(p userMaybeTotals) bool { return p.Right == nil }).
				OrderBy(func(p userMaybeTotals) any { return p.Left.Name }).
				Select(func(p userMaybeTotals) string { return p.Left.Name }).
				ToList(ctx)

			// assert
			if err != nil || !slices.Equal(names, []string{"Bob", "Dee"}) {
				t.Errorf("got %v and %v, want Bob and Dee", names, err)
			}
		})
	}
}

func TestJoinFromAQueryAfterSelect(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			rows, err := linq.Join(
				totalsPerUser(db),
				db.Source[User](),
				func(s UserTotals) int { return s.UserID },
				func(u User) int { return u.ID },
			).
				Where(func(p totalsUser) bool { return p.Left.Orders == 1 }).
				Select(func(p totalsUser) SpenderRow { return SpenderRow{Name: p.Right.Name, Total: p.Left.Total} }).
				ToList(ctx)

			// assert
			if err != nil || len(rows) != 1 || rows[0] != (SpenderRow{Name: "Cid", Total: 10}) {
				t.Errorf("got %v and %v, want Cid with 10", rows, err)
			}
		})
	}
}

func TestJoinOfTwoQueriesAfterSelectWritesTwoDerivedTablesAndNumbersTheArgumentsInOrder(t *testing.T) {
	for _, fixture := range fixtures {
		quote := fixture.dialect.QuoteIdentifier
		placeholder := fixture.dialect.Placeholder

		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			db := fixture.withoutConnection()

			// act
			statement, arguments, err := linq.Join(
				totalsPerUser(db).Where(func(s UserTotals) bool { return s.Orders > 1 }),
				db.Source[Order]().Select(func(o Order) OrderRow { return OrderRow{UserID: o.UserID, Total: o.Total + 1} }).Where(func(r OrderRow) bool { return r.Total > 5 }),
				func(s UserTotals) int { return s.UserID },
				func(r OrderRow) int { return r.UserID },
			).
				Where(func(p linq.Pair[UserTotals, OrderRow]) bool { return p.Right.Total > 9 }).
				Select(func(p linq.Pair[UserTotals, OrderRow]) OrderRow {
					return OrderRow{UserID: p.Left.UserID, Total: p.Right.Total}
				}).
				ToSQL()

			// assert
			if err != nil {
				t.Fatal(err)
			}

			on := quote("t0") + "." + quote("UserID") + " = " + quote("t1") + "." + quote("UserID")
			if strings.Count(statement, "(SELECT") != 2 || !strings.Contains(statement, on) {
				t.Errorf("got %s, want two derived tables joined on UserID", statement)
			}

			if !strings.Contains(statement, quote("Total")+" > "+placeholder(2)) {
				t.Errorf("%s: the second argument is the one in ON, after the inner query", statement)
			}

			if !slices.Equal(arguments, []any{1, 5, 1, 9}) {
				t.Errorf("got arguments %v, want [1 5 1 9]", arguments)
			}
		})
	}
}

func TestJoinAfterTheSelectOfAJoin(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			rows, err := linq.Join(
				linq.Join(db.Source[User](), db.Source[Order](), func(u User) int { return u.ID }, func(o Order) int { return o.UserID }).
					Select(func(p linq.Pair[User, Order]) OrderRow { return OrderRow{UserID: p.Left.ID, Total: p.Right.Total} }),
				db.Source[User](),
				func(r OrderRow) int { return r.UserID },
				func(u User) int { return u.ID },
			).
				Where(func(p linq.Pair[OrderRow, User]) bool { return p.Left.Total == 10 }).
				Select(func(p linq.Pair[OrderRow, User]) SpenderRow { return SpenderRow{Name: p.Right.Name, Total: p.Left.Total} }).
				ToList(ctx)

			// assert
			if err != nil || len(rows) != 1 || rows[0] != (SpenderRow{Name: "Cid", Total: 10}) {
				t.Errorf("got %v and %v, want Cid with 10", rows, err)
			}
		})
	}
}
