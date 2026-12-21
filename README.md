# golinq

Write database queries in Go as typed functions, like LINQ in C#:

```go
minAge := 18
users, err := db.Source[User]().
	Where(func(u User) bool { return u.Age >= minAge && u.Email != nil }).
	OrderByDescending(func(u User) any { return u.Age }).
	Take(5).
	ToList(ctx)
```

The compiler and your editor check the function. If you rename `Age`, the query stops compiling. golinq translates it to SQL at build time, for PostgreSQL, MySQL and SQLite. It also maps your structs to tables and writes migrations.

Read the [documentation](https://the127.github.io/golinq/).

## Try it

You need Go 1.27 or newer. Install the `golinq` command and use it in place of `go` for `build`, `test`, `run` and `vet`:

```sh
go install github.com/The127/golinq/cmd/golinq@latest
golinq test ./...
```

The [getting started](https://the127.github.io/golinq/getting-started/) page walks through a first query.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) and the [development page](https://the127.github.io/golinq/development/).

## License

Apache-2.0. See [LICENSE](LICENSE).
