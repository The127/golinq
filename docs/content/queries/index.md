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
| `First(ctx)` | The first row |
| `CountRows(ctx)` | The number of rows |
| `Exists(ctx)` | Whether there is a row |
| `SumOf(ctx, selector)` | The sum of the selected values |
| `AvgOf(ctx, selector)` | The average of the selected values, as a `float64` |
| `MinOf(ctx, selector)` and `MaxOf(ctx, selector)` | The smallest and the largest selected value |
| `ToSQL()` | The SQL and its arguments, without running the query |

Inside a [subquery](subqueries.md), the same ideas have shorter names that don't take a context, like `Count()` and `Sum(selector)`.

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

## What you can use in a lambda

- Comparisons, `&&`, `||`, `!`, arithmetic and string `+`. Dividing integers drops the fraction on both databases, like Go does
- `strings.Contains`, `HasPrefix`, `HasSuffix`, `ToLower`, `ToUpper`. The first three match `%` and `_` in captured text literally
- `slices.Contains(ids, u.ID)` becomes `IN (...)` with one argument per element. An empty slice matches nothing
- `x == nil` becomes `IS NULL`, also when a captured pointer is nil at run time
- Anything that doesn't use the parameter is evaluated by Go and sent as a query argument

## More

- [Reusing a condition](predicates.md) with `linq.Predicate`
- [Joins](joins.md) of two or more queries
- [Grouping](grouping.md) with `GroupBy`
- [Subqueries](subqueries.md) inside a lambda
- [Navigation properties](../navigation.md) and [loading related rows](../include.md)
- [Change tracking](../sessions.md), to update and delete rows
