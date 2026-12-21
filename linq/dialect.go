package linq

// FunctionDialect is a dialect with functions that other databases don't have,
// like linqpq.ILike for PostgreSQL. The arguments are SQL that is rendered already.
type FunctionDialect interface {
	// RenderFunction writes the SQL of a function of the package, or returns false
	// if the dialect doesn't have it.
	RenderFunction(pkg, name string, arguments []string) (sql string, known bool)
}

// JSONPathElement is one step of the path into a JSON document: a key of an
// object or an index of an array.
type JSONPathElement struct {
	Key     string
	Index   int
	IsIndex bool
}

// JSONDialect is a dialect that can read inside JSON columns.
type JSONDialect interface {
	// JSONValue writes the SQL that reads the value at the path of a JSON column.
	// bind turns a value into a query argument and returns its placeholder.
	JSONValue(column string, path []JSONPathElement, leaf JSONLeaf, bind func(value any) string) string
}

// JSONContainsDialect is a dialect that can test whether a JSON column holds a document.
type JSONContainsDialect interface {
	// JSONContains writes the SQL that is true if the JSON column contains the
	// document. The candidate is a placeholder for the text of the document.
	JSONContains(column, candidate string) string
}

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
