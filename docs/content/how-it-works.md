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

A lambda has a single `return` statement, or `if` and `switch` statements where every branch ends in a `return` with a value. golinq writes the branches as one `CASE`:

```go
Select(func(u User) string {
	switch {
	case u.Age < 18:
		return "minor"
	case u.Age < 40:
		return "adult"
	}

	return "senior"
})
```

A `switch` can have a tag, like `switch u.Name { case "Ann", "Bob": ... }`. Loops, variables and a struct literal inside a branch aren't supported. To build a struct, use one `return` with the struct. In a `return` you can use:

- fields of the parameter, like `u.Age`, and nested fields in a [join](queries/joins.md)
- comparisons, `&&`, `||`, `!`, arithmetic and `+` on strings
- `*x` for a pointer field
- `strings.Contains`, `HasPrefix`, `HasSuffix`, `ToLower` and `ToUpper`
- `Year`, `Month`, `Day`, `Hour`, `Minute` and `Second` of a `time.Time`
- `strings.ReplaceAll(text, old, new)` and `math.Abs(number)`
- `len(text)` for the bytes and `utf8.RuneCountInString(text)` for the characters of a text
- `After`, `Before` and `Equal` of a `time.Time` field
- `slices.Contains(ids, u.ID)`, which becomes `IN (...)`
- `x == nil`, which becomes `IS NULL`
- conversions of numbers, like `float64(u.Age)`, and a minus sign
- [navigation properties](navigation.md) and [subqueries](queries/subqueries.md)

A `Select` returns a struct literal with keyed fields, or a single value.

## Errors

If a lambda has something golinq can't translate, the build fails and says where:

```
/home/you/project/bad.go:6:26: golinq: a lambda body is one return statement, or if and switch statements that all end in a return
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
