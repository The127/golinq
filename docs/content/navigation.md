# Navigation properties

A navigation property is a field that points to other rows. It is not a column.

## OneToMany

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
fields they are, see [Mapping](mapping.md).

## ManyToOne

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

The mapping decides which field of `Order` holds the key of the user, see [Mapping](mapping.md).
A `ManyToOne` field and a `OneToMany` field work together, like `o.User.Row.Orders.Count()`.

You can't follow a `ManyToOne` field from the rows of a subquery or from the keys and conditions of a join.
That gives an error. Join the table yourself there.
