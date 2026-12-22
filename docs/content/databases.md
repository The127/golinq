# Databases

golinq supports PostgreSQL, MySQL, SQLite and rqlite. You pick one when you open the database:

```go
import (
	"github.com/The127/golinq/dialect/postgres"
	"github.com/The127/golinq/linq"
)

db := linq.Open(conn, postgres.Dialect{})
```

`conn` is a `*sql.DB`. Use the driver you like. The tests of golinq use `pgx` for PostgreSQL and `go-sql-driver/mysql` for MySQL. For PostgreSQL, `lib/pq` works too, and [database errors](errors.md) are translated for both.

## Drivers and connection pools

`linq.Open` takes a `*sql.DB`, so the pool is the one of `database/sql`. Set its size on the `*sql.DB`, with `SetMaxOpenConns` and the like. A [transaction](transactions.md) takes one connection from the pool until it ends.

| Database | Drivers that golinq knows the errors of | How to get a `*sql.DB` |
|---|---|---|
| PostgreSQL | `pgx`, `lib/pq` | `sql.Open("pgx", url)` after importing `github.com/jackc/pgx/v5/stdlib`, or `sql.Open("postgres", url)` for `lib/pq` |
| MySQL | `go-sql-driver/mysql` | `sql.Open("mysql", dsn)` |
| SQLite | any, the errors are read from the message | `sql.Open("sqlite", path)` after importing `modernc.org/sqlite` |

If you use the native pool of `pgx`, `pgxpool`, keep it. Wrap it in a `*sql.DB` with `stdlib.OpenDBFromPool`. Both then share the connections:

```go
pool, err := pgxpool.New(ctx, url)
if err != nil {
	return err
}

db := linq.Open(stdlib.OpenDBFromPool(pool), postgres.Dialect{})
```

Your own queries can go on using `pool` directly. Note that a query through `pool` is not part of a golinq transaction. To run your own SQL in one, use [`tx.ExecuteSQL`](queries/bulk.md).

## SQLite

SQLite needs no server, so it suits tests that run fast and without Docker. Open an in-memory or a file database with any driver. This one needs no cgo:

```go
import (
	"database/sql"

	_ "modernc.org/sqlite"

	"github.com/The127/golinq/dialect/sqlite"
	"github.com/The127/golinq/linq"
)

conn, err := sql.Open("sqlite", "file:test.db?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
db := linq.Open(conn, sqlite.Dialect{})
```

Turn foreign keys on as shown, because SQLite checks them only if you ask. For `:memory:`, call `conn.SetMaxOpenConns(1)`, because every connection gets its own empty database.

SQLite does less than the other two. Note these limits:

- It needs version 3.35 or newer, for `RETURNING`.
- A migration can't change a column's type, and can't drop a foreign key or a check. It says so in an error. Making a text longer is fine, because SQLite doesn't keep the length. Foreign keys and checks that a migration adds with a new table go inside its `CREATE TABLE`. Adding one to a table that exists is an error.
- `linq.JSONContains` and the functions of `linqpq` are not available. Reading a value inside a JSON column works.
- `WithIsolation` and `ReadOnly` have no effect on the database.
- A unique violation names the columns and not the constraint. golinq finds the constraint of your model by its columns, so an error you chose with `WithError` still comes back. A foreign key violation doesn't say which key failed, so `WithError` on a reference has no effect.
- A UUID is stored as text, and the types `bool`, `time.Time` and JSON as the types SQLite has for them.

## rqlite

[rqlite](https://rqlite.io) is SQLite behind an HTTP API, and it can run as a cluster. golinq has a driver for it, because the usual driver's transactions do nothing. Import the dialect, and the driver registers itself:

```go
import (
	"database/sql"

	"github.com/The127/golinq/dialect/rqlite"
	"github.com/The127/golinq/linq"
)

conn, err := sql.Open("rqlite", "http://localhost:4001")
db := linq.Open(conn, rqlite.Dialect{})
```

A user and password in the address are sent as basic authentication. To choose the `http.Client`, use `sql.OpenDB(connector.WithClient(client))` with the connector from `rqlite.NewConnector`. Start rqlite with `-fk`, because it checks foreign keys only then.

rqlite writes the SQL of SQLite, so the limits of [SQLite](#sqlite) apply. Note these differences:

- Reads ask the leader of the cluster, so a read sees your write before it.
- rqlite can't keep a transaction open between two statements. `db.Transaction` returns `rqlite.ErrTransactionsNotSupported`.
- `SaveChanges` works. It collects its statements and sends them in one request, and rqlite runs them as one transaction, so all of them are written or none. A row that someone changed or deleted gives an `ErrConcurrencyConflict`, like on the other databases.
- rqlite tells a generated key only after it ran the batch. A new child gets the key of its new parent inside the batch, so [relationships](sessions.md#relationships) work. A `SavedInterceptor` or an After trigger runs before the batch is sent, so it can't see a key or a version that the database gives. If a save needs that, `SaveChanges` returns an error. Give the entity its key before `Add`. The statements that such a hook runs with `Tx` join the batch, and reading with `Tx` returns an error. So does `LastInsertId` and `RowsAffected` of the result of a statement, because it has not run yet.
- `Session.Upsert` and `Session.InsertIgnore` run in the batch, and the row they were given holds the stored row after `SaveChanges`. A `SavedInterceptor` can't run in a save with one, for the reason above. The row of an upsert is read when the batch is made, so it can't hold a key that an insert of the same save gets from the database.
- A parent with a generated key needs a rowid, so its table can't be `WITHOUT ROWID`. The batch uses a temporary table named `linq_rows` and drops it again.
- A `[]byte` can't be a parameter, because the HTTP interface has no blobs. golinq returns an error and doesn't store text.
- A time is sent in UTC.
- Migrations don't work on rqlite yet, because they run in a transaction.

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
