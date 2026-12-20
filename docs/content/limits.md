# Limits

These things don't work yet.

- Migrations for views, check constraints and seed data. Write those with `m.Sql`
- Reusing sort keys or `Select` functions
- Nested fields outside of joins, `Where` after `Select`
- `OrderBy`, `Skip` and `Take` inside a subquery. A subquery supports `Where` and `Select`
- Lambdas with more than one statement
- `Contains`, `HasPrefix` and `HasSuffix` can't escape wildcards when the searched text is a column
- `golinq` analyses `./...` of the current directory, whatever package you pass to `go`
