# Limits

These things don't work yet.

- Migrations for views and seed data. Write those with `m.Sql`
- Reusing sort keys or `Select` functions works with a function of the same package, not with a variable that holds a function, a function of another package or inside a subquery
- Lambdas with more than one statement
- Window functions only work in `Select` and `OrderBy`. A window can't be a variable that a lambda uses
- `linq.Like` is case sensitive on PostgreSQL and case insensitive on MySQL, because it follows the collation. Use `linq.ILike` to ignore the case on every database
- `IgnoreQueryFilters` on the outer query doesn't reach a subquery in a lambda. Call it in the subquery
- A JSON field can't be compared as a whole to a captured value, `ExecuteUpdate` can't change one key inside it, and an index can't be on one key inside it
- `golinq` analyses `./...` of the current directory, whatever package you pass to `go`
