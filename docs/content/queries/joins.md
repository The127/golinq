# Joins

`linq.Join` combines the rows of two queries that have the same key, like an `INNER JOIN`.
The result is a query of `linq.Pair` rows. `Left` is the row of the first query and `Right` is the row of
the second, so every later function takes one parameter:

```go
type userOrder = linq.Pair[User, Order]

rows, err := linq.Join(db.Source[User](), db.Source[Order](),
	func(u User) int { return u.ID },
	func(o Order) int { return o.UserID },
).
	Where(func(p userOrder) bool { return p.Right.Total > 60 && p.Left.Age >= 18 }).
	OrderBy(func(p userOrder) any { return p.Right.Total }).
	Select(func(p userOrder) UserOrder { return UserOrder{Name: p.Left.Name, Total: p.Right.Total} }).
	ToList(ctx)
```

Join is a function and not a method, because Go can't give `Query[T]` a method that returns `Query[Pair[T, U]]`.
A type alias like `userOrder` keeps the lambdas short.
You can't list the rows of a join as they are. Pick the columns with `Select`.

To join a third query, pass the joined query to `linq.Join` again. The pairs nest, so the third table is `p.Right`
and the first two are `p.Left.Left` and `p.Left.Right`. The key of the third table can read the earlier tables:

```go
linq.Join(joinedUsersAndOrders, db.Source[OrderLine](),
	func(p userOrder) int { return p.Right.ID },
	func(l OrderLine) int { return l.OrderID },
)
```

`linq.LeftJoin` keeps the rows that have no match. `Right` is then a pointer, and it is nil where nothing matched.
Test that with `p.Right == nil`. Read a column that may be NULL with `&p.Right.Total`, which is a `*int`:

```go
rows, err := linq.LeftJoin(db.Source[User](), db.Source[Order](),
	func(u User) int { return u.ID },
	func(o Order) int { return o.UserID },
).
	Select(func(p linq.Pair[User, *Order]) UserMaybeOrder {
		return UserMaybeOrder{Name: p.Left.Name, Total: &p.Right.Total}
	}).
	ToList(ctx)
```

A key can have more than one part. Return a struct literal with keyed fields from both key functions.
The fields are matched by name, so their order doesn't matter:

```go
func(s Stock) stockKey { return stockKey{Warehouse: s.Warehouse, Sku: s.Sku} },
func(p Price) stockKey { return stockKey{Sku: p.Sku, Warehouse: p.Warehouse} },
```

You can filter each query before the join, like `db.Source[Order]().Where(...)`.
For a left join, the conditions go into the `ON` clause, so they decide what matches and don't remove users.

Each query can also have `OrderBy`, `Skip` and `Take` before the join. They belong to that query alone:
`db.Source[Order]().OrderByDescending(...).Take(5)` joins the five biggest orders, and a user without one of them has no match.
golinq writes such a query as a subquery in the join. To order or page the joined rows, call `OrderBy`, `Skip` and `Take` after the `Join`.
A query that has a join already can't have `Skip` or `Take` before the next `Join`, because it isn't clear which rows they count. Put them after the last one.

## Joining a query after Select

Either side can be a query that went on after a `Select`, like a total for each user. golinq writes it as a subquery in the join:

```go
type Spent struct{ UserID, Total int }

totals := db.Source[Order]().
	GroupBy(func(o Order) int { return o.UserID }).
	Select(func(g linq.Group[int, Order]) Spent {
		return Spent{UserID: g.Key, Total: g.Sum(func(o Order) int { return o.Total })}
	}).
	Where(func(s Spent) bool { return s.Total > 100 })

rows, err := linq.Join(db.Source[User](), totals,
	func(u User) int { return u.ID },
	func(s Spent) int { return s.UserID },
).
	Select(func(p linq.Pair[User, Spent]) UserSpent { return UserSpent{Name: p.Left.Name, Total: p.Right.Total} }).
	ToList(ctx)
```

The `Select` returns a struct with keyed fields or a single value, like in [going on after Select](index.md#going-on-after-select). A single value is `p.Right` in the lambdas of the join, and the parameter itself in its key. The same holds for `OrderBy`, `Skip` and `Take` after the `Select`.
