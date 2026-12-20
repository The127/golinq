# Migrations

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

The types are `Bool`, `SmallInt`, `Int`, `BigInt`, `Float`, `Double`, `String`, `Bytes`, `UUID` and `Time`.

A field whose type is an array of 16 bytes and has a `Scan` method, like `uuid.UUID` of `github.com/google/uuid`, is a `UUID`. It is a `uuid` column in Postgres and a `binary(16)` in MySQL. golinq sends and reads the 16 bytes itself on MySQL, so you use the same Go type on both. A `NOT NULL` UUID column that you add to a table with rows needs a `.Default(...)`, because the two databases don't write an empty UUID the same way.
Use `.ColumnType("numeric(12,2)")` for a column that needs a type of one database.
Columns are `NOT NULL` unless you add `.Null()`. A pointer or a `sql.Null*` field makes a nullable column.

What the model can say about columns:

- `max:"n"` or `HasMaxLength(n)` limits a string column
- `coltype:"..."` or `HasColumnType("...")` names the SQL type
- `default:"..."` or `HasDefaultValueSQL("...")` gives the column a default that is a SQL expression, like `default:"now()"`. `HasDefaultValue(value)` takes a string, a bool or a number instead, and writes the literal for you. MySQL wants an expression that is not a plain value in parentheses, like `default:"(uuid())"`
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
