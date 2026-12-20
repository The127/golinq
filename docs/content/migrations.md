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
- `index:"name"` puts a field in an index, and `HasIndex(...)` does it in a configuration. See [Indexes](#indexes). Foreign keys and an index on each of them come from the navigation properties

A program can also bring its own database up to date. Import the migrations package for its effect, then call `db.Migrate(ctx)`.

Things to know:

- Postgres runs each migration in a transaction. MySQL commits every DDL statement on its own, so a migration that fails halfway leaves its first statements in place
- A lock keeps two programs from applying the same migration at the same time
- The database remembers what it applied in the table `__golinq_migrations`. If it has a migration your program doesn't know, `update` refuses to run
- A renamed field looks like a dropped column and a new one. The generated file says so in a comment, so you can change it to `RenameColumn` before the data is lost
- Changing a primary key is refused. Write that migration by hand
- Two structs that map to one table are an error

## Indexes

Mark a field with `index`. Fields that share a name make one index, in the order of the fields. Without a name, each field gets an index of its own.

```go
type Post struct {
	ID      int
	Title   string    `index:"ix_posts_search,unique"`
	Created time.Time `index:"ix_posts_search,desc"`
	Slug    string    `index:",method=hash"`
}
```

The options are `unique`, `desc` for the column, `method=...` and `ops=...` for the operator class of the column. For more, use a configuration. It reads like EF Core's:

```go
builder.HasIndex(func(p Post) any { return p.Title }).
	HasDatabaseName("ix_posts_title").
	IsUnique().
	HasMethod("btree").
	HasOperators("text_pattern_ops").
	IncludeProperties(func(p Post) any { return p.Author }).
	HasFilter("deleted_at IS NULL").
	AreNullsDistinct(false)

builder.HasIndex(func(p Post) any { return postByAuthorAndDate{Author: p.Author, Created: p.Created} }).
	IsDescending(false, true)
```

`IsDescending` and `HasOperators` take one value for each field, in order. Write `""` for a field without an operator class.

Not every database can do all of it. A migration with an option that its database can't do fails with an error, and doesn't leave the option out.

| Option | PostgreSQL | MySQL |
| --- | --- | --- |
| `HasMethod` | `btree`, `hash`, `gin`, `gist`, `spgist`, `brin` | `btree`, `hash`, `fulltext`, `spatial` |
| `IsDescending` | yes | yes (8.0 and later) |
| `HasOperators` | yes | no |
| `IncludeProperties` | yes | no |
| `HasFilter` | yes | no |
| `AreNullsDistinct(false)` | yes (15 and later) | no |

A `gin` index on text needs an extension like `pg_trgm`, and its operator class, like `gin_trgm_ops`. Create the extension with `m.Sql` in a migration first.

An index with a filter, or with a method other than `btree` and `hash`, doesn't count as the index of a foreign key. golinq adds a plain one next to it.

A change to an option drops the index and creates it again. golinq doesn't know indexes on expressions, like `lower(email)`. Create them with `m.Sql("CREATE INDEX ...")`. The snapshot doesn't see them.

## Naming constraints

The name of an index is `ix_<table>_<columns>` unless you name it with `HasDatabaseName` or the `index` tag. The name of a foreign key is `fk_<table>_<column>_<referenced table>`. A [naming strategy](mapping.md#naming) can change both.

Name one foreign key on either side of the relation, with a tag or in a configuration:

```go
type Team struct {
	ID      int
	Members linq.OneToMany[Member] `constraint:"fk_members_in_team"`
}

builder.HasOne(func(m Member) linq.ManyToOne[Team] { return m.Team }).HasConstraintName("fk_member_of_team")
```

If you name it on both sides with different names, the model is invalid and the snapshot says so.

Name a primary key with `builder.HasPrimaryKeyName("pk_teams")`, or let the strategy do it with `Naming{NamePrimaryKeys: true}`. MySQL accepts the name and calls every primary key `PRIMARY`. A migration can't rename a primary key. If the name of one changes, `migrations add` refuses, and you write that migration by hand, because databases do it differently.

## Check constraints

A check constraint makes the database refuse a row that breaks a rule. Write the rule in a configuration, like the condition of `Where`:

```go
func (UserConfiguration) Configure(builder *linq.EntityBuilder[User]) {
	oldest := 150

	builder.HasCheckConstraint("ck_users_age", func(u User) bool { return u.Age >= 0 && u.Age < oldest })
}
```

The name is required. The function reads the fields of one row and nothing else, so no subqueries and no other tables. The values that it captures, like `oldest`, are written into the SQL, so they have to be a string, a bool or a number.

For SQL that the function can't say, write it as text. Put a column in double braces, like `{{age}}`, so each database gets its own quotes:

```go
builder.HasCheckConstraintSQL("ck_users_name", "length({{name}}) > 1")
```

The generated migration has `m.AddCheck("ck_users_age", "users", "(({{age}} >= 0) AND ({{age}} < 150))")` and `m.DropCheck(...)`. You can write them by hand too. A change of the rule drops the constraint and adds it again. A new rule fails if rows that exist already break it, so fix those rows in the migration first with `m.Sql`.

MySQL checks constraints from version 8.0.16. Before that, it accepts them and does nothing.

To get your own error when a row breaks a check, see [database errors](errors.md).

