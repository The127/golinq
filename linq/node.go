package linq

import "reflect"

// Node is one part of a translated lambda body. The precompiler writes these
// as Go source, and a Dialect turns them into SQL when the query runs.
type Node interface{ isNode() }

// Field reads a field of a row, by its Go field name. The mapping decides the
// column at run time, so custom mappings need no precompiler change.
//
// Source says which lambda parameter it reads. The parameter of the outermost
// lambda is source 0. Every subquery inside it gets a source of its own, so a
// subquery can read the rows of the query around it.
//
// Path names the fields to follow from the parameter to the row, before Name
// is read. After a join the parameter is a Pair, and the path is like
// ["Left", "Right"].
type Field struct {
	Source int
	Path   []string
	Name   string
}

// Const is a literal in the lambda. A nil Value means SQL NULL.
type Const struct{ Value any }

// Param is a value the lambda captured from the surrounding code. Index points
// into the slice that Expr.Args returns.
type Param struct{ Index int }

// Operator is an operation with two sides. The renderer and the dialect decide
// how a database writes it.
type Operator int

// The operators.
const (
	OpEqual Operator = iota + 1
	OpNotEqual
	OpLess
	OpLessOrEqual
	OpGreater
	OpGreaterOrEqual
	OpAnd
	OpOr
	OpAdd
	OpSubtract
	OpMultiply
	OpDivide
	OpModulo
	// OpConcat joins two strings. Databases disagree on how, so the dialect writes it.
	OpConcat
	// OpIntDivide divides integers and drops the fraction. The precompiler uses it
	// where both sides are integers, because MySQL's "/" would give a decimal.
	OpIntDivide
)

// Binary is an operator with two sides.
type Binary struct {
	Op    Operator
	Left  Node
	Right Node
}

// Not negates a condition.
type Not struct{ Operand Node }

// Function is one of the known functions of Go's strings package.
type Function int

// The functions.
const (
	FuncContains Function = iota + 1
	FuncHasPrefix
	FuncHasSuffix
	FuncToLower
	FuncToUpper
)

// Call applies a known function to its arguments.
type Call struct {
	Func Function
	Args []Node
}

// InList tests whether a value is one of the elements of a captured slice.
// List must be a Param. The slice can have any length, so the number of
// arguments is only known when the query runs.
type InList struct {
	Value Node
	List  Node
}

// SubqueryKind says what a subquery returns.
type SubqueryKind int

const (
	// SubAny is true if the subquery has rows.
	SubAny SubqueryKind = iota + 1
	// SubCount is the number of rows.
	SubCount
	// SubSum is the sum of the selected values.
	SubSum
	// SubAvg is the average of the selected values.
	SubAvg
	// SubMin is the smallest selected value.
	SubMin
	// SubMax is the largest selected value.
	SubMax
	// SubIn is true if Value is one of the Selector values of the rows.
	SubIn
)

// Subquery is a SELECT inside a lambda. Wheres and Selector read the rows of
// Entity as Source, and they can read the rows of the surrounding query too.
//
// Via names the OneToMany field that the subquery starts from, like u.Orders.
// Its Source and Path say which row has the field, and Name is the field. The
// subquery then only has the rows that belong to that row. It is empty for a
// subquery that starts with db.Source.
type Subquery struct {
	Kind     SubqueryKind
	Entity   reflect.Type
	Source   int
	Via      Field
	Wheres   []Node
	Selector Node
	Value    Node
}

// GroupKey is the key of the group that a function after GroupBy reads, which
// is g.Key. If the key is a struct literal, Path names the one field that was
// read, like g.Key.UserID.
type GroupKey struct{ Path []string }

// Aggregate adds up the rows of the group that a function after GroupBy reads.
// Kind is SubCount, SubSum, SubAvg, SubMin or SubMax. Selector reads one row, and
// Count has none.
type Aggregate struct {
	Kind     SubqueryKind
	Selector Node
}

// Apply uses the condition of a captured Predicate inside a subquery. The
// predicate's own parameter reads the rows of Source. Predicate must be a Param
// that holds a linq.Predicate.
type Apply struct {
	Source    int
	Predicate Node
}

// Absent is true where a left join found no row. Source and Path name the
// joined row, like Field does.
type Absent struct {
	Source int
	Path   []string
}

// Projection is the result of a Select lambda that returns a struct literal.
type Projection struct{ Items []ProjectionItem }

// ProjectionItem fills one field of the result struct.
type ProjectionItem struct {
	Field string
	Value Node
}

func (Field) isNode()      {}
func (Const) isNode()      {}
func (Param) isNode()      {}
func (Binary) isNode()     {}
func (Not) isNode()        {}
func (InList) isNode()     {}
func (Subquery) isNode()   {}
func (Apply) isNode()      {}
func (Absent) isNode()     {}
func (GroupKey) isNode()   {}
func (Aggregate) isNode()  {}
func (Call) isNode()       {}
func (Projection) isNode() {}
