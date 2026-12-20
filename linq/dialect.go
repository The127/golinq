package linq

// Dialect holds everything that differs between databases. Implementations
// live in their own packages, like dialect/postgres, so this package knows no database.
type Dialect interface {
	QuoteIdentifier(name string) string
	// Placeholder returns the marker for the nth argument, counting from 1.
	// Arguments are always rendered in the order they appear in the SQL text,
	// so positional markers like "?" work too.
	Placeholder(position int) string
	// Concat joins two SQL expressions that hold strings.
	Concat(left, right string) string
	// IntegerDivide divides two integer expressions and drops the fraction, as Go does.
	IntegerDivide(left, right string) string
	// Paging returns the clause that limits the rows, or "" if both are nil.
	Paging(take, skip *int) string
}
