package example

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/The127/golinq/linq"
)

// UserTotals is what the orders of one user add up to.
type UserTotals struct {
	UserID  int
	Orders  int
	Total   int
	Average float64
	Largest int
}

// UserAndTotal is the key that groups orders by two columns.
type UserAndTotal struct {
	UserID int
	Total  int
}

// average is how a database writes the AVG of a column. MySQL casts it to a double, because its AVG
// of a whole number is a DECIMAL with four digits.
func average(fixture dialectFixture, column string) string {
	if fixture.dialect.QuoteIdentifier("a") == "`a`" {
		return "AVG(CAST(" + column + " AS DOUBLE))"
	}

	return "AVG(" + column + ")"
}

func TestGroupBySQL(t *testing.T) {
	minOrders := 1
	for _, fixture := range fixtures {
		quote := fixture.dialect.QuoteIdentifier
		placeholder := fixture.dialect.Placeholder
		t.Run(fixture.name, func(t *testing.T) {
			db := fixture.withoutConnection()

			t.Run("one column with aggregates and a condition on the groups", func(t *testing.T) {
				statement, arguments, err := db.Source[Order]().
					Where(func(o Order) bool { return o.Total > 0 }).
					GroupBy(func(o Order) int { return o.UserID }).
					Where(func(g linq.Group[int, Order]) bool { return g.Count() > minOrders }).
					Select(func(g linq.Group[int, Order]) UserTotals {
						return UserTotals{
							UserID:  g.Key,
							Orders:  g.Count(),
							Total:   g.Sum(func(o Order) int { return o.Total }),
							Average: g.Avg(func(o Order) int { return o.Total }),
							Largest: g.Max(func(o Order) int { return o.Total }),
						}
					}).
					ToSQL()

				if err != nil {
					t.Fatal(err)
				}
				want := "SELECT " + quote("t0") + "." + quote("user_id") + ", COUNT(*), SUM(" + quote("t0") + "." + quote("total") + "), " + average(fixture, quote("t0")+"."+quote("total")) + ", MAX(" + quote("t0") + "." + quote("total") + ")" +
					" FROM " + quote("orders") + " AS " + quote("t0") +
					" WHERE (" + quote("t0") + "." + quote("total") + " > " + placeholder(1) + ")" +
					" GROUP BY " + quote("t0") + "." + quote("user_id") +
					" HAVING (COUNT(*) > " + placeholder(2) + ")"
				if statement != want {
					t.Errorf("got:  %s\nwant: %s", statement, want)
				}
				if !slices.Equal(arguments, []any{0, 1}) {
					t.Errorf("arguments: got %v, want [0 1]", arguments)
				}
			})

			t.Run("two columns", func(t *testing.T) {
				statement, _, err := db.Source[Order]().
					GroupBy(func(o Order) UserAndTotal { return UserAndTotal{UserID: o.UserID, Total: o.Total} }).
					Select(func(g linq.Group[UserAndTotal, Order]) UserTotals {
						return UserTotals{UserID: g.Key.UserID, Total: g.Key.Total, Orders: g.Count()}
					}).
					ToSQL()

				if err != nil {
					t.Fatal(err)
				}
				user, total := quote("t0")+"."+quote("user_id"), quote("t0")+"."+quote("total")
				want := "SELECT " + user + ", " + total + ", COUNT(*) FROM " + quote("orders") + " AS " + quote("t0") + " GROUP BY " + user + ", " + total
				if statement != want {
					t.Errorf("got:  %s\nwant: %s", statement, want)
				}
			})

			t.Run("a number in the key is written into the SQL", func(t *testing.T) {
				bucket := 40
				statement, arguments, err := db.Source[Order]().
					GroupBy(func(o Order) int { return o.Total % bucket }).
					Select(func(g linq.Group[int, Order]) UserTotals { return UserTotals{Total: g.Key, Orders: g.Count()} }).
					ToSQL()

				if err != nil {
					t.Fatal(err)
				}
				column := quote("t0") + "." + quote("total")
				want := "SELECT (" + column + " % 40), COUNT(*) FROM " + quote("orders") + " AS " + quote("t0") + " GROUP BY (" + column + " % 40)"
				if statement != want || len(arguments) != 0 {
					t.Errorf("got:  %s %v\nwant: %s", statement, arguments, want)
				}
			})

			t.Run("dividing integers truncates like Go", func(t *testing.T) {
				statement, _, err := db.Source[Order]().
					Where(func(o Order) bool { return o.Total/20 == 2 }).
					ToSQL()

				if err != nil {
					t.Fatal(err)
				}
				operator := map[string]string{"postgres": " / ", "mysql": " DIV "}[fixture.name]
				want := "(" + quote("t0") + "." + quote("total") + operator + placeholder(1) + ")"
				if !strings.Contains(statement, want) {
					t.Errorf("got %s, want it to have %s", statement, want)
				}
			})

			t.Run("a text in the key is refused", func(t *testing.T) {
				suffix := "!"
				_, _, err := db.Source[User]().
					GroupBy(func(u User) string { return u.Name + suffix }).
					Select(func(g linq.Group[string, User]) int { return g.Count() }).
					ToSQL()

				if err == nil || !strings.Contains(err.Error(), "can only hold numbers") {
					t.Errorf("got %v", err)
				}
			})

			t.Run("sorting and paging the groups", func(t *testing.T) {
				one := 1
				statement, _, err := db.Source[Order]().
					GroupBy(func(o Order) int { return o.UserID }).
					OrderByDescending(func(g linq.Group[int, Order]) any { return g.Sum(func(o Order) int { return o.Total }) }).
					ThenBy(func(g linq.Group[int, Order]) any { return g.Key }).
					Take(1).
					Select(func(g linq.Group[int, Order]) int { return g.Key }).
					ToSQL()

				if err != nil {
					t.Fatal(err)
				}
				user, total := quote("t0")+"."+quote("user_id"), quote("t0")+"."+quote("total")
				want := "SELECT " + user + " FROM " + quote("orders") + " AS " + quote("t0") + " GROUP BY " + user +
					" ORDER BY SUM(" + total + ") DESC, " + user + fixture.dialect.Paging(&one, nil)
				if statement != want {
					t.Errorf("got:  %s\nwant: %s", statement, want)
				}
			})

			t.Run("distinct values", func(t *testing.T) {
				statement, _, err := db.Source[Order]().
					Select(func(o Order) int { return o.UserID }).
					Distinct().
					ToSQL()

				if err != nil {
					t.Fatal(err)
				}
				want := "SELECT DISTINCT " + quote("t0") + "." + quote("user_id") + " FROM " + quote("orders") + " AS " + quote("t0")
				if statement != want {
					t.Errorf("got:  %s\nwant: %s", statement, want)
				}
			})

			t.Run("sorting before the grouping is refused", func(t *testing.T) {
				_, _, err := db.Source[Order]().
					OrderBy(func(o Order) any { return o.Total }).
					GroupBy(func(o Order) int { return o.UserID }).
					Select(func(g linq.Group[int, Order]) int { return g.Count() }).
					ToSQL()

				if err == nil || !strings.Contains(err.Error(), "must come after GroupBy") {
					t.Errorf("got %v", err)
				}
			})

			t.Run("the whole key of two columns can't be read as one value", func(t *testing.T) {
				_, _, err := db.Source[Order]().
					GroupBy(func(o Order) UserAndTotal { return UserAndTotal{UserID: o.UserID, Total: o.Total} }).
					Select(func(g linq.Group[UserAndTotal, Order]) UserAndTotal { return g.Key }).
					ToSQL()

				if err == nil || !strings.Contains(err.Error(), "has more than one column") {
					t.Errorf("got %v", err)
				}
			})
		})
	}
}

func TestGroupByOnTheDatabase(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			db := fixture.withDatabase(t)
			ctx := context.Background()

			t.Run("one column", func(t *testing.T) {
				totals, err := db.Source[Order]().
					GroupBy(func(o Order) int { return o.UserID }).
					Select(func(g linq.Group[int, Order]) UserTotals {
						return UserTotals{
							UserID:  g.Key,
							Orders:  g.Count(),
							Total:   g.Sum(func(o Order) int { return o.Total }),
							Average: g.Avg(func(o Order) int { return o.Total }),
							Largest: g.Max(func(o Order) int { return o.Total }),
						}
					}).
					ToList(ctx)

				if err != nil {
					t.Fatal(err)
				}
				slices.SortFunc(totals, func(a, b UserTotals) int { return a.UserID - b.UserID })
				want := []UserTotals{{UserID: 1, Orders: 2, Total: 120, Average: 60, Largest: 70}, {UserID: 3, Orders: 1, Total: 10, Average: 10, Largest: 10}}
				if !slices.Equal(totals, want) {
					t.Errorf("got %v, want %v", totals, want)
				}
			})

			t.Run("a condition on the groups", func(t *testing.T) {
				minOrders := 1
				totals, err := db.Source[Order]().
					GroupBy(func(o Order) int { return o.UserID }).
					Where(func(g linq.Group[int, Order]) bool { return g.Count() > minOrders }).
					Select(func(g linq.Group[int, Order]) UserTotals { return UserTotals{UserID: g.Key, Orders: g.Count()} }).
					ToList(ctx)

				if err != nil || len(totals) != 1 || totals[0].UserID != 1 || totals[0].Orders != 2 {
					t.Errorf("got %v, %v", totals, err)
				}
			})

			t.Run("a calculated key", func(t *testing.T) {
				bucket := 40
				totals, err := db.Source[Order]().
					GroupBy(func(o Order) int { return o.Total % bucket }).
					Select(func(g linq.Group[int, Order]) UserTotals { return UserTotals{Total: g.Key, Orders: g.Count()} }).
					ToList(ctx)

				if err != nil {
					t.Fatal(err)
				}
				slices.SortFunc(totals, func(a, b UserTotals) int { return a.Total - b.Total })
				want := []UserTotals{{Total: 10, Orders: 2}, {Total: 30, Orders: 1}}
				if !slices.Equal(totals, want) {
					t.Errorf("got %v, want %v", totals, want)
				}
			})

			t.Run("integer division in a key", func(t *testing.T) {
				totals, err := db.Source[Order]().
					GroupBy(func(o Order) int { return o.Total / 20 }).
					Select(func(g linq.Group[int, Order]) UserTotals { return UserTotals{Total: g.Key, Orders: g.Count()} }).
					ToList(ctx)

				if err != nil {
					t.Fatal(err)
				}
				slices.SortFunc(totals, func(a, b UserTotals) int { return a.Total - b.Total })
				want := []UserTotals{{Total: 0, Orders: 1}, {Total: 2, Orders: 1}, {Total: 3, Orders: 1}}
				if !slices.Equal(totals, want) {
					t.Errorf("got %v, want %v", totals, want)
				}
			})

			t.Run("the biggest group first", func(t *testing.T) {
				totals, err := db.Source[Order]().
					GroupBy(func(o Order) int { return o.UserID }).
					OrderByDescending(func(g linq.Group[int, Order]) any { return g.Sum(func(o Order) int { return o.Total }) }).
					Take(1).
					Select(func(g linq.Group[int, Order]) UserTotals {
						return UserTotals{UserID: g.Key, Total: g.Sum(func(o Order) int { return o.Total })}
					}).
					ToList(ctx)

				if err != nil || len(totals) != 1 || totals[0].UserID != 1 || totals[0].Total != 120 {
					t.Errorf("got %v, %v", totals, err)
				}
				smallest, err := db.Source[Order]().
					GroupBy(func(o Order) int { return o.UserID }).
					OrderBy(func(g linq.Group[int, Order]) any { return g.Count() }).
					Skip(1).
					Select(func(g linq.Group[int, Order]) int { return g.Key }).
					ToList(ctx)
				if err != nil || !slices.Equal(smallest, []int{1}) {
					t.Errorf("after skipping the smallest group: got %v, %v", smallest, err)
				}
			})

			t.Run("distinct values", func(t *testing.T) {
				users, err := db.Source[Order]().
					Select(func(o Order) int { return o.UserID }).
					Distinct().
					ToList(ctx)

				slices.Sort(users)
				if err != nil || !slices.Equal(users, []int{1, 3}) {
					t.Errorf("got %v, %v", users, err)
				}
			})

			t.Run("two columns", func(t *testing.T) {
				totals, err := db.Source[Order]().
					GroupBy(func(o Order) UserAndTotal { return UserAndTotal{UserID: o.UserID, Total: o.Total} }).
					Select(func(g linq.Group[UserAndTotal, Order]) UserTotals {
						return UserTotals{UserID: g.Key.UserID, Total: g.Key.Total, Orders: g.Count()}
					}).
					ToList(ctx)

				if err != nil || len(totals) != 3 {
					t.Errorf("got %v, %v", totals, err)
				}
			})
		})
	}
}

// Go truncates toward zero for / and %, so a negative number has a negative
// remainder. The databases have to agree with that.
func TestArithmeticOfNegativeNumbersMatchesGo(t *testing.T) {
	totals := []int{50, 70, 10}
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			db := fixture.withDatabase(t)
			ctx := context.Background()

			remainders, err := db.Source[Order]().
				OrderBy(func(o Order) any { return o.ID }).
				Select(func(o Order) int { return (o.Total - 60) % 7 }).
				ToList(ctx)
			if err != nil {
				t.Fatal(err)
			}
			quotients, err := db.Source[Order]().
				OrderBy(func(o Order) any { return o.ID }).
				Select(func(o Order) int { return (o.Total - 60) / 7 }).
				ToList(ctx)
			if err != nil {
				t.Fatal(err)
			}

			var wantRemainders, wantQuotients []int
			for _, total := range totals {
				wantRemainders = append(wantRemainders, (total-60)%7)
				wantQuotients = append(wantQuotients, (total-60)/7)
			}
			if !slices.Equal(remainders, wantRemainders) {
				t.Errorf("remainders: got %v, want %v", remainders, wantRemainders)
			}
			if !slices.Equal(quotients, wantQuotients) {
				t.Errorf("quotients: got %v, want %v", quotients, wantQuotients)
			}
		})
	}
}
