// Package linqpq has the functions that only PostgreSQL has, for use in the
// lambdas of a query:
//
//	db.Source[User]().Where(func(u User) bool { return linqpq.ILike(u.Name, "a%") })
//
// Like the methods of package linq that only make sense in a lambda, the
// precompiler turns these calls into SQL, and they panic if they run. A query that
// uses one of them only works with the postgres dialect. With another dialect,
// the query returns an error that names the function.
package linqpq

// GolinqSQLFunctions tells the precompiler that the functions of this package
// are SQL. The name is the one that the dialect knows them by.
const GolinqSQLFunctions = "linqpq"

const outsideLambda = "linqpq: this function only works inside a lambda that the golinq command precompiled"

// ILike is like linq.Like, but ignores the case. The pattern has the same
// wildcards: % for any text and _ for one character. Escape one with !, or
// escape a text with linq.EscapeLike.
func ILike(_, _ string) bool { panic(outsideLambda) }
