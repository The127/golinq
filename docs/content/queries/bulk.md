# Bulk operations and your own SQL

A [session](../sessions.md) loads a row to change it. To change or delete many rows in one statement, or to run SQL that golinq can't write, use these.

## ExecuteDelete and ExecuteUpdate

```go
deleted, err := db.Source[User]().
	Where(func(u User) bool { return u.Deleted && u.Age < 18 }).
	ExecuteDelete(ctx)

changed, err := db.Source[Account]().
	Where(func(a Account) bool { return a.Balance < 0 }).
	ExecuteUpdate(ctx, func(a Account) Account { return Account{Balance: a.Balance * 2, Note: "reviewed"} })
```

Both return the number of rows that changed. `ExecuteUpdate` takes a struct literal that names the fields to set. A value can read the row, like `a.Balance * 2`.

Note these limits:

- The rows aren't loaded. A session doesn't know about the change, interceptors and triggers don't run, and a version field isn't raised.
- [Query filters](../mapping.md) apply, so a soft deleted row isn't touched. Call `IgnoreQueryFilters()` to reach it.
- A query with `Skip`, `Take`, a join, `GroupBy`, `Select` or `FromSQL` can't be used. A condition can use a subquery, like `a.Orders.Any()`.
- `ExecuteUpdate` can't set the key. It sets a JSON field to a value that you pass in, like a struct, a slice or a nil pointer. It replaces the whole document, so to change one key, read the row, change it and save it with a [session](../sessions.md).

## FromSQL

`FromSQL` starts a query on the rows of your statement:

```go
users, err := db.FromSQL[User]("SELECT * FROM users WHERE age > $1", 18).
	Where(func(u User) bool { return u.Name != "" }).
	OrderBy(func(u User) any { return u.Name }).
	ToList(ctx)
```

The statement returns a column for every mapped field, named like the column. `SELECT *` does that. Write the placeholders of your database, `$1` for PostgreSQL and `?` for MySQL.

golinq writes your statement as a subquery in `FROM`, so `Where`, `OrderBy`, `Include` and the rest still work. A session's `FromSQL` tracks the rows like its `Source`. Note that the statement can't end in a semicolon, and a `Select` after it can't take arguments, because the placeholders of your statement are numbered from 1.

## ExecuteSQL

`db.ExecuteSQL(ctx, "UPDATE users SET age = age + 1 WHERE id = $1", 7)` runs a statement that returns no rows and says how many rows it changed.
