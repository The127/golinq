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

- The rows aren't loaded. A session doesn't know about the change, and interceptors and triggers don't run.
- A version field goes up by one, unless the function sets it. A session that read the row before gets a conflict on its next save.
- [Query filters](../mapping.md) apply, so a soft deleted row isn't touched. Call `IgnoreQueryFilters()` to reach it.
- A query with `Skip`, `Take`, a join, `GroupBy`, `Select` or `FromSQL` can't be used. A condition can use a subquery, like `a.Orders.Any()`.
- `ExecuteUpdate` can't set the key. It sets a JSON field to a value that you pass in, like a struct, a slice or a nil pointer. It replaces the whole document, so to change one key, read the row, change it and save it with a [session](../sessions.md).

## Upsert and InsertIgnore

An upsert inserts a row, or changes the row that it clashes with, in one statement. Two callers at the same time can't both insert it, and neither fails. Say which fields find the clash, and what to set when there is one:

```go
rows, err := db.Source[Tag]().Upsert(ctx, &tag,
	func(t Tag) any { return TagName{RepositoryID: t.RepositoryID, Name: t.Name} },
	func(existing, incoming Tag) Tag {
		return Tag{ManifestID: incoming.ManifestID, Version: existing.Version + 1}
	})

inserted, err := db.Source[RepositoryBlob]().InsertIgnore(ctx, &blob,
	func(b RepositoryBlob) any { return BlobKey{RepositoryID: b.RepositoryID, BlobID: b.BlobID} })
```

The first function names the fields of a unique index or of the key, like `HasIndex`. It returns one field, or a struct literal with keyed fields. The index has to be unique in the model, with `IsUnique()`. Otherwise you get an error. Because the names come from the function, a renamed field breaks the build.

The second function gets the row that exists and the row that you passed. It returns a struct literal that names the fields to set, like `ExecuteUpdate`. `incoming.ManifestID` is the value you passed, and `existing.Version + 1` reads the row in the table. `InsertIgnore` has no second function. If the row exists, it stays as it is.

When the call returns, your row holds the row as stored, with its key and the values that the database gave it. If the row existed, that is the row of the table and not what you passed, so a key that the database made for your row is the key of the existing one. `Upsert` returns 1, and `InsertIgnore` returns 1 if it inserted the row and 0 if it existed.

If you use a [session](../sessions.md), queue the call and let `SaveChanges` run it in its transaction:

```go
err := session.Upsert(&tag,
	func(t Tag) any { return TagName{RepositoryID: t.RepositoryID, Name: t.Name} },
	func(existing, incoming Tag) Tag {
		return Tag{ManifestID: incoming.ManifestID, Version: existing.Version + 1}
	})

err = session.SaveChanges(ctx)
```

`session.Upsert` and `session.InsertIgnore` take the same functions and return only an error, for a call that is wrong. They write nothing until `SaveChanges`. Then they run in the [order that the foreign keys and unique indexes need](../sessions.md#the-order-of-the-changes), so a row can refer to an entity that you added. After `SaveChanges`, the row holds the row as stored. If `SaveChanges` fails, the row is as you passed it and the call stays queued. Interceptors see the call as a `ChangeUpsert` or `ChangeInsertIgnore`.

Note these limits:

- Like `ExecuteUpdate`, a session doesn't track the row. A version field goes up by one, unless the update sets it, so a session that read the row before gets a conflict on its next save. A row that a session tracks stays as it was loaded.
- The update can't set a field that finds the clash.
- The query can't have `Where`, `Select` or a join.
- MySQL has no conflict target. It reacts to every unique key of the table, and golinq only checks that the first function names a unique index. The row that comes back is found by the fields of the first function.
- On MySQL and for `InsertIgnore`, the stored row is read with a second `SELECT`. Use a [transaction](../transactions.md) if another writer must not change it in between.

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
