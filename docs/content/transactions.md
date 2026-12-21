# Transactions

By default, every `SaveChanges` is its own database transaction, and a query runs on its own connection. To make several saves, queries and [bulk operations](queries/bulk.md) one unit that commits or rolls back as a whole, use `db.Transaction`:

```go
err := db.Transaction(ctx, func(ctx context.Context, tx *linq.DB) error {
	session := tx.NewSession()

	order := &Order{Total: 10}
	if err := session.Add(order); err != nil {
		return err
	}

	if err := session.SaveChanges(ctx); err != nil {
		return err
	}

	// This sees the order, because it runs in the same transaction.
	stock, err := tx.Source[Stock]().Where(func(s Stock) bool { return s.Sku == "a" }).First(ctx)
	if err != nil {
		return err
	}

	stock.Quantity--

	return session.SaveChanges(ctx)
})
```

If the function returns `nil`, the transaction commits. If it returns an error or panics, the transaction rolls back and `Transaction` returns the error. A panic goes on after the rollback. If the context ends, the database rolls back.

Use the `tx` that the function gets for everything inside it. The `db` outside runs on other connections, so it doesn't see the changes, and it doesn't take part in the rollback.

## What `tx` is

`tx` is a `*linq.DB` that runs on one connection of your pool, with a transaction open. It has the same methods as the `db`. A session you make from it, `tx.NewSession()`, reads and saves in the transaction. That includes [`Include`](include.md), [`FromSQL`](queries/bulk.md) and the [interceptors and triggers](interceptors.md) of the `db`.

## Savepoints and nesting

A `SaveChanges` in a transaction runs in a savepoint. If it fails, for example on a constraint, its writes are undone and the transaction stays usable. Without the savepoint, PostgreSQL would refuse every statement after the error. So you can handle the error and go on:

```go
if err := session.SaveChanges(ctx); errors.Is(err, linq.ErrUniqueViolation) {
	// Use the row that is there already, and go on in the same transaction.
}
```

Calling `tx.Transaction` inside a transaction starts a nested one, which is a savepoint too. If it fails, only its own writes are undone.

## Sessions after a rollback

A session that saved in a part that rolled back goes back to what it had before that `SaveChanges`. The rows it inserted are added again, without the keys the database gave them, and the changes it wrote are pending again. So after a failed nested transaction you can save again.

[Interceptors](interceptors.md) that run after a commit wait for the commit of the whole transaction. They don't run if it rolls back.

## Isolation level and read only

Pass options after the function:

```go
err := db.Transaction(ctx, work, linq.WithIsolation(sql.LevelSerializable))
err = db.Transaction(ctx, report, linq.ReadOnly())
```

A nested transaction takes no options. It uses the ones of the transaction it is in.

## Retrying

At a high isolation level, or after a deadlock, the database ends a transaction and asks you to run it again. golinq turns these errors into `linq.ErrSerializationFailure` and `linq.ErrDeadlock`, see [database errors](errors.md). To retry, call `Transaction` again with the whole function:

```go
for attempt := 0; attempt < 3; attempt++ {
	err = db.Transaction(ctx, work, linq.WithIsolation(sql.LevelSerializable))
	if !errors.Is(err, linq.ErrSerializationFailure) && !errors.Is(err, linq.ErrDeadlock) {
		break
	}
}
```

Make new sessions inside the function, because a retry starts from the database again.

## Limits

- Sessions of one transaction can save from several goroutines, and the `SaveChanges` calls take turns. Queries from several goroutines at once depend on your driver, because a transaction has one connection.
- Don't use `tx` after the function returns.
- `tx.Migrate` is an error. Call it on the `db` outside.
- A session of the `db` outside can't join a transaction. Make it from `tx`.
