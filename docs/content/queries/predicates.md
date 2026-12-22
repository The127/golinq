# Reusing a condition, a sort key or a Select

## A function of your package

To use the same condition, sort key or `Select` in many queries, write it as a function of the package and pass its name:

```go
const adultAge = 18

func isAdult(u User) bool { return u.Age >= adultAge }
func byName(u User) any { return u.Name }
func summaryOf(u User) Summary { return Summary{Label: u.Name, Years: u.Age} }

summaries, err := db.Source[User]().Where(isAdult).OrderBy(byName).Select(summaryOf).ToList(ctx)
```

The precompiler reads the body of the function, so it has one `return`, like a function literal. It works for `Where`, `OrderBy`, `ThenBy`, `Select`, `GroupBy`, `SumOf` and the other methods that take a function. Note these limits:

- The function is in the same package as the query. For one from another package, use a `linq.Predicate`, see below.
- It is a function, not a variable that holds one, because a variable can be set to another function later.
- The function can use constants and variables of its package. golinq reads them when the query is built. If a local variable with the same name hides one of them where you call it, you get an error.
- Inside a subquery, write a function literal.

## A predicate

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
