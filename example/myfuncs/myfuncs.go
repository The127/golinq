// Package myfuncs is an example of a package with SQL functions of your own.
// Its constant tells the precompiler to translate the calls in a lambda, and
// linq.WithFunction gives the SQL of each. See docs/content/queries/functions.md.
package myfuncs

// GolinqSQLFunctions marks the package. The name is the one that WithFunction uses.
const GolinqSQLFunctions = "myfuncs"

// Reverse is the text backwards. It is SQL only, so it panics outside a lambda.
func Reverse(_ string) string {
	panic("myfuncs: this function only works inside a lambda that the golinq command precompiled")
}
