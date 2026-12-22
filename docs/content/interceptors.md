# Interceptors

Some code has to run every time you save, whatever saves: set `UpdatedAt`, write an audit row, check a rule across entities, or send an event after the data is safe. Without a hook, you repeat it before every `SaveChanges`, and someone forgets once.

An interceptor hooks into `SaveChanges`. You add it once to the `DB`, and every session runs it.

```go
db.OnSaving(func(ctx context.Context, save *linq.SaveContext) error {
	for _, change := range save.Changes {
		if user, _, isUser := linq.As[User](change); isUser {
			user.UpdatedAt = time.Now()
		}
	}

	return nil
})
```

## The three phases

| Phase | When | What it can do |
| --- | --- | --- |
| `Saving` | Before anything is written | Change entities, and `Add` and `Remove` more with `save.Session`. An error stops the save, and nothing is written |
| `Saved` | In the transaction, after the statements, before the commit | Read the generated keys, versions and defaults, and run statements with `save.Tx`. An error rolls everything back |
| `Committed` | After the commit | Send events and the like. It can't fail the save |

Add a function with `db.OnSaving`, `db.OnSaved` or `db.OnCommitted`. For several phases in one type, give `db.Intercept` a value with the methods `Saving`, `Saved` or `Committed`:

```go
type Audit struct{}

func (Audit) Saved(ctx context.Context, save *linq.SaveContext) error {
	for _, change := range save.Changes {
		_, err := save.Tx.ExecContext(ctx, "INSERT INTO audit (table_name, kind) VALUES ($1, $2)", change.Table, change.Kind.String())
		if err != nil {
			return err
		}
	}

	return nil
}

err := db.Intercept(Audit{})
```

Interceptors run in the order that you added them.

## What a change tells you

`save.Changes` has one `Change` for each entity that is written:

- `Kind` is `ChangeInsert`, `ChangeUpdate`, `ChangeDelete`, `ChangeUpsert` or `ChangeInsertIgnore`.
- `Entity` is the pointer of the entity, and `Table` its table. For an upsert it is the pointer that you passed.
- `Old` is a copy of the entity as the session read it, for an update or a delete.
- `change.Changed("Email")` says whether a field is different from what was read.

`linq.As[User](change)` gives you the `*User`, and the old copy, if the change is about a `User`.

## Rounds

A `Saving` interceptor can add entities, and those need to be seen too. So `Saving` can run more than once in a `SaveChanges`. The first round has the changes that you made. The next round has only the new ones that the interceptors made, until a round finds nothing new. `save.Round` counts them. A hook that adds an entity every time stops with an error after 100 rounds.

The old copy and `Changed` use what the session read. An entity that a `Saving` interceptor changed shows its new values in `Entity` and its old ones in `Old`.

## Errors

Because `Saved` runs before the commit, an error there undoes the save, and golinq puts the generated keys and versions back into your entities as they were. You can fix the cause and call `SaveChanges` again.

`Committed` runs after the commit. If sending an event fails there, the data is saved already. Keep what must not get lost in the transaction, as a row in an outbox table that you write in `Saved`, and send it from there later.

Note that an interceptor runs for every save of the `DB`. Check the type of the entity first, as in the example above, so it only touches what it should.

To run code for one entity type only, use [triggers](triggers.md). They are built on interceptors.
