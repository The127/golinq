# JSON in queries

A [JSON column](../mapping.md) can be read in a lambda like any other field:

```go
profiles, err := db.Source[Profile]().
	Where(func(p Profile) bool { return p.Settings.Theme == "dark" && p.Settings.Sizes["font"] > 10 }).
	OrderBy(func(p Profile) any { return p.Tags[0] }).
	ToList(ctx)
```

You can read a field of a struct, a key of a map and an element of a slice, in `Where`, `OrderBy`, `Select` and the other lambdas. The names are the ones `encoding/json` uses, so a `json:"theme"` tag changes the name in the query too. A key can be a constant or a variable, not a column.

PostgreSQL reads it with `jsonb_extract_path_text`, and MySQL with `JSON_EXTRACT`. Both get the path as an argument. A number or a bool is cast, so `> 10` compares numbers and not text. A value that isn't there is NULL.

## Contains

`linq.JSONContains` is true if a column holds a document. The document holds another if it has every key and value of the other, and every element of an array:

```go
withTag := db.Source[Profile]().Where(func(p Profile) bool { return linq.JSONContains(p.Tags, []string{"go"}) })
```

PostgreSQL writes `@>`, and MySQL writes `JSON_CONTAINS`.

## Only PostgreSQL

Package `linqpq` has two more functions. With MySQL, a query that uses one returns an error that names it.

```go
linqpq.JSONHasKey(p.Settings, "Theme")                       // the key is at the top of the document
linqpq.JSONPathExists(p.Settings, "$.Sizes.font ? (@ > 10)") // a JSON path matches
```

## Indexes

A query like `JSONContains` is fast with a GIN index. Use the index options of PostgreSQL:

```go
builder.HasIndex(func(p Profile) any { return p.Settings }).HasMethod("gin").HasOperators("jsonb_path_ops")
```

Note that an index on `p.Settings.Theme` isn't possible yet, because an index lists columns only.
