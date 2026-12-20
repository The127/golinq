# Loading related rows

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

`Rows` holds pointers, and `Row` is a pointer. On a query from `db.Source` they point to copies. On a query from `session.Source` they are the pointers that the session tracks, so a change to `user.Orders.Rows[0]` is saved by `SaveChanges`, and `session.Source[Order]().Find(ctx, id)` returns the same pointer. If the session tracked a row already, `Include` uses it and keeps the changes you made to it.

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
