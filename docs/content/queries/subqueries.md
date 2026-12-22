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

## A condition in Any and Count

`Any` and `Count` take a condition, which is one more `Where`:

```go
Where(func(u User) bool { return u.Orders.Any(func(o Order) bool { return o.Total > 60 }) })
```

After `Skip` or `Take`, put the condition in a `Where` before them. A condition in `Any` or `Count` there would change which rows they count, so golinq refuses it.

## A page of rows

Before any of these, a subquery can sort and cut the rows with `OrderBy`, `ThenBy`, `Skip` and `Take`. The condition then reads only the rows that are left. For example, "the file is one of the two newest of its folder":

```go
Where(func(f File) bool {
	return db.Source[File]().
		Where(func(x File) bool { return x.FolderID == f.FolderID }).
		OrderByDescending(func(x File) any { return x.CreatedAt }).
		Take(2).
		Select(func(x File) int { return x.ID }).
		Contains(f.ID)
})
```

`Count`, `Sum`, `Min`, `Max` and `Any` work on the page too, so `OrderBy(...).Take(3).Sum(...)` adds up the first three rows. The order is `Where`, then `OrderBy`, then `Skip`, then `Take`, then `Select`, and golinq refuses another order of them. `Skip` and `Take` take a constant number, because their SQL is written when the program is built.

Note that `Take` without an `OrderBy` keeps rows that the database picks, which can change between runs. golinq writes the page of an `IN` subquery in a derived table, because MySQL doesn't accept `LIMIT` directly inside `IN (...)`.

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

Note that `FirstValue` needs an order and a `Select`, because without them the first row is not defined. If there is no such row, the value is NULL, so a comparison with it is false. `FirstValue` is one row, so it takes no `Take`.

These methods only exist for the compiler's type check. Calling them outside a precompiled lambda panics.
At the top level the same names would have to run the query, so the methods that do have other names:
`Exists(ctx)`, `CountRows(ctx)`, `SumOf(ctx, selector)`, `MinOf` and `MaxOf`.
Every table in the SQL gets an alias like `t0`, and every column is qualified with it.
