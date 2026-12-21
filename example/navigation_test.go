package example

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/The127/golinq/linq"
)

func TestNavigationToSQL(t *testing.T) {
	minTotal := 60
	bigOrder := linq.NewPredicate(func(o Order) bool { return o.Total > minTotal })

	tests := []struct {
		name          string
		query         func(db *linq.DB) (string, []any, error)
		wantWhere     map[string]string
		wantArguments []any
	}{
		{
			name: "any",
			query: func(db *linq.DB) (string, []any, error) {
				return db.Source[User]().Where(func(u User) bool { return u.Orders.Any() }).ToSQL()
			},
			wantWhere: map[string]string{
				"postgres": `EXISTS (SELECT 1 FROM "orders" AS "t1" WHERE ("t1"."user_id" = "t0"."id"))`,
				"mysql":    "EXISTS (SELECT 1 FROM `orders` AS `t1` WHERE (`t1`.`user_id` = `t0`.`id`))",
			},
		},
		{
			name: "a condition and a count",
			query: func(db *linq.DB) (string, []any, error) {
				return db.Source[User]().Where(func(u User) bool {
					return u.Orders.Where(func(o Order) bool { return o.Total > minTotal }).Count() > 1
				}).ToSQL()
			},
			wantWhere: map[string]string{
				"postgres": `((SELECT COUNT(*) FROM "orders" AS "t1" WHERE ("t1"."user_id" = "t0"."id") AND ("t1"."total" > $1)) > $2)`,
				"mysql":    "((SELECT COUNT(*) FROM `orders` AS `t1` WHERE (`t1`.`user_id` = `t0`.`id`) AND (`t1`.`total` > ?)) > ?)",
			},
			wantArguments: []any{60, 1},
		},
		{
			name: "a sum and a predicate",
			query: func(db *linq.DB) (string, []any, error) {
				return db.Source[User]().Where(func(u User) bool {
					return u.Orders.Where(bigOrder).Sum(func(o Order) int { return o.Total }) > 100
				}).ToSQL()
			},
			wantWhere: map[string]string{
				"postgres": `((SELECT SUM("t1"."total") FROM "orders" AS "t1" WHERE ("t1"."user_id" = "t0"."id") AND ("t1"."total" > $1)) > $2)`,
				"mysql":    "((SELECT SUM(`t1`.`total`) FROM `orders` AS `t1` WHERE (`t1`.`user_id` = `t0`.`id`) AND (`t1`.`total` > ?)) > ?)",
			},
			wantArguments: []any{60, 100},
		},
	}
	for _, fixture := range fixtures {
		for _, test := range tests {
			t.Run(fixture.name+"/"+test.name, func(t *testing.T) {
				statement, arguments, err := test.query(fixture.withoutConnection())

				if err != nil {
					t.Fatal(err)
				}
				quote := fixture.dialect.QuoteIdentifier
				columns := quote("t0") + "." + quote("id") + ", " + quote("t0") + "." + quote("name") + ", " + quote("t0") + "." + quote("age") +
					", " + quote("t0") + "." + quote("email") + ", " + quote("t0") + "." + quote("created_at")
				want := "SELECT " + columns + " FROM " + quote("users") + " AS " + quote("t0") + " WHERE " + test.wantWhere[fixture.name]
				if statement != want {
					t.Errorf("sql\n got: %s\nwant: %s", statement, want)
				}
				if !slices.Equal(arguments, test.wantArguments) {
					t.Errorf("arguments: got %v, want %v", arguments, test.wantArguments)
				}
			})
		}
	}
}

func TestNavigationOnTheDatabase(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			db := fixture.withDatabase(t)
			ctx := context.Background()
			namesWhere := func(t *testing.T, condition linq.Predicate[User]) string {
				t.Helper()
				users, err := db.Source[User]().Where(condition).OrderBy(func(u User) any { return u.Name }).ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				return names(users)
			}

			t.Run("users with orders", func(t *testing.T) {
				if got := namesWhere(t, linq.NewPredicate(func(u User) bool { return u.Orders.Any() })); got != "Ann,Cid" {
					t.Errorf("got %s, want Ann,Cid", got)
				}
			})

			t.Run("users without orders", func(t *testing.T) {
				if got := namesWhere(t, linq.NewPredicate(func(u User) bool { return !u.Orders.Any() })); got != "Bob,Dee" {
					t.Errorf("got %s, want Bob,Dee", got)
				}
			})

			t.Run("a count with a condition", func(t *testing.T) {
				minTotal := 20
				got := namesWhere(t, linq.NewPredicate(func(u User) bool {
					return u.Orders.Where(func(o Order) bool { return o.Total > minTotal }).Count() > 1
				}))
				if got != "Ann" {
					t.Errorf("got %s, want Ann", got)
				}
			})

			t.Run("a sum, a minimum and a maximum", func(t *testing.T) {
				if got := namesWhere(t, linq.NewPredicate(func(u User) bool { return u.Orders.Sum(func(o Order) int { return o.Total }) > 100 })); got != "Ann" {
					t.Errorf("sum: got %s, want Ann", got)
				}
				if got := namesWhere(t, linq.NewPredicate(func(u User) bool { return u.Orders.Min(func(o Order) int { return o.Total }) < 20 })); got != "Cid" {
					t.Errorf("min: got %s, want Cid", got)
				}
				if got := namesWhere(t, linq.NewPredicate(func(u User) bool { return u.Orders.Max(func(o Order) int { return o.Total }) == 70 })); got != "Ann" {
					t.Errorf("max: got %s, want Ann", got)
				}
			})

			t.Run("a predicate", func(t *testing.T) {
				bigOrder := linq.NewPredicate(func(o Order) bool { return o.Total > 60 })
				if got := namesWhere(t, linq.NewPredicate(func(u User) bool { return u.Orders.Where(bigOrder).Any() })); got != "Ann" {
					t.Errorf("got %s, want Ann", got)
				}
			})

			t.Run("in a joined lambda", func(t *testing.T) {
				rows, err := linq.Join(db.Source[Order](), db.Source[User](), func(o Order) int { return o.UserID }, func(u User) int { return u.ID }).
					Where(func(p linq.Pair[Order, User]) bool { return p.Right.Orders.Count() > 1 }).
					OrderBy(func(p linq.Pair[Order, User]) any { return p.Left.Total }).
					Select(func(p linq.Pair[Order, User]) int { return p.Left.Total }).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(rows, []int{50, 70}) {
					t.Errorf("got %v, want [50 70]", rows)
				}
			})

			t.Run("the field is not a column", func(t *testing.T) {
				users, err := db.Source[User]().Where(func(u User) bool { return u.ID == 1 }).ToList(ctx)
				if err != nil || len(users) != 1 {
					t.Fatalf("got %v, %v", users, err)
				}
			})
		})
	}
}

func TestReferenceToSQL(t *testing.T) {
	tests := []struct {
		name          string
		query         func(db *linq.DB) (string, []any, error)
		wantSQL       map[string]string
		wantArguments []any
	}{
		{
			name: "two columns of the same reference share one join",
			query: func(db *linq.DB) (string, []any, error) {
				return db.Source[Order]().Where(func(o Order) bool { return o.User.Row.Age >= 18 && o.User.Row.Name != "Bob" }).ToSQL()
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t0"."id", "t0"."user_id", "t0"."total" FROM "orders" AS "t0" LEFT JOIN "users" AS "t1" ON ("t0"."user_id" = "t1"."id") WHERE (("t1"."age" >= $1) AND ("t1"."name" <> $2))`,
				"mysql":    "SELECT `t0`.`id`, `t0`.`user_id`, `t0`.`total` FROM `orders` AS `t0` LEFT JOIN `users` AS `t1` ON (`t0`.`user_id` = `t1`.`id`) WHERE ((`t1`.`age` >= ?) AND (`t1`.`name` <> ?))",
			},
			wantArguments: []any{18, "Bob"},
		},
		{
			name: "a column of the reference in the result",
			query: func(db *linq.DB) (string, []any, error) {
				return db.Source[Order]().
					OrderBy(func(o Order) any { return o.User.Row.Name }).
					Select(func(o Order) UserOrder { return UserOrder{Name: o.User.Row.Name, Total: o.Total} }).
					ToSQL()
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t1"."name", "t0"."total" FROM "orders" AS "t0" LEFT JOIN "users" AS "t1" ON ("t0"."user_id" = "t1"."id") ORDER BY "t1"."name"`,
				"mysql":    "SELECT `t1`.`name`, `t0`.`total` FROM `orders` AS `t0` LEFT JOIN `users` AS `t1` ON (`t0`.`user_id` = `t1`.`id`) ORDER BY `t1`.`name`",
			},
		},
		{
			name: "a reference of a reference",
			query: func(db *linq.DB) (string, []any, error) {
				return db.Source[OrderLine]().
					Where(func(l OrderLine) bool { return l.Order.Row.User.Row.Age >= 18 }).
					Select(func(l OrderLine) string { return l.Product }).
					ToSQL()
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t0"."product" FROM "order_lines" AS "t0" LEFT JOIN "orders" AS "t1" ON ("t0"."order_id" = "t1"."id") LEFT JOIN "users" AS "t2" ON ("t1"."user_id" = "t2"."id") WHERE ("t2"."age" >= $1)`,
				"mysql":    "SELECT `t0`.`product` FROM `order_lines` AS `t0` LEFT JOIN `orders` AS `t1` ON (`t0`.`order_id` = `t1`.`id`) LEFT JOIN `users` AS `t2` ON (`t1`.`user_id` = `t2`.`id`) WHERE (`t2`.`age` >= ?)",
			},
			wantArguments: []any{18},
		},
	}
	for _, fixture := range fixtures {
		for _, test := range tests {
			t.Run(fixture.name+"/"+test.name, func(t *testing.T) {
				statement, arguments, err := test.query(fixture.withoutConnection())

				if err != nil {
					t.Fatal(err)
				}
				if want := test.wantSQL[fixture.name]; statement != want {
					t.Errorf("sql\n got: %s\nwant: %s", statement, want)
				}
				if !slices.Equal(arguments, test.wantArguments) {
					t.Errorf("arguments: got %v, want %v", arguments, test.wantArguments)
				}
			})
		}
	}
}

func TestReferenceInASubqueryIsRefused(t *testing.T) {
	db := fixtures[0].withoutConnection()

	_, _, err := db.Source[User]().
		Where(func(u User) bool {
			return db.Source[Order]().Where(func(o Order) bool { return o.UserID == u.ID && o.User.Row.Age > 1 }).Any()
		}).
		ToSQL()

	if err == nil || !strings.Contains(err.Error(), "from the rows of a subquery") {
		t.Errorf("got %v", err)
	}
}

func TestReferenceOnTheDatabase(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			db := fixture.withDatabase(t)
			ctx := context.Background()

			t.Run("a condition on the reference", func(t *testing.T) {
				totals, err := db.Source[Order]().
					Where(func(o Order) bool { return o.User.Row.Name == "Ann" }).
					OrderBy(func(o Order) any { return o.Total }).
					Select(func(o Order) int { return o.Total }).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(totals, []int{50, 70}) {
					t.Errorf("got %v, want [50 70]", totals)
				}
			})

			t.Run("a column of the reference in the result", func(t *testing.T) {
				rows, err := db.Source[Order]().
					OrderBy(func(o Order) any { return o.Total }).
					Select(func(o Order) UserOrder { return UserOrder{Name: o.User.Row.Name, Total: o.Total} }).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				want := []UserOrder{{"Cid", 10}, {"Ann", 50}, {"Ann", 70}}
				if !slices.Equal(rows, want) {
					t.Errorf("got %v, want %v", rows, want)
				}
			})

			t.Run("a reference of a reference", func(t *testing.T) {
				products, err := db.Source[OrderLine]().
					Where(func(l OrderLine) bool { return l.Order.Row.User.Row.Name == "Ann" }).
					OrderBy(func(l OrderLine) any { return l.Product }).
					Select(func(l OrderLine) string { return l.Product }).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(products, []string{"ink", "pad", "pen"}) {
					t.Errorf("got %v, want [ink pad pen]", products)
				}
			})

			t.Run("counting and listing whole rows", func(t *testing.T) {
				count, err := db.Source[Order]().Where(func(o Order) bool { return o.User.Row.Age > 40 }).CountRows(ctx)
				if err != nil {
					t.Fatal(err)
				}
				orders, err := db.Source[Order]().Where(func(o Order) bool { return o.User.Row.Age > 40 }).ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if count != 1 || len(orders) != 1 || orders[0].Total != 10 {
					t.Errorf("count %d, orders %v", count, orders)
				}
			})

			t.Run("a navigation of the reference", func(t *testing.T) {
				totals, err := db.Source[Order]().
					Where(func(o Order) bool { return o.User.Row.Orders.Count() > 1 }).
					OrderBy(func(o Order) any { return o.Total }).
					Select(func(o Order) int { return o.Total }).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(totals, []int{50, 70}) {
					t.Errorf("got %v, want [50 70]", totals)
				}
			})

			t.Run("the reference of a joined row", func(t *testing.T) {
				names, err := linq.Join(db.Source[User](), db.Source[OrderLine](), func(u User) int { return u.ID }, func(l OrderLine) int { return l.ID }).
					Where(func(p linq.Pair[User, OrderLine]) bool { return p.Right.Order.Row.Total == 50 }).
					Select(func(p linq.Pair[User, OrderLine]) string { return p.Left.Name }).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				// Lines 1 and 2 belong to order 1, which costs 50. Users 1 and 2 are Ann and Bob.
				slices.Sort(names)
				if !slices.Equal(names, []string{"Ann", "Bob"}) {
					t.Errorf("got %v, want [Ann Bob]", names)
				}
			})
		})
	}
}
