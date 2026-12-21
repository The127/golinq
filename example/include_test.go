package example

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/The127/golinq/linq"
)

func describeOrders(users []User) string {
	described := make([]string, len(users))
	for index, user := range users {
		totals := make([]string, len(user.Orders.Rows))
		for orderIndex, order := range user.Orders.Rows {
			totals[orderIndex] = fmt.Sprint(order.Total)
		}
		loaded := "loaded"
		if user.Orders.Rows == nil {
			loaded = "not loaded"
		}
		described[index] = user.Name + "=" + loaded + "[" + strings.Join(totals, ",") + "]"
	}
	return strings.Join(described, " ")
}

func TestIncludeOnTheDatabase(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			db := fixture.withDatabase(t)
			ctx := context.Background()

			t.Run("a OneToMany field loads the rows of each owner", func(t *testing.T) {
				users, err := db.Source[User]().
					Include(func(u User) any { return u.Orders }).
					OrderBy(func(u User) any { return u.Name }).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				want := "Ann=loaded[50,70] Bob=loaded[] Cid=loaded[10] Dee=loaded[]"
				if got := describeOrders(users); got != want {
					t.Errorf("got  %s\nwant %s", got, want)
				}
			})

			t.Run("without Include nothing is loaded", func(t *testing.T) {
				users, err := db.Source[User]().OrderBy(func(u User) any { return u.Name }).ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if got := describeOrders(users); !strings.HasPrefix(got, "Ann=not loaded[]") {
					t.Errorf("got %s", got)
				}
			})

			t.Run("a ManyToOne field loads the row each one points to", func(t *testing.T) {
				orders, err := db.Source[Order]().
					Include(func(o Order) any { return o.User }).
					OrderBy(func(o Order) any { return o.Total }).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				got := make([]string, len(orders))
				for index, order := range orders {
					got[index] = fmt.Sprint(order.Total, ":", order.User.Row.Name)
				}
				if want := []string{"10:Cid", "50:Ann", "70:Ann"}; !slices.Equal(got, want) {
					t.Errorf("got %v, want %v", got, want)
				}
				if orders[1].User.Row != orders[2].User.Row {
					t.Errorf("the two orders of Ann should share one row")
				}
			})

			t.Run("with a condition and First", func(t *testing.T) {
				user, err := db.Source[User]().
					Where(func(u User) bool { return u.Name == "Ann" }).
					Include(func(u User) any { return u.Orders }).
					First(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if got := describeOrders([]User{user}); got != "Ann=loaded[50,70]" {
					t.Errorf("got %s", got)
				}
			})

			t.Run("a query with no rows loads nothing", func(t *testing.T) {
				users, err := db.Source[User]().
					Where(func(u User) bool { return u.Name == "nobody" }).
					Include(func(u User) any { return u.Orders }).
					ToList(ctx)
				if err != nil || len(users) != 0 {
					t.Errorf("got %v, %v", users, err)
				}
			})
		})
	}
}

func TestIncludeRefusesWhatItCannotLoad(t *testing.T) {
	db := fixtures[0].withoutConnection()
	ctx := context.Background()

	_, notNavigation := db.Source[User]().Include(func(u User) any { return u.Name }).ToList(ctx)
	_, afterSelect := db.Source[User]().Include(func(u User) any { return u.Orders }).Select(func(u User) string { return u.Name }).ToList(ctx)
	_, afterJoin := linq.Join(db.Source[User](), db.Source[Order](), func(u User) int { return u.ID }, func(o Order) int { return o.UserID }).
		Include(func(p linq.Pair[User, Order]) any { return p.Left.Orders }).
		ToList(ctx)

	for name, test := range map[string]struct {
		err  error
		want string
	}{
		"a field that is not a navigation": {notNavigation, "not a OneToMany or ManyToOne field"},
		"after Select":                     {afterSelect, "Include loads the rows of a query"},
		"after a join":                     {afterJoin, "can't be read as it is"},
	} {
		if test.err == nil || !strings.Contains(test.err.Error(), test.want) {
			t.Errorf("%s: got %v, want an error with %q", name, test.err, test.want)
		}
	}
}

// describeTree writes each user with the orders and the products that were loaded.
func describeTree(users []User) string {
	described := make([]string, len(users))
	for index, user := range users {
		orders := make([]string, len(user.Orders.Rows))
		for orderIndex, order := range user.Orders.Rows {
			products := make([]string, len(order.Lines.Rows))
			for lineIndex, line := range order.Lines.Rows {
				products[lineIndex] = line.Product
			}
			orders[orderIndex] = fmt.Sprintf("%d{%s}", order.Total, strings.Join(products, ","))
		}
		described[index] = user.Name + "[" + strings.Join(orders, " ") + "]"
	}
	return strings.Join(described, " ")
}

func TestThenIncludeOnTheDatabase(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			db := fixture.withDatabase(t)
			ctx := context.Background()

			t.Run("the rows of the rows", func(t *testing.T) {
				users, err := db.Source[User]().
					Include(func(u User) any { return u.Orders }).
					ThenInclude(func(o Order) any { return o.Lines }).
					OrderBy(func(u User) any { return u.Name }).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				want := "Ann[50{pen,ink} 70{pad}] Bob[] Cid[10{cap}] Dee[]"
				if got := describeTree(users); got != want {
					t.Errorf("got  %s\nwant %s", got, want)
				}
			})

			t.Run("through ManyToOne fields", func(t *testing.T) {
				lines, err := db.Source[OrderLine]().
					Include(func(l OrderLine) any { return l.Order }).
					ThenInclude(func(o Order) any { return o.User }).
					OrderBy(func(l OrderLine) any { return l.ID }).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				got := make([]string, len(lines))
				for index, line := range lines {
					got[index] = line.Product + ":" + line.Order.Row.User.Row.Name
				}
				if want := []string{"pen:Ann", "ink:Ann", "pad:Ann", "cap:Cid"}; !slices.Equal(got, want) {
					t.Errorf("got %v, want %v", got, want)
				}
			})

			t.Run("two fields of the same level, and three levels", func(t *testing.T) {
				users, err := db.Source[User]().
					Include(func(u User) any { return u.Orders }).
					ThenInclude(func(o Order) any { return o.Lines }).
					ThenInclude(func(l OrderLine) any { return l.Order }).
					Include(func(u User) any { return u.Orders }).
					ThenInclude(func(o Order) any { return o.User }).
					Where(func(u User) bool { return u.Name == "Ann" }).
					ToList(ctx)
				if err != nil {
					t.Fatal(err)
				}
				order := users[0].Orders.Rows[0]
				if order.User.Row == nil || order.User.Row.Name != "Ann" ||
					len(order.Lines.Rows) != 2 || order.Lines.Rows[0].Order.Row == nil || order.Lines.Rows[0].Order.Row.Total != 50 {
					t.Errorf("the first order of Ann was not loaded as asked: %+v", order)
				}
			})
		})
	}
}

func TestThenIncludeRefusesWhatItCannotLoad(t *testing.T) {
	db := fixtures[0].withoutConnection()
	ctx := context.Background()

	_, withoutInclude := db.Source[User]().ThenInclude(func(o Order) any { return o.Lines }).ToList(ctx)
	_, wrongType := db.Source[User]().
		Include(func(u User) any { return u.Orders }).
		ThenInclude(func(l OrderLine) any { return l.Order }).
		ToList(ctx)

	for name, test := range map[string]struct {
		err  error
		want string
	}{
		"nothing before it":                {withoutInclude, "has to follow an Include"},
		"another type than the one before": {wrongType, "ThenInclude reads OrderLine, but the Include before it loads Order"},
	} {
		if test.err == nil || !strings.Contains(test.err.Error(), test.want) {
			t.Errorf("%s: got %v, want an error with %q", name, test.err, test.want)
		}
	}
}
