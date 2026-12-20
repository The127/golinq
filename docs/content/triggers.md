# Triggers

A trigger is code that runs when an entity of one type is written. It is like a trigger of the database, but it lives in your program, in Go. Use it for rules of one type: set `CreatedAt` on insert, refuse to delete an account that has money, write an audit row, or send an event after a user was saved.

```go
db.Triggers[User]().
	BeforeInsert(func(ctx context.Context, event *linq.Event[User]) error {
		event.Entity.CreatedAt = time.Now()

		return nil
	}).
	BeforeUpdate(func(ctx context.Context, event *linq.Event[User]) error {
		event.Entity.UpdatedAt = time.Now()

		return nil
	})
```

Add the triggers once, when you set up the `DB`. Every session runs them when it calls `SaveChanges`. Triggers are built on [interceptors](interceptors.md), so the rules for rounds, errors and rollbacks are the same.

## When they run

| Trigger | When | What it can do |
| --- | --- | --- |
| `BeforeInsert`, `BeforeUpdate`, `BeforeDelete` | Before anything is written | Change the entity, and `Add` and `Remove` more with `event.Session`. An error stops the save |
| `AfterInsert`, `AfterUpdate`, `AfterDelete` | In the transaction, after the statements | Read generated keys and versions, and run statements with `event.Tx`. An error rolls everything back |
| `AfterCommit` | After the commit | Send events. It can't fail the save, and `event.Kind` tells what happened |

Triggers of one kind run in the order that you added them.

## The event

A trigger gets an `*linq.Event[T]`:

- `Entity` is the `*T` that the session tracks.
- `Old` is a copy of the entity as the session read it. It is nil for an insert.
- `Changed("Email")` says whether a field is different from what was read. For an insert, every field counts as changed.
- `Session` is set in the Before triggers, and `Tx` in the After triggers.

## An example with an audit row

```go
db.Triggers[Account]().
	BeforeDelete(func(ctx context.Context, event *linq.Event[Account]) error {
		if event.Entity.Balance > 0 {
			return errors.New("an account with money can't be deleted")
		}

		return event.Session.Add(&AuditEntry{Text: "deleted " + event.Entity.Owner})
	})
```

The audit row is written in the same transaction. If the delete fails, the row is not written either. Triggers also run for the entities that other triggers add, so an `AuditEntry` can have its own `BeforeInsert`.

## What they don't do

- A trigger sees what the session writes. Changes that you make with raw SQL or with another program don't run it.
- `AfterCommit` runs after the data is saved. If sending an event fails, the data stays saved. Write an outbox row in an `After` trigger and send it later, if you can't lose an event.
- To run code for every type, use an [interceptor](interceptors.md).
