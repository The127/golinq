# Limits

These things don't work yet.

- Migrations for views and seed data. Write those with `m.Sql`
- Reusing sort keys or `Select` functions works with a function of the same package, not with a variable that holds a function, a function of another package or inside a subquery
- A lambda can use `if` and `switch` that end in a return, but no other statements, like local variables or loops. A branch returns a value, not a struct literal
- Window functions only work in `Select` and `OrderBy`. A window can't be a variable that a lambda uses
- `linq.Like` is case sensitive on PostgreSQL and case insensitive on MySQL, because it follows the collation. Use `linq.ILike` to ignore the case on every database
- `IgnoreQueryFilters` on the outer query doesn't reach a subquery in a lambda. Call it in the subquery
- A JSON field can't be compared as a whole to a captured value, `ExecuteUpdate` can't change one key inside it, and an index can't be on one key inside it
- `golinq` analyses `./...` of the current directory, whatever package you pass to `go`
- Comparing text follows the collation of the column, not only in `linq.Like`. On PostgreSQL and SQLite `u.Name == "ann"` doesn't match `Ann`, and on MySQL with its default collation it does. This goes for `==`, `<` and `OrderBy` too. Use `linq.ILike` to ignore the case on every database, and a binary collation (`HasColumnType("varchar(255) COLLATE utf8mb4_bin")`) to make MySQL case sensitive
