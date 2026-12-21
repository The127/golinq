package example

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/The127/golinq/linq"
)

func userIDsOfOrders(db *linq.DB) linq.Query[int] {
	return db.Source[Order]().Select(func(o Order) int { return o.UserID })
}

func TestASingleValueGoesOnWithWhereOrderByAndPaging(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)
			minimum := 1

			// act
			ids, err := userIDsOfOrders(db).
				Where(func(id int) bool { return id > minimum }).
				OrderByDescending(func(id int) any { return id }).
				ToList(ctx)
			distinct, distinctError := userIDsOfOrders(db).Distinct().OrderBy(func(id int) any { return id }).ToList(ctx)
			paged, pagedError := userIDsOfOrders(db).OrderBy(func(id int) any { return id }).Skip(1).Take(1).ToList(ctx)

			// assert
			if err != nil || distinctError != nil || pagedError != nil {
				t.Fatal(err, distinctError, pagedError)
			}

			if !slices.Equal(ids, []int{3}) || !slices.Equal(distinct, []int{1, 3}) || !slices.Equal(paged, []int{1}) {
				t.Errorf("got %v, %v and %v, want [3], [1 3] and [1]", ids, distinct, paged)
			}
		})
	}
}

func TestASingleValueCountsAndAggregates(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			totals := db.Source[Order]().Select(func(o Order) int { return o.Total })
			count, countError := totals.Where(func(total int) bool { return total > 20 }).CountRows(ctx)
			sum, sumError := totals.SumOf(ctx, func(total int) int { return total })

			// assert
			if countError != nil || count != 2 || sumError != nil || sum != 130 {
				t.Errorf("got %d (%v) and %d (%v), want 2 totals over 20 and a sum of 130", count, countError, sum, sumError)
			}
		})
	}
}

func TestSelectOfASingleValueGoesOnWithAnotherSelect(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			doubled, err := userIDsOfOrders(db).
				Select(func(id int) OrderRow { return OrderRow{UserID: id, Total: id * 2} }).
				Where(func(r OrderRow) bool { return r.Total > 2 }).
				ToList(ctx)

			// assert
			if err != nil || len(doubled) != 1 || doubled[0] != (OrderRow{UserID: 3, Total: 6}) {
				t.Errorf("got %v and %v, want user 3 with 6", doubled, err)
			}
		})
	}
}

func TestJoinOnASingleValue(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			names, err := linq.Join(
				db.Source[User](),
				userIDsOfOrders(db).Distinct(),
				func(u User) int { return u.ID },
				func(id int) int { return id },
			).
				OrderBy(func(p linq.Pair[User, int]) any { return p.Left.ID }).
				Select(func(p linq.Pair[User, int]) string { return p.Left.Name }).
				ToList(ctx)

			// assert
			if err != nil || !slices.Equal(names, []string{"Ann", "Cid"}) {
				t.Errorf("got %v and %v, want Ann and Cid, who have orders", names, err)
			}
		})
	}
}

func TestASingleValueIsNamedValueInTheDerivedTable(t *testing.T) {
	// arrange
	db := fixtures[0].withoutConnection()

	// act
	statement, _, err := userIDsOfOrders(db).Where(func(id int) bool { return id > 1 }).ToSQL()

	// assert
	if want := `FROM (SELECT "t0"."user_id" AS "Value" FROM "orders" AS "t0") AS "t0" WHERE ("t0"."Value" > $1)`; err != nil || !strings.Contains(statement, want) {
		t.Errorf("got %s and %v, want it to contain %s", statement, err, want)
	}
}

func TestARowOfATableCannotBeReadAsAWhole(t *testing.T) {
	// arrange
	db := fixtures[0].withoutConnection()

	// act
	_, _, err := db.Source[User]().Select(func(u User) User { return u }).ToSQL()

	// assert
	if err == nil || !strings.Contains(err.Error(), "can't be read as a whole") {
		t.Errorf("got %v, want an error that says a row can't be read as a whole", err)
	}
}

func TestTheSingleValueOfAJoinedSideIsPRight(t *testing.T) {
	// arrange
	db := fixtures[0].withoutConnection()

	// act
	statement, _, err := linq.Join(db.Source[User](), userIDsOfOrders(db), func(u User) int { return u.ID }, func(id int) int { return id }).
		Where(func(p linq.Pair[User, int]) bool { return p.Right > 1 }).
		Select(func(p linq.Pair[User, int]) int { return p.Right }).
		ToSQL()

	// assert
	if want := `SELECT "t1"."Value" FROM "users" AS "t0" INNER JOIN (SELECT "t0"."user_id" AS "Value" FROM "orders" AS "t0") AS "t1" ON ("t0"."id" = "t1"."Value") WHERE ("t1"."Value" > $1)`; err != nil || statement != want {
		t.Errorf("got %s and %v, want %s", statement, err, want)
	}
}
