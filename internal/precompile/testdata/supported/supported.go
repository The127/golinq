package supported

import (
	"slices"
	"strings"

	"github.com/The127/golinq/linq"
)

type User struct {
	Name  string
	Age   int
	Email *string
}

type Order struct {
	UserID    int
	AccountID int
	Account   linq.ManyToOne[Account]
	Total     int
	Rate      float64
}

type Account struct {
	ID     int
	Name   string
	Orders linq.OneToMany[Order]
}

// Everyone is for the samples that don't import linq themselves.
func Everyone() linq.Query[User] {
	var db *linq.DB
	return db.Source[User]()
}

func Predicate(q linq.Query[User], minAge int) linq.Query[User] {
	return q.Where(func(u User) bool { return u.Age >= minAge+1 && u.Email != nil })
}

func Concatenation(q linq.Query[User]) linq.Query[string] {
	return q.Select(func(u User) string { return u.Name + "!" })
}

func Function(q linq.Query[User]) linq.Query[User] {
	return q.Where(func(u User) bool { return !strings.HasPrefix(u.Name, "A") })
}

func Chained(q linq.Query[User]) linq.Query[User] {
	return q.
		Where(func(u User) bool { return u.Age > 1 }).
		OrderByDescending(func(u User) any { return u.Name })
}

func Correlated(db *linq.DB, q linq.Query[Account], minTotal int) linq.Query[Account] {
	return q.Where(func(a Account) bool {
		return db.Source[Order]().
			Where(func(o Order) bool { return o.UserID == a.ID }).
			Where(func(o Order) bool { return o.Total > minTotal }).
			Any()
	})
}

func Membership(db *linq.DB, q linq.Query[Account]) linq.Query[Account] {
	return q.Where(func(a Account) bool {
		return db.Source[Order]().Select(func(o Order) int { return o.UserID }).Contains(a.ID)
	})
}

func InList(q linq.Query[Account], ids []int) linq.Query[Account] {
	return q.Where(func(a Account) bool { return slices.Contains(ids, a.ID) })
}

func Adults(minAge int) linq.Predicate[User] {
	return linq.NewPredicate(func(u User) bool { return u.Age >= minAge })
}

func UsingPredicate(q linq.Query[User], adults linq.Predicate[User]) linq.Query[User] {
	return q.Where(adults)
}

func Joining(db *linq.DB, q linq.Query[Account]) linq.Query[int] {
	return linq.Join(q, db.Source[Order](), func(a Account) int { return a.ID }, func(o Order) int { return o.UserID }).
		Where(func(p linq.Pair[Account, Order]) bool { return p.Right.Total > p.Left.ID }).
		Select(func(p linq.Pair[Account, Order]) int { return p.Right.Total })
}

func LeftJoining(db *linq.DB, q linq.Query[Account]) linq.Query[*int] {
	return linq.LeftJoin(q, db.Source[Order](), func(a Account) int { return a.ID }, func(o Order) int { return o.UserID }).
		Where(func(p linq.Pair[Account, *Order]) bool { return p.Right != nil }).
		Select(func(p linq.Pair[Account, *Order]) *int { return &p.Right.Total })
}

func Navigating(q linq.Query[Account], minTotal int) linq.Query[Account] {
	return q.Where(func(a Account) bool {
		return a.Orders.Where(func(o Order) bool { return o.Total > minTotal }).Count() > 1
	})
}

func Referencing(q linq.Query[Order]) linq.Query[Order] {
	return q.Where(func(o Order) bool { return o.Account.Row.Name == "x" && o.Account.Row.Orders.Any() })
}

func ThenIncluding(q linq.Query[Account]) linq.Query[Account] {
	return q.Include(func(a Account) any { return a.Orders }).ThenInclude(func(o Order) any { return o.Account })
}

func Configuring(builder *linq.EntityBuilder[Account]) {
	builder.Property(func(a Account) any { return a.Name }).HasMaxLength(10)
	builder.HasIndex(func(a Account) any { return a.Name })
	builder.HasForeignKey[User](func(a Account) any { return a.ID }).HasPrincipalKey(func(u User) any { return u.Age })
}

func Grouping(q linq.Query[Order]) {
	q.GroupBy(func(o Order) int { return o.AccountID }).
		Where(func(g linq.Group[int, Order]) bool { return g.Count() > 1 }).
		Select(func(g linq.Group[int, Order]) int { return g.Key + g.Sum(func(o Order) int { return o.Total }) })
}

func GroupingByTwoColumns(q linq.Query[Order]) {
	q.GroupBy(func(o Order) Order { return Order{UserID: o.UserID, AccountID: o.AccountID} }).
		Select(func(g linq.Group[Order, Order]) int { return g.Key.UserID })
}

func Dividing(q linq.Query[Order]) {
	q.Where(func(o Order) bool { return o.Total/2 > 1 })
	q.Where(func(o Order) bool { return o.Rate/2 > 1 })
}
