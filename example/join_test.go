package example

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golinq/linq"
)

type (
	userOrder      = linq.Pair[User, Order]
	userMaybeOrder = linq.Pair[User, *Order]
	userOrderLine  = linq.Pair[linq.Pair[User, Order], OrderLine]
	stockPrice     = linq.Pair[Stock, Price]
)

func TestJoinToSQL(t *testing.T) {
	minTotal := 20
	adult := linq.NewPredicate(func(u User) bool { return u.Age >= 18 })

	tests := []struct {
		name          string
		query         func(db *linq.DB) (string, []any, error)
		wantSQL       map[string]string
		wantArguments []any
	}{
		{
			name: "a condition on both rows and an order",
			query: func(db *linq.DB) (string, []any, error) {
				return linq.Join(db.Source[User](), db.Source[Order](), func(u User) int { return u.ID }, func(o Order) int { return o.UserID }).
					Where(func(p userOrder) bool { return p.Right.Total > minTotal && p.Left.Age >= 18 }).
					OrderBy(func(p userOrder) any { return p.Right.Total }).
					Select(func(p userOrder) UserOrder { return UserOrder{Name: p.Left.Name, Total: p.Right.Total} }).
					ToSQL()
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t0"."name", "t1"."total" FROM "users" AS "t0" INNER JOIN "orders" AS "t1" ON ("t0"."id" = "t1"."user_id") WHERE (("t1"."total" > $1) AND ("t0"."age" >= $2)) ORDER BY "t1"."total"`,
				"mysql":    "SELECT `t0`.`name`, `t1`.`total` FROM `users` AS `t0` INNER JOIN `orders` AS `t1` ON (`t0`.`id` = `t1`.`user_id`) WHERE ((`t1`.`total` > ?) AND (`t0`.`age` >= ?)) ORDER BY `t1`.`total`",
			},
			wantArguments: []any{20, 18},
		},
		{
			name: "conditions of both queries and paging after the join",
			query: func(db *linq.DB) (string, []any, error) {
				return linq.Join(
					db.Source[User]().Where(adult),
					db.Source[Order]().Where(func(o Order) bool { return o.Total > minTotal }),
					func(u User) int { return u.ID },
					func(o Order) int { return o.UserID },
				).
					Skip(5).Take(10).
					Select(func(p userOrder) UserOrder { return UserOrder{Name: p.Left.Name, Total: p.Right.Total} }).
					ToSQL()
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t0"."name", "t1"."total" FROM "users" AS "t0" INNER JOIN "orders" AS "t1" ON (("t0"."id" = "t1"."user_id") AND ("t1"."total" > $1)) WHERE ("t0"."age" >= $2) LIMIT 10 OFFSET 5`,
				"mysql":    "SELECT `t0`.`name`, `t1`.`total` FROM `users` AS `t0` INNER JOIN `orders` AS `t1` ON ((`t0`.`id` = `t1`.`user_id`) AND (`t1`.`total` > ?)) WHERE (`t0`.`age` >= ?) LIMIT 10 OFFSET 5",
			},
			wantArguments: []any{20, 18},
		},
		{
			name: "a subquery in a joined lambda gets its own source number",
			query: func(db *linq.DB) (string, []any, error) {
				return linq.Join(db.Source[User](), db.Source[Order](), func(u User) int { return u.ID }, func(o Order) int { return o.UserID }).
					Where(func(p userOrder) bool {
						return db.Source[Order]().Where(func(other Order) bool { return other.UserID == p.Left.ID }).Count() > 1
					}).
					Select(func(p userOrder) int { return p.Right.Total }).
					ToSQL()
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t1"."total" FROM "users" AS "t0" INNER JOIN "orders" AS "t1" ON ("t0"."id" = "t1"."user_id") WHERE ((SELECT COUNT(*) FROM "orders" AS "t2" WHERE ("t2"."user_id" = "t0"."id")) > $1)`,
				"mysql":    "SELECT `t1`.`total` FROM `users` AS `t0` INNER JOIN `orders` AS `t1` ON (`t0`.`id` = `t1`.`user_id`) WHERE ((SELECT COUNT(*) FROM `orders` AS `t2` WHERE (`t2`.`user_id` = `t0`.`id`)) > ?)",
			},
			wantArguments: []any{1},
		},
		{
			name: "a left join, a test for no match and a column that may be NULL",
			query: func(db *linq.DB) (string, []any, error) {
				return linq.LeftJoin(db.Source[User](), db.Source[Order](), func(u User) int { return u.ID }, func(o Order) int { return o.UserID }).
					Where(func(p userMaybeOrder) bool { return p.Right == nil || p.Right.Total > minTotal }).
					Select(func(p userMaybeOrder) UserMaybeOrder { return UserMaybeOrder{Name: p.Left.Name, Total: &p.Right.Total} }).
					ToSQL()
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t0"."name", "t1"."total" FROM "users" AS "t0" LEFT JOIN "orders" AS "t1" ON ("t0"."id" = "t1"."user_id") WHERE (("t1"."user_id" IS NULL) OR ("t1"."total" > $1))`,
				"mysql":    "SELECT `t0`.`name`, `t1`.`total` FROM `users` AS `t0` LEFT JOIN `orders` AS `t1` ON (`t0`.`id` = `t1`.`user_id`) WHERE ((`t1`.`user_id` IS NULL) OR (`t1`.`total` > ?))",
			},
			wantArguments: []any{20},
		},
		{
			name: "three tables, the key of the third reads the second",
			query: func(db *linq.DB) (string, []any, error) {
				return linq.Join(
					linq.Join(db.Source[User](), db.Source[Order](), func(u User) int { return u.ID }, func(o Order) int { return o.UserID }),
					db.Source[OrderLine](),
					func(p userOrder) int { return p.Right.ID },
					func(l OrderLine) int { return l.OrderID },
				).
					Where(func(p userOrderLine) bool { return p.Left.Right.Total > minTotal }).
					Select(func(p userOrderLine) UserLine { return UserLine{Name: p.Left.Left.Name, Product: p.Right.Product} }).
					ToSQL()
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t0"."name", "t2"."product" FROM "users" AS "t0" INNER JOIN "orders" AS "t1" ON ("t0"."id" = "t1"."user_id") INNER JOIN "order_lines" AS "t2" ON ("t1"."id" = "t2"."order_id") WHERE ("t1"."total" > $1)`,
				"mysql":    "SELECT `t0`.`name`, `t2`.`product` FROM `users` AS `t0` INNER JOIN `orders` AS `t1` ON (`t0`.`id` = `t1`.`user_id`) INNER JOIN `order_lines` AS `t2` ON (`t1`.`id` = `t2`.`order_id`) WHERE (`t1`.`total` > ?)",
			},
			wantArguments: []any{20},
		},
	}
	for _, fixture := range fixtures {
		for _, test := range tests {
			t.Run(fixture.name+"/"+test.name, func(t *testing.T) {
				gotSQL, gotArguments, err := test.query(fixture.withoutConnection())
				if err != nil {
					t.Fatal(err)
				}
				if want := test.wantSQL[fixture.name]; gotSQL != want {
					t.Errorf("sql\n got: %s\nwant: %s", gotSQL, want)
				}
				if !slices.Equal(gotArguments, test.wantArguments) {
					t.Errorf("arguments: got %v, want %v", gotArguments, test.wantArguments)
				}
			})
		}
	}
}

func TestJoinRefusesWhatItCannotExpress(t *testing.T) {
	db := fixtures[0].withoutConnection()

	_, _, err := linq.Join(db.Source[User](), db.Source[Order]().Take(1), func(u User) int { return u.ID }, func(o Order) int { return o.UserID }).
		Select(func(p userOrder) int { return p.Right.Total }).
		ToSQL()

	if err == nil || !strings.Contains(err.Error(), "inner query of a join can only have Where") {
		t.Errorf("got %v", err)
	}
}

func TestJoinedRowsCannotBeListedWithoutSelect(t *testing.T) {
	db := fixtures[0].withoutConnection()

	_, err := linq.Join(db.Source[User](), db.Source[Order](), func(u User) int { return u.ID }, func(o Order) int { return o.UserID }).
		ToList(context.Background())

	if err == nil || !strings.Contains(err.Error(), "pick the columns you need with Select") {
		t.Errorf("got %v", err)
	}
}

func TestJoinOnTheDatabase(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			db := fixture.withDatabase(t)
			ctx := context.Background()
			joined := func() linq.Query[userOrder] {
				return linq.Join(db.Source[User](), db.Source[Order](), func(u User) int { return u.ID }, func(o Order) int { return o.UserID })
			}

			t.Run("every pair in order", func(t *testing.T) {
				rows, err := joined().
					OrderBy(func(p userOrder) any { return p.Right.Total }).
					Select(func(p userOrder) UserOrder { return UserOrder{Name: p.Left.Name, Total: p.Right.Total} }).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				want := []UserOrder{{"Cid", 10}, {"Ann", 50}, {"Ann", 70}}
				if !slices.Equal(rows, want) {
					t.Errorf("got %v, want %v", rows, want)
				}
			})

			t.Run("a condition on both rows", func(t *testing.T) {
				minTotal := 20
				rows, err := joined().
					Where(func(p userOrder) bool { return p.Right.Total > minTotal && p.Left.Age >= 18 }).
					OrderByDescending(func(p userOrder) any { return p.Right.Total }).
					Select(func(p userOrder) UserOrder { return UserOrder{Name: p.Left.Name, Total: p.Right.Total} }).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				want := []UserOrder{{"Ann", 70}, {"Ann", 50}}
				if !slices.Equal(rows, want) {
					t.Errorf("got %v, want %v", rows, want)
				}
			})

			t.Run("conditions on each query before the join", func(t *testing.T) {
				minTotal := 20
				adult := linq.NewPredicate(func(u User) bool { return u.Age >= 18 })
				rows, err := linq.Join(
					db.Source[User]().Where(adult),
					db.Source[Order]().Where(func(o Order) bool { return o.Total > minTotal }),
					func(u User) int { return u.ID },
					func(o Order) int { return o.UserID },
				).
					OrderBy(func(p userOrder) any { return p.Right.Total }).
					Select(func(p userOrder) UserOrder { return UserOrder{Name: p.Left.Name, Total: p.Right.Total} }).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				want := []UserOrder{{"Ann", 50}, {"Ann", 70}}
				if !slices.Equal(rows, want) {
					t.Errorf("got %v, want %v", rows, want)
				}
			})

			t.Run("paging and counting", func(t *testing.T) {
				rows, err := joined().
					OrderByDescending(func(p userOrder) any { return p.Right.Total }).
					Skip(1).Take(1).
					Select(func(p userOrder) int { return p.Right.Total }).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				count, err := joined().CountRows(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(rows, []int{50}) || count != 3 {
					t.Errorf("rows %v, count %d", rows, count)
				}
			})

			t.Run("a subquery in a joined lambda", func(t *testing.T) {
				rows, err := joined().
					Where(func(p userOrder) bool {
						return db.Source[Order]().Where(func(other Order) bool { return other.UserID == p.Left.ID }).Count() > 1
					}).
					OrderBy(func(p userOrder) any { return p.Right.Total }).
					Select(func(p userOrder) int { return p.Right.Total }).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(rows, []int{50, 70}) {
					t.Errorf("got %v, want [50 70]", rows)
				}
			})

			t.Run("a left join keeps the users without orders", func(t *testing.T) {
				rows, err := linq.LeftJoin(db.Source[User](), db.Source[Order](), func(u User) int { return u.ID }, func(o Order) int { return o.UserID }).
					OrderBy(func(p userMaybeOrder) any { return p.Left.Name }).
					ThenBy(func(p userMaybeOrder) any { return p.Right.Total }).
					Select(func(p userMaybeOrder) UserMaybeOrder { return UserMaybeOrder{Name: p.Left.Name, Total: &p.Right.Total} }).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if got := describeMaybeOrders(rows); got != "Ann:50 Ann:70 Bob:- Cid:10 Dee:-" {
					t.Errorf("got %s", got)
				}
			})

			t.Run("a left join finds the users without orders", func(t *testing.T) {
				names, err := linq.LeftJoin(db.Source[User](), db.Source[Order](), func(u User) int { return u.ID }, func(o Order) int { return o.UserID }).
					Where(func(p userMaybeOrder) bool { return p.Right == nil }).
					OrderBy(func(p userMaybeOrder) any { return p.Left.Name }).
					Select(func(p userMaybeOrder) string { return p.Left.Name }).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(names, []string{"Bob", "Dee"}) {
					t.Errorf("got %v, want [Bob Dee]", names)
				}
			})

			t.Run("a condition of the inner query of a left join decides what matches", func(t *testing.T) {
				rows, err := linq.LeftJoin(
					db.Source[User](),
					db.Source[Order]().Where(func(o Order) bool { return o.Total > 60 }),
					func(u User) int { return u.ID },
					func(o Order) int { return o.UserID },
				).
					OrderBy(func(p userMaybeOrder) any { return p.Left.Name }).
					Select(func(p userMaybeOrder) UserMaybeOrder { return UserMaybeOrder{Name: p.Left.Name, Total: &p.Right.Total} }).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if got := describeMaybeOrders(rows); got != "Ann:70 Bob:- Cid:- Dee:-" {
					t.Errorf("got %s", got)
				}
			})

			t.Run("three tables", func(t *testing.T) {
				minTotal := 20
				rows, err := linq.Join(
					joined(),
					db.Source[OrderLine](),
					func(p userOrder) int { return p.Right.ID },
					func(l OrderLine) int { return l.OrderID },
				).
					Where(func(p userOrderLine) bool { return p.Left.Right.Total > minTotal }).
					OrderBy(func(p userOrderLine) any { return p.Right.Product }).
					Select(func(p userOrderLine) UserLine { return UserLine{Name: p.Left.Left.Name, Product: p.Right.Product} }).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				want := []UserLine{{"Ann", "ink"}, {"Ann", "pad"}, {"Ann", "pen"}}
				if !slices.Equal(rows, want) {
					t.Errorf("got %v, want %v", rows, want)
				}
			})

			t.Run("a composite key", func(t *testing.T) {
				rows, err := linq.Join(
					db.Source[Stock](),
					db.Source[Price](),
					func(s Stock) stockKey { return stockKey{Warehouse: s.Warehouse, Sku: s.Sku} },
					func(p Price) stockKey { return stockKey{Sku: p.Sku, Warehouse: p.Warehouse} },
				).
					OrderBy(func(p stockPrice) any { return p.Left.Warehouse }).
					Select(func(p stockPrice) StockValue {
						return StockValue{Warehouse: p.Left.Warehouse, Sku: p.Left.Sku, Value: p.Left.Quantity * p.Right.Amount}
					}).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				want := []StockValue{{"A", "x", 500}, {"B", "x", 990}}
				if !slices.Equal(rows, want) {
					t.Errorf("got %v, want %v", rows, want)
				}
			})
		})
	}
}

// stockKey is a key with two parts. The parts are matched by field name.
type stockKey struct{ Warehouse, Sku string }

func describeMaybeOrders(rows []UserMaybeOrder) string {
	described := make([]string, len(rows))
	for index, row := range rows {
		total := "-"
		if row.Total != nil {
			total = strconv.Itoa(*row.Total)
		}
		described[index] = row.Name + ":" + total
	}
	return strings.Join(described, " ")
}

// pairKey is a key with two parts. The parts are matched by field name.
type pairKey struct{ First, Second int }

func TestJoinOnACompositeKey(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			db := fixture.withoutConnection()

			statement, _, err := linq.Join(db.Source[User](), db.Source[Order](),
				func(u User) pairKey { return pairKey{First: u.ID, Second: u.Age} },
				func(o Order) pairKey { return pairKey{Second: o.Total, First: o.UserID} },
			).
				Select(func(p userOrder) int { return p.Right.Total }).
				ToSQL()

			if err != nil {
				t.Fatal(err)
			}
			quote := fixture.dialect.QuoteIdentifier
			on := " ON ((" + quote("t0") + "." + quote("id") + " = " + quote("t1") + "." + quote("user_id") + ") AND (" +
				quote("t0") + "." + quote("age") + " = " + quote("t1") + "." + quote("total") + "))"
			if !strings.Contains(statement, on) {
				t.Errorf("the statement lacks the key conditions\nwant: %s\ngot:  %s", on, statement)
			}
		})
	}
}
