# Subqueries

Inside a lambda, `db.Source[T]()` starts a subquery over the table of `T`. It is the same
method that starts a top-level query. The subquery can read the row of the query around it:

```go
usersWithBigOrders := db.Source[User]().
	Where(func(u User) bool {
		return db.Source[Order]().
			Where(func(o Order) bool { return o.UserID == u.ID }).
			Where(func(o Order) bool { return o.Total > 60 }).
			Any()
	})
```

These work in a `Where`, an `OrderBy` and a `Select`:

- `rows.Any()` becomes `EXISTS (SELECT 1 ...)`
- `rows.Count()`, `rows.Sum(selector)`, `rows.Min(selector)` and `rows.Max(selector)` become scalar subselects
- `rows.Select(selector).Contains(value)` becomes `value IN (SELECT ...)`
- `rows.OrderBy(key).Select(selector).FirstValue()` becomes a scalar subselect with `ORDER BY` and `LIMIT 1`

## The first row of an order

To compare with the value of one row, like the total of the latest order of each user, order the rows and end with `FirstValue`:

```go
latestIsBig := db.Source[User]().
	Where(func(u User) bool {
		return db.Source[Order]().
			Where(func(o Order) bool { return o.UserID == u.ID }).
			OrderByDescending(func(o Order) any { return o.CreatedAt }).
			Select(func(o Order) int { return o.Total }).
			FirstValue() > 60
	})
```

`OrderBy`, `OrderByDescending`, `ThenBy` and `ThenByDescending` go before `Select`. `Skip(n)` leaves out the first rows, so `Skip(1)` reads the second one. Its number has to be a constant, and a `Where` has to come before it.

Note that `FirstValue` needs an order and a `Select`, because without them the first row is not defined. If there is no such row, the value is NULL, so a comparison with it is false. `OrderBy` and `Skip` only work before `FirstValue`, and `Take` isn't needed, because `FirstValue` is one row.

These methods only exist for the compiler's type check. Calling them outside a precompiled lambda panics.
At the top level the same names would have to run the query, so the methods that do have other names:
`Exists(ctx)`, `CountRows(ctx)`, `SumOf(ctx, selector)`, `MinOf` and `MaxOf`.
Every table in the SQL gets an alias like `t0`, and every column is qualified with it.
