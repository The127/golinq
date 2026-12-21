# Databases

golinq supports PostgreSQL and MySQL. You pick one when you open the database:

```go
import (
	"golinq/dialect/postgres"
	"golinq/linq"
)

db := linq.Open(conn, postgres.Dialect{})
```

`conn` is a `*sql.DB`. Use the driver you like. The tests of golinq use `pgx` for PostgreSQL and `go-sql-driver/mysql` for MySQL. For PostgreSQL, `lib/pq` works too, and [database errors](errors.md) are translated for both.

## What differs

The dialect writes the SQL that differs between databases. The rest of a query is the same.

| | PostgreSQL | MySQL |
|---|---|---|
| Quoting a name | `"name"` | `` `name` `` |
| Argument | `$1`, `$2` | `?` |
| Joining text | `a \|\| b` | `CONCAT(a, b)` |
| Integer division | `a / b` | `a DIV b` |
| JSON column | `jsonb` | `json` |
| Reading inside JSON | `jsonb_extract_path_text` | `JSON_UNQUOTE(JSON_EXTRACT(...))` |
| Contains in JSON | `@>` | `JSON_CONTAINS` |
| Paging | `LIMIT n OFFSET m` | `LIMIT n OFFSET m`, with a huge limit if there is only a skip, because MySQL has no `OFFSET` without `LIMIT` |

A query that works on one database works on the other, unless it uses a function that only one has. Package `linqpq` has the functions of PostgreSQL, like `ILike`. With MySQL, a query that uses one returns an error that names it. See [functions of one database](queries/functions.md). Dividing integers drops the fraction on both, like Go does.

## Migrations

[Migrations](migrations.md) use column types that work on both databases. A dialect also writes the statements for them, and it says whether the database can undo schema changes. PostgreSQL runs each migration in a transaction. MySQL commits every statement of a schema change on its own, so a migration that fails halfway leaves its first statements in place.

## Another database

A dialect is a type that implements `linq.Dialect`:

```go
type Dialect interface {
	QuoteIdentifier(name string) string
	Placeholder(position int) string
	Concat(left, right string) string
	IntegerDivide(left, right string) string
	Paging(take, skip *int) string
}
```

`Placeholder` counts from 1. golinq writes the arguments in the order they appear in the SQL text, so a positional marker like `?` works. To support [migrations](migrations.md), the dialect also implements `migrate.Dialect`. The two dialects in `dialect/postgres` and `dialect/mysql` are short and show how.
