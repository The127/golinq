# Mapping

The mapping says which table and columns a struct uses, and which fields are keys. It has three layers,
and a later one wins over an earlier one: the conventions, the annotations on the struct, and configuration types.

## Conventions

They are the ones of EF Core.

- The table is the snake_case type name plus "s", and a column is the snake_case field name.
- The key is a field named `ID` or `<Type>ID`, in any letter case.
- A `ManyToOne` field has its foreign key in the same struct. It is named after the field and the key of the
  other type, or after the other type and its key. `Order.User` finds `UserID`, and `Order.Owner` finds `OwnerID`.
- A `OneToMany` field has its foreign key in the other struct. The `ManyToOne` field there that points back
  names it. Without one, the key is named after the owner and its key.

A naming strategy changes how the first rule writes names, see [Naming](#naming).

## Annotations

```go
type Author struct {
	Code  int                  `db:"code,key"`     // the key, if it isn't called ID
	Name  string               `db:"full_name"`    // another column
	Books linq.OneToMany[Book] `fk:"WrittenBy" constraint:"fk_books_author"` // the foreign key, a field of Book, and its constraint name
	Draft string               `db:"-"`            // not mapped
}

func (Author) TableName() string { return "writers" }
func (Stock) Keyless() {}       // a struct without a key, for example with a composite key
```

A field with the tag `db:",version"` is the version of the row. A [session](sessions.md) uses it to notice that someone else changed the row. On PostgreSQL, the tag `db:",xmin"` uses the row's own `xmin` instead, with no column.

## JSON columns

A struct, a map or a slice can't be a column. To store it as JSON in one column, add the tag `db:",json"`, or call `IsJSON()` on the property:

```go
type Settings struct {
	Theme string
	Sizes map[string]int
}

type Profile struct {
	ID       int
	Settings Settings  `db:",json"`
	Tags     []string  `db:",json"`
	Extra    *Settings `db:",json"` // a nil pointer is a NULL
}
```

`encoding/json` reads and writes the value, so its tags work (`json:"theme"`). Migrations make the column `jsonb` on PostgreSQL and `json` on MySQL. For another type, like `json` on PostgreSQL, name it with `HasColumnType`.

A [session](sessions.md) notices a change inside the value, like `profile.Settings.Sizes["font"] = 20`, and writes the column. It compares the JSON text, so a change that doesn't alter it writes nothing.

A new column that can't be NULL needs a default that you write, because PostgreSQL and MySQL don't write an empty JSON value the same way. A JSON column can't have a plain default on MySQL, only an expression like `(JSON_OBJECT())`.

To read inside the JSON in a query, see [JSON in queries](queries/json.md).

## hstore columns

On PostgreSQL, a field of type `linq.Hstore` is an `hstore` column, a set of text keys with text values. It is a `map[string]string`, and it needs no tag:

```go
type Crate struct {
	ID     int
	Labels linq.Hstore
	Note   linq.Hstore // a nil map is a NULL
}
```

First, create the extension in a migration, because the migrations that golinq writes don't: `m.Sql("CREATE EXTENSION IF NOT EXISTS hstore")`. Then add the column. Note that the extension has to come before the first migration that uses the column.

A [session](sessions.md) notices a change inside the map, like `crate.Labels["env"] = "test"`, and writes the column. Reading a row that has a NULL value inside the hstore returns an error, because a `map[string]string` can't hold it.

To ask the hstore in a query, see [functions of one database](queries/functions.md).

## Query filters

A query filter is a condition that every query on an entity gets. The usual use is a soft delete or a tenant:

```go
func (UserConfiguration) Configure(builder *linq.EntityBuilder[User]) {
	builder.HasQueryFilter(func(u User) bool { return !u.Deleted })
}
```

After that, `db.Source[User]()` only returns users that aren't deleted. The filter also applies to:

- a [session's](sessions.md) `Source` and `Find`
- the rows that `Include` loads
- the tables of a `Join`, in its `ON` clause
- a subquery in a lambda, like `a.Orders.Any()`
- a `ManyToOne` field that a lambda follows, like `o.User.Row.Name`. The filter goes into the `ON` of the join, so a user that the filter hides reads as absent, and the order that points to it stays

To see every row, call `IgnoreQueryFilters()` on the query. It also leaves out the filters of the tables the query joins and includes. A subquery in a lambda keeps its filter, so that a deleted row stays out of a condition. To see them there, call `IgnoreQueryFilters()` in the subquery, like `db.Source[Article]().IgnoreQueryFilters().Where(...).Any()` or `j.Articles.IgnoreQueryFilters().Any()`.

Note these limits:

- `IgnoreQueryFilters` on the outer query doesn't reach a subquery in a lambda. Call it in the subquery too.
- A value that the function captures is read once, when you configure the entity. A tenant that changes per request needs a `Where` on the query instead.
- `SaveChanges` doesn't use the filter. A session that tracks a deleted row can still update it.
- Deleting a row doesn't set the flag. To soft delete, set `Deleted` and save.

## Alternate keys

An alternate key is a field, or a group of fields, that no two rows share, besides the key. A relationship can point to it, so a foreign key holds a code or an email and not the number of the row:

```go
type Region struct {
	ID     int
	Code   string                `altkey:""`
	Stores linq.OneToMany[Store] `fk:"RegionCode" principal:"Code"`
}

type Store struct {
	ID         int
	RegionCode string
	Region     linq.ManyToOne[Region] `fk:"RegionCode" principal:"Code"`
}
```

The tag `altkey:""` makes `Code` an alternate key. Fields that share a name, like `altkey:"name_year"`, make one key of several fields. In a configuration type, call `builder.HasAlternateKey(func(r Region) any { return r.Code })`, with a struct literal for several fields. `WithError` names the error of a duplicate, like it does for an [index](migrations.md#indexes).

The tag `principal:"Code"`, or `HasPrincipalKey` on `HasMany` and `HasOne`, says that the foreign key points to `Code` and not to `ID`. It has to be the key or an alternate key of one field. Then migrations make the foreign key refer to `code`, and `Include`, a [navigation](navigation.md) in a lambda and a [session](sessions.md) match rows on `code`.

Migrations create the alternate key as a unique index named `ak_regions_code`, because both databases accept an index as the target of a foreign key.

Note that the foreign key is still found by name from the key. With a principal key, name it with the tag `fk` or `HasForeignKey`.

## Foreign keys without a navigation property

If a struct only has the field with the key, golinq doesn't know that it is a foreign key. Declare it in a [configuration type](#configuration-types):

```go
type Book struct {
	ID       int
	AuthorID int
}

type BookConfiguration struct{}

func (BookConfiguration) Configure(builder *linq.EntityBuilder[Book]) {
	builder.HasForeignKey[Author](func(b Book) any { return b.AuthorID })
}
```

Migrations then create the constraint and its index, and a [session](sessions.md#the-order-of-the-changes) writes the rows in the order that the foreign key needs. `HasPrincipalKey`, `HasConstraintName` and `WithError` work like they do on `HasOne`.

Note that `Author` joins the model too, so migrations create its table.

## Configuration types

Put the mapping of a struct in a type of its own and apply it at startup:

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

## Mistakes fail loudly

If the mapping can't work something out, it says so and doesn't guess.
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

## Naming

By default a table is the snake_case type name plus "s", like `order_lines`, and a column is the snake_case field name, like `created_at`. Pass a naming strategy to `Open` to change that:

```go
db := linq.Open(conn, dialect, linq.WithNamingStrategy(linq.Naming{
	Case:        linq.PascalCase,
	Singular:    true,
	TablePrefix: "app_",
}))
// OrderLine is the table app_OrderLine, and CreatedAt is the column CreatedAt.
```

The cases are `SnakeCase`, `PascalCase`, `CamelCase`, `LowerCase` and `UpperSnakeCase`. `Singular` leaves out the "s" of the table name. `TablePrefix` goes in front of every table name.

Naming also chooses the names of constraints and indexes that migrations make. `Naming` writes `fk_books_written_by_authors` for a foreign key and `ix_books_written_by` for an index, and capital letters (`FK_`, `IX_`, `PK_`) if the case is `PascalCase` or `UpperSnakeCase`. It leaves primary keys to the database, like `authors_pkey` in PostgreSQL. Set `NamePrimaryKeys: true` to name them `pk_authors`.

To name them your own way, add three methods to your strategy: `PrimaryKeyName(table)`, `ForeignKeyName(table, columns, referencedTable)` and `IndexName(table, columns)`. That is the `linq.ConstraintNamer` interface. Return `""` from `PrimaryKeyName` to let the database name it.

A name that you give wins over the strategy: a `TableName` method, a `db:"..."` tag and `HasColumn`. For constraints, see [Naming constraints](migrations.md#naming-constraints). The names of the indexes and foreign keys that [migrations](migrations.md) make are built from the table and column names, so they follow the strategy.

For other rules, write a type with two methods and pass it in the same way:

```go
type Shouting struct{}

func (Shouting) TableName(typeName string) string   { return "T_" + strings.ToUpper(typeName) }
func (Shouting) ColumnName(fieldName string) string { return "C_" + strings.ToUpper(fieldName) }
```

Note that golinq quotes every name. A name with capital letters is a different name than the lower case one in PostgreSQL, so write it in quotes in your own SQL too. `ConfigureModel` of your [migrations](migrations.md), which the golinq command calls on a database of its own, can't pass an option to `Open`. Call `db.UseNamingStrategy(linq.Naming{...})` first in it instead. It returns an error once a struct is mapped. Choose the strategy before the first query and before the first migration. A new strategy renames every table and column, and the next migration drops and creates them.
