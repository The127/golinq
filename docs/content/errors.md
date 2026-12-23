# Database errors

A database refuses a row with an error like `duplicate key value violates unique constraint "ix_users_email"`. The text and the code differ in PostgreSQL and MySQL, and the driver hides them in its own error type. To react to it, you would have to parse the driver's error in every place that writes.

golinq does that for you. `SaveChanges` returns errors that you test with `errors.Is`, the same ones for both databases:

```go
err := session.SaveChanges(ctx)

switch {
case errors.Is(err, linq.ErrUniqueViolation):
	// a duplicate key or a duplicate value in a unique index
case errors.Is(err, linq.ErrForeignKeyViolation):
	// a row refers to a row that isn't there, or a row that others refer to is deleted
case errors.Is(err, linq.ErrDeadlock), errors.Is(err, linq.ErrSerializationFailure):
	// run the transaction again
}
```

The errors are `ErrUniqueViolation`, `ErrForeignKeyViolation`, `ErrNotNullViolation`, `ErrCheckViolation`, `ErrDeadlock`, `ErrSerializationFailure`, `ErrLockTimeout` and `ErrValueTooLong`.

To see where it happened, use `errors.As`:

```go
var database *linq.DatabaseError
if errors.As(err, &database) {
	// database.Table is "users" and database.Constraint is "ix_users_email"
	// database.Err is the error of the driver
}
```

`Table`, `Constraint` and `Column` are what the database says, and a field is empty if it says nothing. MySQL, for example, doesn't name the table of a foreign key or a NOT NULL violation, and `SaveChanges` fills in the table it was writing.

## Your own error for a constraint

A message like "unique constraint violated" is not what the caller of your service wants to know. Give the constraint the error that it should become, with `WithError`:

```go
var (
	ErrEmailTaken  = errors.New("the email is taken")
	ErrNoSuchTeam  = errors.New("the team doesn't exist")
	ErrNameMissing = errors.New("the name is missing")
)

func (UserConfiguration) Configure(builder *linq.EntityBuilder[User]) {
	builder.HasIndex(func(u User) any { return u.Email }).IsUnique().WithError(ErrEmailTaken)
	builder.HasOne(func(u User) linq.ManyToOne[Team] { return u.Team }).WithError(ErrNoSuchTeam)
	builder.Property(func(u User) any { return u.Name }).WithNotNullError(ErrNameMissing)
	builder.WithPrimaryKeyError(ErrUserExists)
}
```

`SaveChanges` then returns your error. It also still matches `linq.ErrUniqueViolation`, and `errors.As` still finds the `*linq.DatabaseError`, so nothing is lost:

```go
err := session.SaveChanges(ctx)
errors.Is(err, ErrEmailTaken)            // true
errors.Is(err, linq.ErrUniqueViolation)  // true
err.Error()                              // "the email is taken"
```

golinq finds the constraint by its name in the error of the database. That name is the one that [migrations](migrations.md) create, so name the constraints in your model, or let the [naming strategy](mapping.md#naming) choose them, and make the database with migrations. If the database has other names, nothing matches, and you get the `*linq.DatabaseError`.

| Method | Catches |
| --- | --- |
| `HasIndex(...).WithError(err)` | a duplicate value in a unique index. The index has to be unique |
| `HasOne(...).WithError(err)`, `HasMany(...).WithError(err)` and `HasForeignKey[...](...).WithError(err)` | a foreign key violation, when you insert a child with no parent and when you delete a parent that has children |
| `WithPrimaryKeyError(err)` | a duplicate primary key |
| `Property(...).WithNotNullError(err)` | a NULL in a column that doesn't take it |
| `HasCheckConstraint(...).WithError(err)` | a row that a [check constraint](migrations.md#check-constraints) refuses |

## Errors of your own statements

If you run SQL on the connection yourself, translate its error with `db.TranslateError(err)`. It returns the same errors as `SaveChanges`, and it returns an error that it doesn't know as it is.

```go
_, err := conn.ExecContext(ctx, "INSERT INTO users ...")
err = db.TranslateError(err)
```

## What a dialect has to do

The PostgreSQL dialect knows the errors of `pgx` and `lib/pq`, and the MySQL dialect knows the ones of `go-sql-driver/mysql`. Another driver, or another database, needs a dialect that implements `linq.ErrorClassifier` with the method `ClassifyError(err error) (linq.Failure, bool)`. Without it, nothing is translated.

