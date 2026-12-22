# How it works

This page explains what the `golinq` command does, so you know why it is needed and what to expect when something goes wrong.

## The problem

A condition like `func(u User) bool { return u.Age >= minAge }` is a Go function. At run time, it is compiled code. A library can call it, but it can't read it, so it can't turn it into `WHERE age >= $1`.

## What golinq does

golinq reads your source code before the build. It finds each call that takes a lambda, like `Where` or `OrderBy`, and translates the lambda to an expression tree. Then it puts the tree in front of the call:

```go
// what you write
db.Source[User]().Where(func(u User) bool { return u.Age >= minAge })

// what the compiler sees
db.Source[User]().WithLambda(tree, func() []any { return []any{minAge} }).Where(func(u User) bool { return u.Age >= minAge })
```

The lambda stays plain Go. The compiler checks it, and your editor sees ordinary code. The tree is data that tells golinq how to write the SQL. A query that never went through the precompiler panics and tells you to use `golinq`.

Your files on disk don't change. `golinq` writes the rewritten sources to temporary copies and passes them to the `go` command with its `-overlay` flag. When the command ends, the copies are deleted.

## What Go evaluates

Anything in a lambda that doesn't use its parameter is not translated. Go evaluates it when the query runs, and the value goes into the query as an argument. That covers captured variables, function calls and `time.Now()`.:

```go
input := "  Ada "
db.Source[User]().Where(func(u User) bool { return u.Name == strings.TrimSpace(input) })
```

Go runs `strings.TrimSpace(input)` and sends `Ada` as the argument.

This is also why `minAge` in the example above is a `$1` and not part of the SQL text. It can't be used to inject SQL.

## What a lambda may contain

A lambda is local variables and one `return` statement. A local variable is declared once with `:=` and never assigned again:

```go
Where(func(u User) bool { limit := minimum * 2; return u.Age >= limit })
Select(func(u User) Summary { years := u.Age + 1; return Summary{Label: u.Name, Years: years} })
```

A variable that doesn't read the row is computed by Go when the query is built. One that reads the row is written into the SQL wherever you use it. `if`, `switch` and loops aren't supported. In the `return` you can use:

- fields of the parameter, like `u.Age`, and nested fields in a [join](queries/joins.md)
- comparisons, `&&`, `||`, `!`, arithmetic and `+` on strings
- `*x` for a pointer field
- `strings.Contains`, `HasPrefix`, `HasSuffix`, `ToLower` and `ToUpper`
- `After`, `Before` and `Equal` of a `time.Time` field
- `slices.Contains(ids, u.ID)`, which becomes `IN (...)`
- `x == nil`, which becomes `IS NULL`
- conversions of numbers, like `float64(u.Age)`, and a minus sign
- [navigation properties](navigation.md) and [subqueries](queries/subqueries.md)

A `Select` returns a struct literal with keyed fields, or a single value.

## Errors

If a lambda has something golinq can't translate, the build fails and says where:

```
/home/you/project/bad.go:6:26: golinq: a lambda body is local variables, like limit := 3, and one return statement. If, switch and loops aren't supported
```

The error comes from `golinq`, not from the compiler. It names the file, the line and the column of the lambda. Fix it and build again.

The mapping can fail at run time, because the mapping of a struct can be configured in code that runs when the program starts. See [mapping](mapping.md#mistakes-fail-loudly).

## Commands

`golinq build`, `test`, `run` and `vet` pass every flag on to `go`, so write them as you would write `go test -race -count=1 ./...`. They precompile `./...` of the current directory, whatever package you name. Coverage works too, so `golinq test -cover ./...` reports the lines of your own files.

Use `golinq` for CI as well. The [CLI reference](cli.md) lists every command.

## The packages

- `linq` is the runtime: the expression tree, the query, the mapping and the `Dialect` interface. It knows no database.
- `dialect/postgres` and `dialect/mysql` write the SQL that differs between databases. See [databases](databases.md).
- `migrate` holds the schema snapshot, the diff, the migration builder and the migrator. `migrate/runner` is the small program that `golinq` runs inside your module.
- `internal/precompile` translates the lambdas and writes the overlay. `cmd/golinq` is the command line.
