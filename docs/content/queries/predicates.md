# Reusing a condition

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
