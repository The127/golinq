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

You can call `Add` and `Remove` in any order, see [the order of the changes](#the-order-of-the-changes). If the key is an integer that you left empty, the database numbers the row, and `SaveChanges` sets the key in your entity. PostgreSQL returns it with `RETURNING`, and MySQL gives it as the last insert ID.

Any other key you set yourself before `Add`, like a UUID or a code. `Add` returns an error if such a key is empty.

```go
document := &Document{ID: uuid.New(), Title: "Plan"}
err := session.Add(document)
```

## The order of the changes

The database refuses a child whose parent isn't there yet, and it refuses to delete a parent that still has children. `SaveChanges` finds an order that works, from the foreign keys and the unique indexes in your model:

- A parent is inserted before its children.
- A child is deleted, or moved to another parent, before its old parent is deleted.
- A unique value is given up before another row takes it. You can remove a user and add a new one with the same email.

golinq knows a foreign key from a navigation property. If you have none, [declare the foreign key](mapping.md#foreign-keys-without-a-navigation-property). If the model doesn't have it, golinq can't put the rows in the right order, and the database may refuse them. The same goes for a unique index that isn't in the model.

`SaveChanges` only orders the changes you make. If you delete a parent, it doesn't delete the children for you. Call `Remove` on each of them, because taking them out of the `Rows` of a parent that you remove too does nothing.

If changes need each other in a circle, like two new rows that refer to each other, no order works. `SaveChanges` returns an error that names them and writes nothing. Save them in two steps in one [transaction](transactions.md): insert the rows without one of the references, call `SaveChanges`, then set the reference and call it again.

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

### A row that you don't change

Sometimes a save is only right if a row is still as you read it, but the save doesn't change that row. An example is a message that you add only if its author wasn't changed or removed since you read them. Call `RaiseVersion` for that row:

```go
agent, err := session.Source[Agent]().Find(ctx, id)
// ...
err = session.RaiseVersion(agent)
err = session.Add(&Message{AgentID: agent.ID, Text: text})
err = session.SaveChanges(ctx)
```

`SaveChanges` adds the message and raises the version of the agent by one, in the same transaction. If someone changed or removed the agent in between, it returns `ErrConcurrencyConflict` and adds nothing. Note that every other session that read the agent before now fails on its next save too, because the version went up.

`RaiseVersion` returns an error for an entity without a version field, for one that you added and didn't save, and for one that you removed.

### The xmin of PostgreSQL

On PostgreSQL, you can use the `xmin` of the row as the version, so the table needs no version column. Every row has `xmin`, and PostgreSQL sets it to the transaction that last wrote the row. Mark a `uint32` field with the tag `db:",xmin"`, or call `IsXmin()` on the property:

```go
type Account struct {
	ID      int
	Balance int
	Version uint32 `db:",xmin"`
}
```

The field is not a column, so [migrations](migrations.md) create nothing for it. A session reads it with the row, and every `INSERT` and `UPDATE` returns the new one with `RETURNING`. Updates and deletes match the row only if `xmin` is still the one the session read, and a conflict works like with an integer version.

Note that every write to the row changes `xmin`, also one that sets a column to the value it had. A conflict can therefore come from a change that you wouldn't call one. With another database, a session refuses an entity with an `xmin` field.

### Without a version

An entity without a version still fails with a conflict if its row is gone. It doesn't notice that someone changed the row, so the last write wins.

On MySQL, an update that writes the values that the row has matches no row, and counts as a conflict. This only happens to an entity without a version. Set `clientFoundRows=true` in the connection string to make MySQL count the matched rows.

## Errors

If the database refuses a row, `SaveChanges` rolls back and returns an error that you can test with `errors.Is`, like `linq.ErrUniqueViolation`. You can also give a constraint an error of your own. See [database errors](errors.md).

## Transactions

Each `SaveChanges` runs in its own transaction. To make several saves one unit, use `db.Transaction`. See [transactions](transactions.md).

## Code on every save

To run code before, inside or after every `SaveChanges`, like setting `UpdatedAt` or writing an audit row, add an [interceptor](interceptors.md).

## What a session doesn't do

- It doesn't know about rows that [`ExecuteUpdate` and `ExecuteDelete`](queries/bulk.md) change, because they don't load them.
- It doesn't track keyless entities, or entities with a composite key. golinq has no composite keys in the mapping yet.
- It doesn't follow a navigation property of a query that didn't go through `session.Source`, because those rows aren't tracked.
- It can't change a key. If the key of a tracked entity changes, `SaveChanges` returns an error. Remove the entity and add a new one.
- It isn't safe for concurrent use. Make one session for each unit of work, like a request.
