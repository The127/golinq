# Change tracking

A query reads rows. To change a row, you write an `UPDATE` by hand, and if two people change the same row at the same time, the second write silently undoes the first.

A `Session` does both for you. It remembers the entities it read, notices what you change in them and writes the changes in one transaction. If someone else changed a row in the meantime, it refuses to write and tells you.

```go
session := db.NewSession()

account, err := session.Source[Account]().
	Where(func(a Account) bool { return a.Owner == "ann" }).
	First(ctx)
if err != nil {
	return err
}

account.Balance -= 10

err = session.SaveChanges(ctx)
```

`SaveChanges` runs `UPDATE accounts SET balance = $1, version = $2 WHERE id = $3 AND version = $4`. It only writes the column you changed.

## Reading

`session.Source[Account]()` is a query like `db.Source[Account]()`, but the session tracks every row it returns. The methods work the same: `Where`, `OrderBy`, `Skip`, `Take`, `Include`, `GroupBy`, `Select`, `CountRows`, `Exists` and the aggregates. Only `Join` and `LeftJoin` need `AsNoTracking` first, because they take a plain query. The results are pointers: `ToList` returns `[]*Account`, `First` returns `*Account` and `Find(ctx, 1)` returns the row with that key. Change an entity through its pointer, and the session sees it.

A session returns the same pointer for the same key, however you read the row. If `Find`, `First` and `ToList` all read the account with the ID 1, you get one `*Account`, so a change made through one is visible in the others. If the session has the row already, it returns the pointer you have and doesn't overwrite the changes you made to it. `Find` doesn't even run a query then.

If you don't plan to save, call `AsNoTracking`. It returns a plain `db.Source` query that gives copies and tracks nothing, which is what you want for a read-only endpoint.

```go
accounts, err := session.Source[Account]().AsNoTracking().ToList(ctx)
```

The entity needs a key. `Select`, `GroupBy` and the aggregates return values, not entities, so they track nothing. The related rows that `Include` loads, like `user.Orders.Rows`, are tracked too, with the same pointers that `Find` and `ToList` return. If the session tracked a row already, `Include` uses it and keeps the changes you made to it.

## Adding, attaching and removing

```go
created := &Account{Owner: "cid", Balance: 7}
err := session.Add(created)
// SaveChanges inserts it, then sets created.ID and created.Version.

err = session.Remove(account)
// SaveChanges deletes the row.

known := &Account{ID: 1, Owner: "ann", Balance: 100, Version: 1}
err = session.Attach(known)
// The session counts it as unchanged. Only what you change afterwards is written.
```

`Attach` is for an entity that the session didn't read, like one from a cache. Its key, and its version if it has one, have to be the ones of the row. `Remove` attaches an entity that the session doesn't track yet. If you remove an entity that you added and didn't save, the session forgets it.

`SaveChanges` inserts in the order you called `Add`, then updates, then deletes. Parents that a navigation property leads to come before their children, see [relationships](#relationships). Otherwise add the parents before the children that refer to them. If the key is an integer that you left empty, the database numbers the row, and `SaveChanges` sets the key in your entity. PostgreSQL returns it with `RETURNING`, and MySQL gives it as the last insert ID.

Any other key you set yourself before `Add`, like a UUID or a code. `Add` returns an error if such a key is empty.

```go
document := &Document{ID: uuid.New(), Title: "Plan"}
err := session.Add(document)
```

## Relationships

The session watches the navigation properties of the entities it tracks, like EF Core. You change `Rows` and `Row`, and `SaveChanges` makes the foreign keys follow:

```go
user, _ := session.Source[User]().Include(func(u User) any { return u.Orders }).First(ctx)

user.Orders.Rows = append(user.Orders.Rows, &Order{Total: 20}) // inserted, with UserID = user.ID
user.Orders.Rows = user.Orders.Rows[1:]                        // the first order is deleted
order.User.Row = otherUser                                     // UserID becomes otherUser.ID
```

- A row that you add to `Rows` is added to the session, and gets the key of its owner. A `Row` that the session doesn't track is added too. If the owner is new as well, `SaveChanges` inserts it first and copies its key in.
- A row that you move to the `Rows` of another owner gets the key of that owner. It isn't deleted.
- A row that you remove from `Rows` is deleted if its foreign key can't be NULL, like `UserID int`. If the foreign key is a pointer, like `ClubID *int`, the row stays and the key becomes NULL.
- If you set `Row` to nil, a pointer foreign key becomes NULL. For a key that can't be NULL, `SaveChanges` returns an error. Remove the row, or set it to another one.

The session compares `Rows` and `Row` with what `Include` loaded, or with what they held when it last looked. A navigation property that you never loaded, and that is empty, changes nothing.

## Defaults

If a field has a [default](migrations.md), `Add` leaves it out of the `INSERT` when it is empty, so the database fills it in. `SaveChanges` then reads the value back into your entity.

```go
type Job struct {
	ID        int
	Title     string
	Status    string    `default:"'new'"`
	CreatedAt time.Time `default:"now()"`
}

job := &Job{Title: "build"}
err := session.Add(job)
err = session.SaveChanges(ctx)
// job.Status is "new" and job.CreatedAt is the time of the database.
```

Note that an empty field always means "use the default", like in EF Core. You can't write `false`, `0` or `""` into a column that has a default. A field that you set is written as it is.

A key can have a default too, like `default:"gen_random_uuid()"` on a UUID in PostgreSQL. The session reads the key back, and `Add` doesn't need it. MySQL can't return a key it made up, except a number from `AUTO_INCREMENT`, so there `SaveChanges` returns an error and you set the key before `Add`. For the other fields, MySQL reads the row back by its key.

## Optimistic concurrency

Mark an integer field as the version of the row:

```go
type Account struct {
	ID      int
	Owner   string
	Balance int
	Version int `db:",version"`
}
```

In a configuration type, write `builder.Property(func(a Account) any { return a.Version }).IsVersion()`.

golinq sets the version to 1 on insert and adds 1 on every update. Every update and delete only matches the row if the version is still the one the session read. If someone else wrote the row first, no row matches. `SaveChanges` rolls everything back and returns an error:

```go
err := session.SaveChanges(ctx)
if errors.Is(err, linq.ErrConcurrencyConflict) {
	var conflict *linq.ConcurrencyError
	errors.As(err, &conflict)
	// conflict.Entity is "Account" and conflict.Key is the ID of the row.
}
```

The entities in memory stay as they were, so you can start over with a new session: load the row again, apply your change and save:

```go
for attempt := 0; attempt < 3; attempt++ {
	session := db.NewSession()

	account, err := session.Source[Account]().Find(ctx, id)
	if err != nil {
		return err
	}

	account.Balance -= amount

	err = session.SaveChanges(ctx)
	if !errors.Is(err, linq.ErrConcurrencyConflict) {
		return err
	}
}
```

The version is an ordinary `NOT NULL` integer column, so [migrations](migrations.md) create it. A struct can have one version field, and it can't be the key.

### Without a version

An entity without a version still fails with a conflict if its row is gone. It doesn't notice that someone changed the row, so the last write wins.

On MySQL, an update that writes the values that the row has matches no row, and counts as a conflict. This only happens to an entity without a version. Set `clientFoundRows=true` in the connection string to make MySQL count the matched rows.

## Errors

If the database refuses a row, `SaveChanges` rolls back and returns an error that you can test with `errors.Is`, like `linq.ErrUniqueViolation`. You can also give a constraint an error of your own. See [database errors](errors.md).

## Transactions

Each `SaveChanges` runs in its own transaction. To make several saves, queries and [bulk operations](queries/bulk.md) one unit, use `db.Transaction`:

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
	...
	return session.SaveChanges(ctx)
})
```

If the function returns `nil`, the transaction commits. If it returns an error or panics, the transaction rolls back and `Transaction` returns the error. Use the `tx` that the function gets for everything inside, not the `db` outside, which runs in its own connection and doesn't see the changes.

Note these details:

- A `SaveChanges` in a transaction runs in a savepoint. If it fails, its writes are undone and the transaction stays usable, so you can handle the error and go on.
- Calling `tx.Transaction` inside a transaction starts a nested one, which is a savepoint too.
- [Interceptors](interceptors.md) that run after a commit wait for the commit of the whole transaction.
- A session that saved in a part that rolled back goes back to what it had before that `SaveChanges`. The rows it inserted are added again, without the keys the database gave them, and the changes it wrote are pending again. So you can handle the error, and save again.
- Sessions of one transaction can save from several goroutines. The `SaveChanges` calls take turns. Queries from several goroutines at once depend on your driver.
- Don't use `tx` after the function returns.
- `tx.Migrate` is an error. Call it on the `db` outside.

To set the isolation level, or to make the database refuse writes, pass options after the function:

```go
err := db.Transaction(ctx, work, linq.WithIsolation(sql.LevelSerializable))
err = db.Transaction(ctx, report, linq.ReadOnly())
```

A nested transaction takes no options. It uses the ones of the transaction it is in.

## Code on every save

To run code before, inside or after every `SaveChanges`, like setting `UpdatedAt` or writing an audit row, add an [interceptor](interceptors.md).

## What a session doesn't do

- It doesn't know about rows that [`ExecuteUpdate` and `ExecuteDelete`](queries/bulk.md) change, because they don't load them.
- It doesn't track keyless entities, or entities with a composite key. golinq has no composite keys in the mapping yet.
- It doesn't follow a navigation property of a query that didn't go through `session.Source`, because those rows aren't tracked.
- It can't change a key. If the key of a tracked entity changes, `SaveChanges` returns an error. Remove the entity and add a new one.
- It isn't safe for concurrent use. Make one session for each unit of work, like a request.
