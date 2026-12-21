# Getting started

This page takes you from nothing to a query that runs against PostgreSQL. It needs Go 1.27 or newer and a PostgreSQL database.

## Install the command

First, install `golinq`:

```sh
go install github.com/The127/golinq/cmd/golinq@latest
```

Then add the library to your module with `go get github.com/The127/golinq`.

Then check that `golinq` is on your `PATH`. It takes the same commands as `go`: `build`, `test`, `run` and `vet`.

## Create a table

golinq maps the struct `User` to the table `users` by convention. The [mapping](mapping.md) page lists the rules and how to change them. For now, create a table and a few rows:

```sql
create table users (id serial primary key, name text not null, age int not null, email text);
insert into users (name, age, email) values
  ('Ada', 36, 'ada@example.com'),
  ('Linus', 17, 'linus@example.com'),
  ('Grace', 45, null),
  ('Alan', 41, 'alan@example.com');
```

## Write the program

Then write a program that opens the database and runs a query:

```go
package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/The127/golinq/dialect/postgres"
	"github.com/The127/golinq/linq"
)

type User struct {
	ID    int
	Name  string
	Age   int
	Email *string
}

func main() {
	ctx := context.Background()

	conn, err := sql.Open("pgx", os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close()

	db := linq.Open(conn, postgres.Dialect{})

	minAge := 18
	users, err := db.Source[User]().
		Where(func(u User) bool { return u.Age >= minAge && u.Email != nil }).
		OrderByDescending(func(u User) any { return u.Age }).
		Take(5).
		ToList(ctx)
	if err != nil {
		log.Fatal(err)
	}

	for _, user := range users {
		fmt.Println(user.Name, user.Age, *user.Email)
	}
}
```

`linq.Open` takes a `*sql.DB` and a dialect. The dialect writes the SQL that differs between databases. `db.Source[User]()` starts a query over the table of `User`. The query only runs when you call `ToList`.

## Run it with golinq

Finally, run the program with `golinq` and not with `go`:

```sh
export DATABASE_URL='postgres://postgres:pg@localhost:5432/postgres?sslmode=disable'
golinq run .
```

It prints the two adults that have an email address, the oldest first:

```
Alan 41 alan@example.com
Ada 36 ada@example.com
```

Note that `go run .` compiles, but the query panics with `linq: this query was not precompiled, build with the golinq command`. The lambdas are only translated by `golinq`. Use `golinq test ./...` for your tests too.

To see the SQL a query writes, call `ToSQL()` instead of `ToList`. It returns the statement and its arguments:

```
SELECT "t0"."id", "t0"."name", "t0"."age", "t0"."email" FROM "users" AS "t0" WHERE (("t0"."age" >= $1) AND ("t0"."email" IS NOT NULL)) ORDER BY "t0"."age" DESC LIMIT 5 [18]
```

The value of `minAge` is not in the text. It goes in as the argument `$1`.

## Next

- [How it works](how-it-works.md) explains what `golinq` does to your code.
- [Queries](queries/index.md) lists what you can do in a query.
- [Mapping](mapping.md) explains how structs become tables.
