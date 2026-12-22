# Queries

A query starts with `db.Source[T]()`, which reads the table of `T`. Each method adds to the query. A method that ends it, like `ToList`, runs it.

```go
adults, err := db.Source[User]().
	Where(func(u User) bool { return u.Age >= 18 }).
	OrderBy(func(u User) any { return u.Name }).
	ThenBy(func(u User) any { return u.ID }).
	Skip(20).
	Take(10).
	ToList(ctx)
```

Several `Where` calls mean AND. The `OrderBy` and `ThenBy` functions have a `Descending` version.

## Running a query

| Method | Result |
|---|---|
| `ToList(ctx)` | The rows, as a slice |
| `First(ctx)` | The first row, or `ErrNotFound` |
| `Single(ctx)` | The only row. `ErrNotFound` if there is none, and `ErrMoreThanOne` if there are several |
| `Last(ctx)` | The last row of the `OrderBy`, or `ErrNotFound`. It needs an `OrderBy`, because without one the last row is not defined |
| `CountRows(ctx)` | The number of rows |
| `Exists(ctx)` | Whether there is a row |
| `All(ctx, condition)` | Whether every row meets the condition, also if there are no rows |
| `SumOf(ctx, selector)` | The sum of the selected values |
| `AvgOf(ctx, selector)` | The average of the selected values, as a `float64` |
| `MinOf(ctx, selector)` and `MaxOf(ctx, selector)` | The smallest and the largest selected value |
| `ToSQL()` | The SQL and its arguments, without running the query |

Inside a [subquery](subqueries.md), the same ideas have shorter names that don't take a context, like `Count()` and `Sum(selector)`.

## Combining queries

`Union`, `Concat`, `Intersect` and `Except` combine two queries that read the same type:

```go
staff := db.Source[User]().Where(func(u User) bool { return u.Role == "staff" })
admins := db.Source[User]().Where(func(u User) bool { return u.Role == "admin" })

people, err := staff.Union(admins).OrderBy(func(u User) any { return u.Name }).ToList(ctx)
```

| Method | SQL | Rows |
|---|---|---|
| `Union` | `UNION` | The rows of both, each one once |
| `Concat` | `UNION ALL` | The rows of both, also the ones that appear twice |
| `Intersect` | `INTERSECT` | The rows that both have |
| `Except` | `EXCEPT` | The rows of the first that the second doesn't have |

The query goes on after the combination, with `Where`, `OrderBy`, `Skip`, `Take`, `CountRows` and the rest. Each side can have its own `Where`, `OrderBy` and `Take`. If one side uses `Select`, the other one does too, and both pick the same number of values.

Note that `Include` goes after the combination, not before it. A query from a [session](../sessions.md) has no set operations, so use `AsNoTracking()` first. MySQL has `INTERSECT` and `EXCEPT` from version 8.0.31.

## Choosing columns

`Select` reads a struct literal with keyed fields, or a single value:

```go
type UserName struct{ Name string }

names, err := db.Source[User]().
	Select(func(u User) UserName { return UserName{Name: u.Name} }).
	ToList(ctx)

ages, err := db.Source[User]().
	Select(func(u User) int { return u.Age }).
	ToList(ctx)
```

`Select(...).Distinct()` drops the rows that repeat and becomes `SELECT DISTINCT`. Note that PostgreSQL only accepts a sort by something that is selected.

### Going on after Select

`Select` returns a `Query` of the struct that you selected, so it goes on like any other query. `Where`, `OrderBy`, `ThenBy`, `Skip`, `Take`, `First`, `Single`, `Last`, `CountRows`, `Exists`, `All`, the aggregates, `GroupBy` and another `Select` read the fields of that struct:

```go
type Spent struct{ UserID, Total int }

big, err := db.Source[Order]().
	GroupBy(func(o Order) int { return o.UserID }).
	Select(func(g linq.Group[int, Order]) Spent {
		return Spent{UserID: g.Key, Total: g.Sum(func(o Order) int { return o.Total })}
	}).
	Where(func(s Spent) bool { return s.Total > 100 }).
	OrderByDescending(func(s Spent) any { return s.Total }).
	ToList(ctx)
```

golinq writes the `Select` as a subquery in `FROM` and puts the rest around it, so a condition on a computed column or an aggregate works:

```sql
SELECT t0."UserID", t0."Total" FROM (SELECT t0."user_id" AS "UserID", SUM(t0."total") AS "Total" FROM "orders" AS t0 GROUP BY t0."user_id") AS t0 WHERE (t0."Total" > $1) ORDER BY t0."Total" DESC
```

After a `Select` of a single value, the parameter is the value itself, so a lambda names it and uses it as it is:

```go
ids, err := db.Source[Order]().
	Select(func(o Order) int { return o.UserID }).
	Where(func(id int) bool { return id > 1 }).
	Distinct().
	OrderBy(func(id int) any { return id }).
	ToList(ctx)
```

In the subquery, the column of a single value is called `Value`. A sort that you wrote before the `Select` isn't promised to last, so sort after it. A query after `Select` can also be one side of a [join](joins.md).

## What you can use in a lambda

- Comparisons, `&&`, `||`, `!`, arithmetic and string `+`. Dividing integers drops the fraction on both databases, like Go does
- `*u.Email` reads the value of a pointer field. A NULL is never equal to anything, so write `u.Email != nil && *u.Email == "a"`, as you would to avoid a panic in Go
- `strings.Contains`, `HasPrefix`, `HasSuffix`, `ToLower`, `ToUpper`. The first three match `%` and `_` in captured text literally
- `strings.ReplaceAll(u.Name, "a", "b")`, and `strings.Replace` with the count -1, because a database replaces every match. `math.Abs` of a number
- `u.CreatedAt.Year()`, `Month()`, `Day()`, `Hour()`, `Minute()` and `Second()`. The part is read in the time zone of the stored value. On PostgreSQL that is the time zone of the database session, and on SQLite it is the zone the value was written with
- `len(u.Name)` counts the bytes of a text, like in Go, and `utf8.RuneCountInString(u.Name)` counts its characters. For `é`, the first is 2 and the second is 1
- `After`, `Before` and `Equal` of a `time.Time` field, like `u.CreatedAt.After(cutoff)`. `time.Now()` is evaluated by Go when the query is built
- `slices.Contains(ids, u.ID)` becomes `IN (...)` with one argument per element. An empty slice matches nothing
- `x == nil` becomes `IS NULL`, also when a captured pointer is nil at run time
- A conversion of a number, like `float64(u.Age) / 2`, `int(price * 0.9)` or `int64(u.ID)`. Without `float64`, dividing two integers drops the fraction. A conversion to an integer drops the fraction too, like in Go
- A minus sign in front of a value, like `-u.Age`
- Anything that doesn't use the parameter is evaluated by Go and sent as a query argument

## Locking rows

`ForUpdate()` locks the rows that the query reads until the transaction ends, so no one else can change them. `ForShare()` lets others read them and stops them from changing them. Use them inside a [transaction](../transactions.md), because outside one the database releases the lock when the query ends:

```go
err := db.Transaction(ctx, func(ctx context.Context, tx *linq.DB) error {
	job, err := tx.Source[Job]().
		Where(func(j Job) bool { return j.Status == "new" }).
		OrderBy(func(j Job) any { return j.ID }).
		ForUpdate().SkipLocked().
		First(ctx)
	// ... work on the job, and save it
})
```

After the lock, `NoWait()` fails right away with `ErrLockTimeout` if another transaction holds a row, and `SkipLocked()` leaves such rows out. A job queue uses `SkipLocked`, so that several workers each take other jobs. Without either, the query waits.

Note that SQLite has no row locks, and a query with a lock returns an error there. `CountRows`, `Exists` and the aggregates leave the lock out. PostgreSQL and MySQL refuse a lock together with `Distinct`, `GroupBy` and aggregates. MySQL also locks the other rows that it scans if the condition has no index, so filter by an indexed column.

## More

- [LIKE, functions of one database, and your own functions](functions.md)
- [Window functions](windows.md), like row numbers, ranks and running totals
- [JSON in queries](json.md), to read a field inside a JSON column
- [Bulk operations and your own SQL](bulk.md), with `ExecuteUpdate`, `ExecuteDelete`, `Upsert`, `InsertIgnore` and `FromSQL`
- [Reusing a condition, a sort key or a Select](predicates.md), with a function of your package or a `linq.Predicate`
- [Joins](joins.md) of two or more queries
- [Grouping](grouping.md) with `GroupBy`
- [Subqueries](subqueries.md) inside a lambda
- [Navigation properties](../navigation.md) and [loading related rows](../include.md)
- [Change tracking](../sessions.md), to update and delete rows
