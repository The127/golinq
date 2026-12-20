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

These methods only exist for the compiler's type check. Calling them outside a precompiled lambda panics.
At the top level the same names would have to run the query, so the methods that do have other names:
`Exists(ctx)`, `CountRows(ctx)`, `SumOf(ctx, selector)`, `MinOf` and `MaxOf`.
Every table in the SQL gets an alias like `t0`, and every column is qualified with it.
