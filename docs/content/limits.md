# Limits

These things don't work yet.

- Migrations for views and seed data. Write those with `m.Sql`
- Reusing sort keys or `Select` functions
- A `Join` after a `Select`
- `OrderBy`, `Skip` and `Take` inside a subquery. A subquery supports `Where` and `Select`
- Lambdas with more than one statement
- `Contains`, `HasPrefix` and `HasSuffix` can't escape wildcards when the searched text is a column
- Window functions only work in `Select` and `OrderBy`, with a frame of `ROWS`. A window can't be a variable that a lambda uses
- `linq.Like` is case sensitive on PostgreSQL and case insensitive on MySQL, because it follows the collation. `linqpq.ILike` only exists for PostgreSQL
- Query filters don't apply to a `ManyToOne` field that a lambda follows, and `IgnoreQueryFilters` doesn't reach a subquery in a lambda
- A JSON field can't be set by `ExecuteUpdate` or compared as a whole to a captured value, and an index can't be on one key inside it
- A session saves with one transaction for each `SaveChanges`. It can't keep one open across several calls
- `golinq` analyses `./...` of the current directory, whatever package you pass to `go`
