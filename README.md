# golinq

Write database queries in Go as typed lambdas, like LINQ in C#:

```go
minAge := 18
users, err := db.Source[User]().
	Where(func(u User) bool { return u.Age >= minAge && u.Email != nil }).
	OrderByDescending(func(u User) any { return u.Age }).
	Take(5).
	ToList(ctx)
```

Go can't read a lambda at run time, so a precompiler does it at build time. It
finds each call that takes a lambda, like `Where`, and translates the lambda to
an expression tree. Then it puts the tree in front of the call, as
`q.WithLambda(tree, args).Where(...)`. The lambda is still plain Go, so the
compiler and your editor check it as usual. Without the precompiler, a query
panics and tells you to use it.

## Try it

Run `go build`, `test`, `run` and `vet` through `golinq` instead of `go`. It passes their flags on. It rewrites the sources into
temporary copies and passes them to `go` with `-overlay`. Your files stay as they are.

```sh
go install ./cmd/golinq
docker run -d -e POSTGRES_PASSWORD=pg -e POSTGRES_DB=golinq -p 54329:5432 postgres:18.1
docker run -d -e MYSQL_ROOT_PASSWORD=pw -e MYSQL_DATABASE=golinq -p 33069:3306 mysql:8.4
export GOLINQ_PG='postgres://postgres:pg@localhost:54329/golinq?sslmode=disable'
export GOLINQ_MYSQL='root:pw@tcp(localhost:33069)/golinq?parseTime=true'
golinq test ./...
```

Without `GOLINQ_PG` or `GOLINQ_MYSQL`, the tests for that database are skipped.
The SQL tests need no database.

## What you need

Go 1.27 or newer, because queries use generic methods like `db.Source[User]()` and `q.Select(...)`.

## What works

- `Where`, `OrderBy`, `ThenBy` (also descending), `Skip`, `Take`, `ToList`, `First`, `Count`
- `Exists(ctx)` and `CountRows(ctx)` on a query, and `SumOf`, `MinOf` and `MaxOf` with a selector
- `Select` into a struct literal with keyed fields, or into a single value
- Comparisons, `&&`, `||`, `!`, arithmetic and string `+`. Dividing integers drops the fraction on both databases, like Go does
- `strings.Contains`, `HasPrefix`, `HasSuffix`, `ToLower`, `ToUpper`
- `slices.Contains(ids, u.ID)` becomes `IN (...)` with one argument per element. An empty slice matches nothing
- `x == nil` becomes `IS NULL`, also when a captured pointer is nil at run time
- Anything in the lambda that doesn't use its parameter is evaluated by Go and sent as a query argument. That covers captured variables, function calls and `time.Now()`
- Mapping follows the conventions of EF Core, then annotations, then configuration types. See "Mapping"
- `strings.Contains`, `HasPrefix` and `HasSuffix` match `%` and `_` in captured text literally
- Databases plug in through the `linq.Dialect` interface. `dialect/postgres` and `dialect/mysql` exist

## Mapping

The mapping says which table and columns a struct uses, and which fields are keys. It has three layers,
and a later one wins over an earlier one: the conventions, the annotations on the struct, and configuration types.

**Conventions.** They are the ones of EF Core.

- The table is the snake_case type name plus "s", and a column is the snake_case field name.
- The key is a field named `ID` or `<Type>ID`, in any letter case.
- A `ManyToOne` field has its foreign key in the same struct. It is named after the field and the key of the
  other type, or after the other type and its key. `Order.User` finds `UserID`, and `Order.Owner` finds `OwnerID`.
- A `OneToMany` field has its foreign key in the other struct. The `ManyToOne` field there that points back
  names it. Without one, the key is named after the owner and its key.

**Annotations.**

```go
type Author struct {
	Code  int                  `db:"code,key"`     // the key, if it isn't called ID
	Name  string               `db:"full_name"`    // another column
	Books linq.OneToMany[Book] `fk:"WrittenBy"`    // the foreign key, a field of Book
	Draft string               `db:"-"`            // not mapped
}

func (Author) TableName() string { return "writers" }
func (Stock) Keyless() {}       // a struct without a key, for example with a composite key
```

**Configuration types.** Put the mapping of a struct in a type of its own and apply it at startup:

```go
type AuthorConfiguration struct{}

func (AuthorConfiguration) Configure(builder *linq.EntityBuilder[Author]) {
	builder.ToTable("writers")
	builder.HasKey(func(a Author) any { return a.Code })
	builder.Property(func(a Author) any { return a.FullName }).HasColumn("name")
	builder.Ignore(func(a Author) any { return a.Draft })
	builder.HasMany(func(a Author) linq.OneToMany[Book] { return a.Books }).
		HasForeignKey(func(b Book) any { return b.WrittenBy })
}

err := db.Apply(AuthorConfiguration{})
```

`EntityBuilder` also has `HasNoKey` and `HasOne(...).HasForeignKey(...)` for a `ManyToOne` field.
The functions only name fields, and the precompiler reads them, so a renamed field breaks the build.
A configuration wins over a tag, and a tag wins over a convention.

**Mistakes fail loudly.** If the mapping can't work something out, it says so and doesn't guess.
That covers a struct without a key, a field whose type can't be a column, two fields with one column,
a foreign key that doesn't exist, and a `OneToMany` that has two `ManyToOne` fields pointing back.
The first query of a type returns the error, and it lists every problem. To find them at startup,
apply the configurations and then validate the types you use:

```go
if err := db.Validate(linq.EntityOf[User](), linq.EntityOf[Order]()); err != nil {
	log.Fatal(err)
}
```

The `golinq` command can't do this check, because a configuration type runs when the program starts.

## Distinct

`Select(...).Distinct()` drops the rows that repeat and becomes `SELECT DISTINCT`.
Note that Postgres only accepts a sort by something that is selected.

## Reusing a condition

A plain function in a variable can't carry its SQL, so keep a condition in a `linq.Predicate`:

```go
minAge := 18
adult := linq.NewPredicate(func(u User) bool { return u.Age >= minAge })

adults := db.Source[User]().Where(adult)
adultsWithEmail := db.Source[User]().Where(adult).Where(hasEmail)
```

`NewPredicate` takes a function literal like `Where` does. A predicate can come out of a function,
like `func olderThan(minimum int) linq.Predicate[User]`.
Several `Where` calls mean AND.
Combine predicates with `adult.And(hasEmail)`, `adult.Or(hasEmail)` and `adult.Not()`.
Each one keeps its own captured values.
A predicate also works in the `Where` of a subquery, like `db.Source[Order]().Where(bigOrder)`.
The subquery is the rows the predicate then reads.

A predicate reads the variables it captured when a query takes it, not when you create it.
If you change `minAge` after the first query, the next query uses the new value.

## Joins

`linq.Join` combines the rows of two queries that have the same key, like an `INNER JOIN`.
The result is a query of `linq.Pair` rows. `Left` is the row of the first query and `Right` is the row of
the second, so every later function takes one parameter:

```go
type userOrder = linq.Pair[User, Order]

rows, err := linq.Join(db.Source[User](), db.Source[Order](),
	func(u User) int { return u.ID },
	func(o Order) int { return o.UserID },
).
	Where(func(p userOrder) bool { return p.Right.Total > 60 && p.Left.Age >= 18 }).
	OrderBy(func(p userOrder) any { return p.Right.Total }).
	Select(func(p userOrder) UserOrder { return UserOrder{Name: p.Left.Name, Total: p.Right.Total} }).
	ToList(ctx)
```

Join is a function and not a method, because Go can't give `Query[T]` a method that returns `Query[Pair[T, U]]`.
A type alias like `userOrder` keeps the lambdas short.
You can't list the rows of a join as they are. Pick the columns with `Select`.

To join a third query, pass the joined query to `linq.Join` again. The pairs nest, so the third table is `p.Right`
and the first two are `p.Left.Left` and `p.Left.Right`. The key of the third table can read the earlier tables:

```go
linq.Join(joinedUsersAndOrders, db.Source[OrderLine](),
	func(p userOrder) int { return p.Right.ID },
	func(l OrderLine) int { return l.OrderID },
)
```

`linq.LeftJoin` keeps the rows that have no match. `Right` is then a pointer, and it is nil where nothing matched.
Test that with `p.Right == nil`. Read a column that may be NULL with `&p.Right.Total`, which is a `*int`:

```go
rows, err := linq.LeftJoin(db.Source[User](), db.Source[Order](),
	func(u User) int { return u.ID },
	func(o Order) int { return o.UserID },
).
	Select(func(p linq.Pair[User, *Order]) UserMaybeOrder {
		return UserMaybeOrder{Name: p.Left.Name, Total: &p.Right.Total}
	}).
	ToList(ctx)
```

A key can have more than one part. Return a struct literal with keyed fields from both key functions.
The fields are matched by name, so their order doesn't matter:

```go
func(s Stock) stockKey { return stockKey{Warehouse: s.Warehouse, Sku: s.Sku} },
func(p Price) stockKey { return stockKey{Sku: p.Sku, Warehouse: p.Warehouse} },
```

You can filter each query before the join, like `db.Source[Order]().Where(...)`.
Only `Where` is allowed there, because order and paging of one side can't be written correctly
next to the join. Put them after it. For a left join, the conditions go into the `ON` clause,
so they decide what matches and don't remove users.

## Navigation properties

A navigation property is a field that points to other rows. It is not a column.

### OneToMany

A `linq.OneToMany` field says which rows of another table belong to this one:

```go
type User struct {
	ID     int
	Orders linq.OneToMany[Order]
}
```

The field is not a column. Inside a lambda you can ask about the rows behind it:

```go
db.Source[User]().Where(func(u User) bool {
	return u.Orders.Where(func(o Order) bool { return o.Total > 60 }).Count() > 1
})
```

`OneToMany` has `Where`, `Any`, `Count`, `Sum`, `Min` and `Max`. The precompiler turns the call into the same
subquery you would write with `db.Source[Order]()`, and adds the condition that ties the orders to the user.

That condition compares a foreign key field of `Order` with the key of the user. The mapping decides which
fields they are, see "Mapping".

### ManyToOne

A `linq.ManyToOne` field points to the one row that this row belongs to:

```go
type Order struct {
	ID     int
	UserID int
	Total  int
	User   linq.ManyToOne[User]
}
```

In a lambda, `Row` is the row it points to. A Go wrapper type can't show the fields of `User`, so you read them through `Row`:

```go
db.Source[Order]().
	Where(func(o Order) bool { return o.User.Row.Age >= 18 }).
	Select(func(o Order) UserOrder { return UserOrder{Name: o.User.Row.Name, Total: o.Total} })
```

The query gets a `LEFT JOIN` to `users`, so an order whose user is missing stays in the result.
Every use of the same field shares one join, and a `Row` can lead on to the next reference,
like `line.Order.Row.User.Row.Name`.

The mapping decides which field of `Order` holds the key of the user, see "Mapping".
A `ManyToOne` field and a `OneToMany` field work together, like `o.User.Row.Orders.Count()`.

You can't follow a `ManyToOne` field from the rows of a subquery or from the keys and conditions of a join.
That gives an error. Join the table yourself there.

## Include

A navigation property is empty until you load it. `Include` loads it together with the rows:

```go
users, err := db.Source[User]().
	Include(func(u User) any { return u.Orders }).
	ToList(ctx)
// users[0].Orders.Rows are the orders of the first user.

orders, err := db.Source[Order]().
	Include(func(o Order) any { return o.User }).
	ToList(ctx)
// orders[0].User.Row is the user of the first order.
```

A second query loads the related rows, with one `IN` list of the keys that the first query found.
That keeps the rows from multiplying, which a join would do. The two reads don't run in a transaction.
`Rows` is empty but not nil for an owner without related rows, so you can tell it was loaded.
`Row` stays nil if nothing matched. Call `Include` again to load more fields.
The related rows come in the order of their `ID`.

`ThenInclude` loads a field of the rows that the call before it loaded. Say which type those rows have,
so the compiler can check the field:

```go
users, err := db.Source[User]().
	Include(func(u User) any { return u.Orders }).
	ThenInclude(func(o Order) any { return o.Lines }).
	ToList(ctx)
// users[0].Orders.Rows[0].Lines.Rows are the lines of the first order of the first user.
```

Go can't work out the row type inside a `OneToMany` from the lambda, so it can't be inferred.
If the type isn't the one that the call before loads, `ToList` returns an error.
Each `ThenInclude` goes one level deeper than the one before it. To load a second field of the same level,
repeat the `Include`, like `Include(u.Orders).ThenInclude(o.User)`. Includes of the same field are one load.
Both kinds of field work in a chain.

`Include` works with `ToList` and `First` on a query of entities. After `Select` or `Join` it gives an error,
because there is no entity to fill. Read a column of a reference there, like `o.User.Row.Name`.

## Subqueries

Inside a lambda, `db.Source[T]()` starts a subquery over the table of `T`. It is the same
method that starts a top-level query. The subquery can read the row of the query around it:

```go
usersWithBigOrders := db.Source[User]().
	Where(func(u User) bool {
		return db.Source[Order]().
			Where(func(o Order) bool { return o.UserID == u.ID }).
			Where(func(o Order) bool { return o.Total > 60 }).
			Any()
	})
```

These work in a `Where`, an `OrderBy` and a `Select`:

- `rows.Any()` becomes `EXISTS (SELECT 1 ...)`
- `rows.Count()`, `rows.Sum(selector)`, `rows.Min(selector)` and `rows.Max(selector)` become scalar subselects
- `rows.Select(selector).Contains(value)` becomes `value IN (SELECT ...)`

These methods only exist for the compiler's type check. Calling them outside a precompiled lambda panics.
At the top level the same names would have to run the query, so the methods that do have other names:
`Exists(ctx)`, `CountRows(ctx)`, `SumOf(ctx, selector)`, `MinOf` and `MaxOf`.
Every table in the SQL gets an alias like `t0`, and every column is qualified with it.

## Migrations

A migration changes the schema from one version to the next. golinq writes them for you, from the
difference between your model and the model of the last migration.

First, write a function that tells golinq your model. It registers the entities and applies the configuration types:

```go
func ConfigureModel(db *linq.DB) error {
	db.Entity[Order]() // Customer and OrderItem follow from the navigation properties
	return db.Apply(CustomerConfiguration{})
}
```

Then run these commands in your module:

```sh
golinq migrations add create_shop
golinq database update --provider postgres --connection "$CONNECTION"
```

`migrations add` finds `ConfigureModel` by itself. If it is in more than one package, name one with `--model`.
It writes two files to `migrations/`, or to the directory of `--dir`: a Go file with the steps up and down,
and a snapshot of the model, which the next `add` compares against. If the model hasn't changed, it writes nothing.

`database update` applies every migration that is missing. Name a migration by its ID or its name to go
there, which reverts the later ones if the database is ahead. `database update 0` reverts them all.
The connection can also come from `GOLINQ_PROVIDER` and `GOLINQ_CONNECTION`.
The tool imports `pgx` for Postgres and `go-sql-driver/mysql` for MySQL, so your module needs the one you use.
For another driver, name its package with `--driver-import` and its name with `--driver`.

Other commands: `golinq migrations list` (add a connection to see which are applied) and
`golinq migrations remove`, which deletes the last migration. Revert it with `database update` first if a database has it.

A generated migration is plain Go that you can edit. It uses types that work on both databases:

```go
m.CreateTable("customers", func(t *migrate.TableBuilder) {
	t.Column("id", migrate.Int).Identity()
	t.Column("email", migrate.String).MaxLength(200)
	t.Column("phone", migrate.String).Null()
	t.PrimaryKey("id")
})
m.CreateIndex("ix_customers_email", "customers", "email").Unique()
m.Sql("UPDATE customers SET name = lower(name)")
```

The types are `Bool`, `SmallInt`, `Int`, `BigInt`, `Float`, `Double`, `String`, `Bytes` and `Time`.
Use `.ColumnType("numeric(12,2)")` for a column that needs a type of one database.
Columns are `NOT NULL` unless you add `.Null()`. A pointer or a `sql.Null*` field makes a nullable column.

What the model can say about columns:

- `max:"n"` or `HasMaxLength(n)` limits a string column
- `coltype:"..."` or `HasColumnType("...")` names the SQL type
- `db:"code,key,noidentity"` or `ValueGeneratedNever()` turns off the generated numbers of an integer key
- `HasIndex(...).IsUnique()` adds an index. Foreign keys and an index on each of them come from the navigation properties

A program can also bring its own database up to date. Import the migrations package for its effect, then call `db.Migrate(ctx)`.

Things to know:

- Postgres runs each migration in a transaction. MySQL commits every DDL statement on its own, so a migration that fails halfway leaves its first statements in place
- A lock keeps two programs from applying the same migration at the same time
- The database remembers what it applied in the table `__golinq_migrations`. If it has a migration your program doesn't know, `update` refuses to run
- A renamed field looks like a dropped column and a new one. The generated file says so in a comment, so you can change it to `RenameColumn` before the data is lost
- Changing a primary key is refused. Write that migration by hand
- Two structs that map to one table are an error

## Grouping

`GroupBy` puts the rows with the same key in a group. `Where` after it filters the groups, and `Select` reads them:

```go
totals, err := db.Source[Order]().
	GroupBy(func(o Order) int { return o.UserID }).
	Where(func(g linq.Group[int, Order]) bool { return g.Count() > 1 }).
	Select(func(g linq.Group[int, Order]) UserTotals {
		return UserTotals{
			UserID:  g.Key,
			Orders:  g.Count(),
			Total:   g.Sum(func(o Order) int { return o.Total }),
			Average: g.Avg(func(o Order) int { return o.Total }),
		}
	}).
	ToList(ctx)
```

This runs `GROUP BY user_id HAVING COUNT(*) > ?`. A group has `Key`, `Count()`, `Sum`, `Avg`, `Min` and `Max`.
To group by more than one column, return a struct literal with keyed fields and read one field of it, like `g.Key.UserID`.

Note that the numbers in a key, like the `40` in `o.Total % 40`, go into the SQL text and not into the arguments. The database needs the key in the column list and in `GROUP BY` to be the same expression.
A key can't hold text, dates or other values besides columns. Group by a column and do the calculation in `Select`.

After `GroupBy` you can sort and page the groups. Their functions read the group like `Where` does:

```go
top, err := db.Source[Order]().
	GroupBy(func(o Order) int { return o.UserID }).
	OrderByDescending(func(g linq.Group[int, Order]) any { return g.Sum(func(o Order) int { return o.Total }) }).
	Take(3).
	Select(func(g linq.Group[int, Order]) int { return g.Key }).
	ToList(ctx)
```

`OrderBy`, `Skip` and `Take` before `GroupBy` are refused, because they would mean the rows and not the groups.

`AvgOf(ctx, selector)` is the average of a whole query, as a `float64`. In a subquery it is `.Avg(selector)`.

## Layout

- `linq` is the runtime: expression tree, query, mapping and the `Dialect` interface. It knows no database.
- `dialect/postgres` and `dialect/mysql` write the SQL that differs: quoting, placeholders, string concatenation and paging.
- `migrate` holds the schema snapshot, the diff, the migration builder and the migrator. `migrate/runner` is the small program that `golinq` runs inside your module.
- `internal/precompile` translates the lambdas and writes the overlay. `cmd/golinq` is the command line, built on urfave/cli.

## What doesn't

- Migrations for views, check constraints and seed data. Write those with `m.Sql`
- Reusing sort keys or `Select` functions
- Nested fields outside of joins, `Where` after `Select`
- `OrderBy`, `Skip` and `Take` inside a subquery. A subquery supports `Where` and `Select`
- Lambdas with more than one statement
- `Contains`, `HasPrefix` and `HasSuffix` can't escape wildcards when the searched text is a column
- `golinq` analyses `./...` of the current directory, whatever package you pass to `go`

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for the dev shell, the checks and the commit format.

## License

AGPL-3.0-or-later. See [LICENSE](LICENSE).
