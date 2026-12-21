# golinq

golinq lets you write database queries in Go as typed functions, like LINQ in C#.

Most Go code writes queries as strings. A typo in a column name or a wrong type only shows up when the query runs. Query builders move the names into method calls, but they are still strings. With golinq, a condition is a Go function, so the compiler and your editor check it:

```go
minAge := 18
users, err := db.Source[User]().
	Where(func(u User) bool { return u.Age >= minAge && u.Email != nil }).
	OrderByDescending(func(u User) any { return u.Age }).
	Take(5).
	ToList(ctx)
```

If you rename `Age` in `User`, this code stops compiling. It doesn't fail in production.

Go can't read a function at run time, so golinq translates your functions to SQL at build time. You build and test with the `golinq` command, which wraps `go`. The [how it works](how-it-works.md) page explains what it does and why your files stay as they are.

golinq also reads the mapping between your structs and your tables from conventions, tags or configuration types. It writes [migrations](migrations.md) from the difference between your structs and the last migration. It supports PostgreSQL, MySQL and SQLite.

## What you need

Go 1.27 or newer, because queries use generic methods like `db.Source[User]()` and `q.Select(...)`.

## Where to go next

- To run your first query, follow [getting started](getting-started.md).
- To see what a query can do, read [queries](queries/index.md).
- To map your structs to tables, read [mapping](mapping.md).
- To change rows, read [change tracking](sessions.md). To change many rows with one statement, read [bulk operations](queries/bulk.md).
- To change a schema, read [migrations](migrations.md).
- To save, read and save again as one unit, read [transactions](transactions.md).
- To run code on every save, read [interceptors](interceptors.md). For code about one type, read [triggers](triggers.md).
- To react to a refused row, read [database errors](errors.md).
- To see what doesn't work yet, read the [limits](limits.md).
