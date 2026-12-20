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

## Annotations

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

A field with the tag `db:",version"` is the version of the row. A [session](sessions.md) uses it to notice that someone else changed the row.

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
