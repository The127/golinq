package example

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/The127/golinq/linq"
)

func names(users []User) string {
	result := make([]string, len(users))
	for index, user := range users {
		result[index] = user.Name
	}
	return strings.Join(result, ",")
}

// TestDatabase runs the same behaviour against every database that is configured.
func TestDatabase(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			db := fixture.withDatabase(t)
			ctx := context.Background()

			t.Run("where, order and take", func(t *testing.T) {
				minAge := 18
				users, err := db.Source[User]().
					Where(func(u User) bool { return u.Age >= minAge && u.Email != nil }).
					OrderByDescending(func(u User) any { return u.Age }).
					Take(5).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if got := names(users); got != "Ann,Dee" {
					t.Errorf("got %s", got)
				}
				if users[0].Email == nil || *users[0].Email != "ann@example.com" {
					t.Errorf("email not loaded: %v", users[0].Email)
				}
				if users[0].CreatedAt.IsZero() {
					t.Error("created_at not loaded")
				}
			})

			t.Run("skip without take", func(t *testing.T) {
				users, err := db.Source[User]().
					OrderBy(func(u User) any { return u.Age }).
					Skip(2).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if got := names(users); got != "Ann,Cid" {
					t.Errorf("got %s", got)
				}
			})

			t.Run("string functions", func(t *testing.T) {
				part := "E"
				users, err := db.Source[User]().
					Where(func(u User) bool { return strings.Contains(strings.ToUpper(u.Name), part) }).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if got := names(users); got != "Dee" {
					t.Errorf("got %s", got)
				}
			})

			t.Run("count and first", func(t *testing.T) {
				count, err := db.Source[User]().
					Where(func(u User) bool { return u.Email == nil }).
					Skip(1).
					CountRows(ctx)
				if err != nil || count != 2 {
					t.Errorf("count: got %d, %v", count, err)
				}
				_, err = db.Source[User]().
					Where(func(u User) bool { return u.Age > 100 }).
					First(ctx)
				if err != linq.ErrNotFound {
					t.Errorf("first: got %v, want ErrNotFound", err)
				}
			})

			t.Run("select into a struct", func(t *testing.T) {
				suffix := "!"
				summaries, err := db.Source[User]().
					OrderBy(func(u User) any { return u.Age }).
					Take(2).
					Select(func(u User) UserSummary { return UserSummary{Label: u.Name + suffix, Years: u.Age + 1} }).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				want := []UserSummary{{"Bob!", 18}, {"Dee!", 23}}
				if len(summaries) != 2 || summaries[0] != want[0] || summaries[1] != want[1] {
					t.Errorf("got %v, want %v", summaries, want)
				}
			})

			t.Run("custom mapping", func(t *testing.T) {
				if err := db.Apply(CustomerConfiguration{}); err != nil {
					t.Fatal(err)
				}
				prefix := "Bob"
				customers, err := db.Source[Customer]().
					Where(func(c Customer) bool { return strings.HasPrefix(c.FullName, prefix) }).
					ToList(ctx)
				if err != nil || len(customers) != 1 || customers[0].FullName != "Bob Builder" {
					t.Errorf("got %v, %v", customers, err)
				}
			})

			t.Run("a percent sign in the searched text is literal", func(t *testing.T) {
				if err := db.Apply(CustomerConfiguration{}); err != nil {
					t.Fatal(err)
				}
				term := "100%"
				customers, err := db.Source[Customer]().
					Where(func(c Customer) bool { return strings.Contains(c.FullName, term) }).
					ToList(ctx)
				if err != nil || len(customers) != 1 || customers[0].FullName != "Zed 100% sure" {
					t.Errorf("got %v, %v", customers, err)
				}
			})

			t.Run("correlated subqueries", func(t *testing.T) {
				minTotal := 60
				tests := map[string]struct {
					query linq.Query[User]
					want  string
				}{
					"has orders": {
						db.Source[User]().Where(func(u User) bool {
							return db.Source[Order]().Where(func(o Order) bool { return o.UserID == u.ID }).Any()
						}),
						"Ann,Cid",
					},
					"has no orders": {
						db.Source[User]().Where(func(u User) bool {
							return !db.Source[Order]().Where(func(o Order) bool { return o.UserID == u.ID }).Any()
						}),
						"Bob,Dee",
					},
					"has an order above a limit": {
						db.Source[User]().Where(func(u User) bool {
							return db.Source[Order]().
								Where(func(o Order) bool { return o.UserID == u.ID }).
								Where(func(o Order) bool { return o.Total > minTotal }).
								Any()
						}),
						"Ann",
					},
					"has two orders": {
						db.Source[User]().Where(func(u User) bool {
							return db.Source[Order]().Where(func(o Order) bool { return o.UserID == u.ID }).Count() == 2
						}),
						"Ann",
					},
					"orders add up to more than a limit": {
						db.Source[User]().Where(func(u User) bool {
							return db.Source[Order]().Where(func(o Order) bool { return o.UserID == u.ID }).Sum(func(o Order) int { return o.Total }) > minTotal
						}),
						"Ann",
					},
					"largest order is small": {
						db.Source[User]().Where(func(u User) bool {
							return db.Source[Order]().Where(func(o Order) bool { return o.UserID == u.ID }).Max(func(o Order) int { return o.Total }) < 20
						}),
						"Cid",
					},
					"id is among the order owners": {
						db.Source[User]().Where(func(u User) bool {
							return db.Source[Order]().Select(func(o Order) int { return o.UserID }).Contains(u.ID)
						}),
						"Ann,Cid",
					},
				}
				for name, test := range tests {
					t.Run(name, func(t *testing.T) {
						users, err := test.query.OrderBy(func(u User) any { return u.Name }).ToList(ctx)
						if err != nil {
							t.Fatal(err)
						}
						if got := names(users); got != test.want {
							t.Errorf("got %s, want %s", got, test.want)
						}
					})
				}
			})

			t.Run("slice contains", func(t *testing.T) {
				for want, ids := range map[string][]int{"Bob,Dee": {2, 4}, "": {}} {
					users, err := db.Source[User]().
						Where(func(u User) bool { return slices.Contains(ids, u.ID) }).
						OrderBy(func(u User) any { return u.Name }).
						ToList(ctx)
					if err != nil {
						t.Fatal(err)
					}
					if got := names(users); got != want {
						t.Errorf("ids %v: got %q, want %q", ids, got, want)
					}
				}
			})

			t.Run("subquery in a projection", func(t *testing.T) {
				summaries, err := db.Source[User]().
					OrderBy(func(u User) any { return u.Name }).
					Select(func(u User) UserSummary {
						return UserSummary{Label: u.Name, Years: db.Source[Order]().Where(func(o Order) bool { return o.UserID == u.ID }).Count()}
					}).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				want := []UserSummary{{"Ann", 2}, {"Bob", 0}, {"Cid", 1}, {"Dee", 0}}
				if !slices.Equal(summaries, want) {
					t.Errorf("got %v, want %v", summaries, want)
				}
			})

			t.Run("one filter in many queries", func(t *testing.T) {
				minAge := 18
				adult := linq.NewPredicate(func(u User) bool { return u.Age >= minAge })
				hasEmail := linq.NewPredicate(func(u User) bool { return u.Email != nil })

				everyAdult, err := db.Source[User]().Where(adult).OrderBy(func(u User) any { return u.Name }).ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				withEmail, err := db.Source[User]().Where(adult).Where(hasEmail).OrderBy(func(u User) any { return u.Name }).ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				minAge = 40
				seniors, err := db.Source[User]().Where(adult).ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				count, err := db.Source[User]().Where(olderThan(20)).CountRows(ctx)
				if err != nil {
					t.Fatal(err)
				}

				if got := names(everyAdult); got != "Ann,Cid,Dee" {
					t.Errorf("adults: got %s", got)
				}
				if got := names(withEmail); got != "Ann,Dee" {
					t.Errorf("adults with an email: got %s", got)
				}
				if got := names(seniors); got != "Cid" {
					t.Errorf("after changing minAge: got %s", got)
				}
				if count != 3 {
					t.Errorf("older than 20: got %d, want 3", count)
				}
			})

			t.Run("combined predicates", func(t *testing.T) {
				minAge := 18
				adult := linq.NewPredicate(func(u User) bool { return u.Age >= minAge })
				hasEmail := linq.NewPredicate(func(u User) bool { return u.Email != nil })
				namesOf := func(condition linq.Predicate[User]) string {
					users, err := db.Source[User]().Where(condition).OrderBy(func(u User) any { return u.Name }).ToList(ctx)
					if err != nil {
						t.Fatal(err)
					}
					return names(users)
				}

				got := map[string]string{
					"and":        namesOf(adult.And(hasEmail)),
					"or":         namesOf(adult.Or(hasEmail)),
					"not":        namesOf(adult.Not()),
					"not email":  namesOf(hasEmail.Not()),
					"nested not": namesOf(adult.And(hasEmail.Not())),
				}
				minAge = 40
				got["and after changing minAge"] = namesOf(adult.And(hasEmail))
				got["or after changing minAge"] = namesOf(adult.Or(hasEmail))

				want := map[string]string{
					"and": "Ann,Dee", "or": "Ann,Cid,Dee", "not": "Bob", "not email": "Bob,Cid", "nested not": "Cid",
					"and after changing minAge": "", "or after changing minAge": "Ann,Cid,Dee",
				}
				for name, expected := range want {
					if got[name] != expected {
						t.Errorf("%s: got %q, want %q", name, got[name], expected)
					}
				}
			})

			t.Run("a combined predicate in a subquery", func(t *testing.T) {
				bigOrder := linq.NewPredicate(func(o Order) bool { return o.Total > 60 })
				users, err := db.Source[User]().
					Where(func(u User) bool {
						return db.Source[Order]().Where(func(o Order) bool { return o.UserID == u.ID }).Where(bigOrder.Not()).Any()
					}).
					OrderBy(func(u User) any { return u.Name }).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if got := names(users); got != "Ann,Cid" {
					t.Errorf("users with an order that is not big: got %s, want Ann,Cid", got)
				}
			})

			t.Run("one predicate in a query and in a subquery", func(t *testing.T) {
				minTotal := 60
				bigOrder := linq.NewPredicate(func(o Order) bool { return o.Total > minTotal })
				usersWithBigOrder := db.Source[User]().
					Where(func(u User) bool {
						return db.Source[Order]().Where(func(o Order) bool { return o.UserID == u.ID }).Where(bigOrder).Any()
					}).
					OrderBy(func(u User) any { return u.Name })

				first, err := usersWithBigOrder.ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				minTotal = 5
				second, err := usersWithBigOrder.ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				bigOrders, err := db.Source[Order]().Where(bigOrder).CountRows(ctx)
				if err != nil {
					t.Fatal(err)
				}

				if got := names(first); got != "Ann" {
					t.Errorf("above 60: got %s", got)
				}
				if got := names(second); got != "Ann,Cid" {
					t.Errorf("above 5: got %s", got)
				}
				if bigOrders != 3 {
					t.Errorf("orders above 5: got %d, want 3", bigOrders)
				}
			})

			t.Run("any, sum, min and max of a query", func(t *testing.T) {
				hasBig, err := db.Source[Order]().Where(func(o Order) bool { return o.Total > 60 }).Exists(ctx)
				if err != nil || !hasBig {
					t.Errorf("any: got %v, %v", hasBig, err)
				}
				hasHuge, err := db.Source[Order]().Where(func(o Order) bool { return o.Total > 1000 }).Exists(ctx)
				if err != nil || hasHuge {
					t.Errorf("any of nothing: got %v, %v", hasHuge, err)
				}
				orders := db.Source[Order]().Where(func(o Order) bool { return o.UserID == 1 })
				total, err := orders.SumOf(ctx, func(o Order) int { return o.Total })
				if err != nil || total != 120 {
					t.Errorf("sum: got %d, %v", total, err)
				}
				smallest, err := orders.MinOf(ctx, func(o Order) int { return o.Total })
				if err != nil || smallest != 50 {
					t.Errorf("min: got %d, %v", smallest, err)
				}
				average, err := orders.AvgOf(ctx, func(o Order) int { return o.Total })
				if err != nil || average != 60 {
					t.Errorf("average: got %v, %v", average, err)
				}
				none := db.Source[Order]().Where(func(o Order) bool { return o.UserID == 99 })
				if _, err := none.AvgOf(ctx, func(o Order) int { return o.Total }); err != linq.ErrNotFound {
					t.Errorf("average of nothing: got %v, want ErrNotFound", err)
				}
				if total, err := none.SumOf(ctx, func(o Order) int { return o.Total }); err != nil || total != 0 {
					t.Errorf("sum of nothing: got %d, %v", total, err)
				}
				if _, err := none.MaxOf(ctx, func(o Order) int { return o.Total }); err != linq.ErrNotFound {
					t.Errorf("max of nothing: got %v, want ErrNotFound", err)
				}
			})
		})
	}
}
