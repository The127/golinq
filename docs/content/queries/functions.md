# Functions of the database

## LIKE

`linq.Like(text, pattern)` is `LIKE`. In the pattern, `%` is any text and `_` is one character:

```go
users, err := db.Source[User]().
	Where(func(u User) bool { return linq.Like(u.Name, "A%") }).
	ToList(ctx)
```

To search for a text that someone typed, escape its wildcards. `!` is the escape character, and `linq.EscapeLike` does it for you:

```go
Where(func(u User) bool { return linq.Like(u.Name, "%"+linq.EscapeLike(typed)+"%") })
```

If you only need "contains", "starts with" or "ends with", `strings.Contains`, `strings.HasPrefix` and `strings.HasSuffix` escape the text already, also if it is a column.

Whether `Like` ignores the case depends on the database. PostgreSQL tells `A` from `a`. MySQL doesn't with most collations. To ignore the case everywhere, use `linq.ILike`. It takes the same pattern, and it lowers both sides, so an index on the column isn't used:

```go
Where(func(u User) bool { return linq.ILike(u.Name, "a%") })
```

PostgreSQL also has `linqpq.ILike`, see below. It is the operator `ILIKE`, which a trigram index can serve.

## Functions of one database

Some functions exist in one database only. They live in a package of their own, so a program for another database never sees them. Import the package of your database, and use its functions in a lambda like any other:

```go
import "github.com/The127/golinq/linqpq"

users, err := db.Source[User]().
	Where(func(u User) bool { return linqpq.ILike(u.Name, "a%") }).
	ToList(ctx)
```

| Package | Database | Functions |
| --- | --- | --- |
| `linqpq` | PostgreSQL | `ILike(text, pattern)`, which is the operator `ILIKE` |
| `linqpq` | PostgreSQL | `HstoreHasKey(column, key)`, `HstoreGet(column, key)` and `HstoreContains(column, hstore)` for a [`linq.Hstore` column](../mapping.md#hstore-columns) |

With another database, the query returns an error that names the function.

For an hstore column, `HstoreGet` is NULL when the key is missing, so a comparison with it is not true:

```go
crates, err := db.Source[Crate]().
	Where(func(c Crate) bool { return linqpq.HstoreHasKey(c.Labels, "team") && linqpq.HstoreGet(c.Labels, "env") == "prod" }).
	ToList(ctx)
```

`HstoreContains` is true if the column has every key and value you give it. A GIN index makes it fast, and `HasMethod("gin")` is enough, because PostgreSQL picks the operator class for hstore:

```go
linqpq.HstoreContains(c.Labels, linq.Hstore{"env": "prod"})

builder.HasIndex(func(c Crate) any { return c.Labels }).HasMethod("gin")
```

## Your own functions

You can add functions with no change to golinq. Create a package. Tell the precompiler that its functions are SQL with a constant, and write each function as a stub that panics, because the precompiler turns the call into SQL:

```go
package myfuncs

const GolinqSQLFunctions = "myfuncs"

func Reverse(text string) string { panic("only works inside a lambda") }
```

Then give the SQL of each function to the database. Either add `linq.WithFunction` when you open it, or implement `RenderFunction` in a dialect:

```go
db := linq.Open(conn, dialect, linq.WithFunction("myfuncs", "Reverse", func(arguments []string) string {
	return "REVERSE(" + arguments[0] + ")"
}))
```

The arguments are SQL that is rendered already, and the values in them are query arguments. A function that you give with `WithFunction` wins over the one of the dialect. If no one gives the SQL of a function, the query returns an error that names it.
