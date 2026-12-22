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

// Choice is the value of the first condition that is true, like a chain of if statements. Else
// is the value if none is.
type Choice struct {
	Whens []ChoiceWhen
	Else  Node
}

// ChoiceWhen is one condition of a Choice and its value.
type ChoiceWhen struct {
	Condition Node
	Result    Node
}

// CastKind is the type that a Cast converts to.
type CastKind int

// The kinds of a Cast.
const (
	// CastFloat converts to a floating point number, so a division keeps its fraction.
	CastFloat CastKind = iota + 1
	// CastInteger converts a number to a whole number and drops the fraction, like a conversion in Go.
	CastInteger
)

// Cast is a conversion of a number, like float64(u.Age) or int(price).
type Cast struct {
	Operand Node
	To      CastKind
}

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
	// FuncByteLength is len(text) and FuncCharLength is utf8.RuneCountInString(text).
	FuncByteLength
	FuncCharLength
	FuncToUpper
	// FuncReplace is strings.ReplaceAll(text, old, new) and FuncAbs is math.Abs(number).
	FuncReplace
	// FuncYear to FuncSecond are the methods of time.Time with the same names.
	FuncYear
	FuncMonth
	FuncDay
	FuncHour
	FuncMinute
	FuncSecond
	FuncAbs
	FuncLike
	FuncILike
	FuncJSONContains
)

// Call applies a known function to its arguments.
type Call struct {
	Func Function
	Args []Node
}

// JSONLeaf is the kind of value that a JSONAccess reads, which decides how the
// database turns the JSON value into a SQL value.
type JSONLeaf int

// The kinds of value inside a JSON document.
const (
	JSONLeafOther JSONLeaf = iota
	JSONLeafString
	JSONLeafInteger
	JSONLeafFloat
	JSONLeafBool
)

// JSONStep is one step into a JSON document. Name is the name of a field, as
// encoding/json writes it. Key is a map key or the index of a slice, a Const or
// a Param, and IsIndex says which of the two it is.
type JSONStep struct {
	Name    string
	Key     Node
	IsIndex bool
}

// JSONAccess reads a value inside a JSON column, like p.Settings.Sizes["font"].
// Column is the Field of the column.
type JSONAccess struct {
	Column Node
	Steps  []JSONStep
	Leaf   JSONLeaf
}

// DialectCall is a function that only some databases have, like linqpq.ILike.
// Package and Name say which one. The dialect writes the SQL.
type DialectCall struct {
	Package string
	Name    string
	Args    []Node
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
	// SubFirst is the Selector value of the first row in the order of Orders, after Skip rows.
	// It is NULL if there is no such row.
	SubFirst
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
	// Orders, Skip and Take pick the rows that the subquery reads, in that order: sort, leave out the
	// first Skip rows, keep the first Take rows. Take is zero for all the rows. SubFirst needs an
	// order and reads one row, so it has no Take. The other kinds only use Orders together with Skip or Take.
	Orders []SubqueryOrder
	Skip   int
	Take   int
	// IgnoreFilters leaves out the query filter of Entity.
	IgnoreFilters bool
}

// SubqueryOrder is one key of the ORDER BY of a subquery.
type SubqueryOrder struct {
	Key        Node
	Descending bool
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

// WindowKind says which window function a WindowCall is.
type WindowKind int

// The window functions.
const (
	WindowRowNumber WindowKind = iota + 1
	WindowRank
	WindowDenseRank
	WindowPercentRank
	WindowNtile
	WindowCount
	WindowSum
	WindowAvg
	WindowMin
	WindowMax
	WindowLag
	WindowLead
	WindowFirstValue
	WindowLastValue
)

// WindowOrder is one key of the ORDER BY of a window.
type WindowOrder struct {
	Key        Node
	Descending bool
}

// FrameKind says where one end of a window frame is.
type FrameKind int

// The ends of a frame.
const (
	FrameUnboundedPreceding FrameKind = iota + 1
	FramePreceding
	FrameCurrentRow
	FrameFollowing
	FrameUnboundedFollowing
)

// FrameEdge is one end of a window frame. Offset is the number of rows for
// FramePreceding and FrameFollowing, a Const or a Param.
type FrameEdge struct {
	Kind   FrameKind
	Offset Node
}

// FrameMode says what a frame counts.
type FrameMode int

// The modes of a frame. Rows is the zero value, so a frame that doesn't name one counts rows.
const (
	// FrameRows counts rows: ROWS BETWEEN.
	FrameRows FrameMode = iota
	// FrameRange counts the value of the order key, and rows with an equal key are peers: RANGE BETWEEN.
	FrameRange
	// FrameGroups counts groups of peers: GROUPS BETWEEN.
	FrameGroups
)

// WindowFrame is the ROWS, RANGE or GROUPS BETWEEN of a window.
type WindowFrame struct {
	From, To FrameEdge
	Mode     FrameMode
}

// WindowCall is a window function with its OVER. Arg is the value it reads,
// like the column to add up. Number is the count of NTILE, or the offset of
// LAG and LEAD, a Const or a Param.
type WindowCall struct {
	Kind      WindowKind
	Arg       Node
	Number    Node
	Partition []Node
	Order     []WindowOrder
	Frame     *WindowFrame
}

// Projection is the result of a Select lambda that returns a struct literal.
type Projection struct{ Items []ProjectionItem }

// ProjectionItem fills one field of the result struct.
type ProjectionItem struct {
	Field string
	Value Node
}

func (Field) isNode()       {}
func (Const) isNode()       {}
func (Param) isNode()       {}
func (Binary) isNode()      {}
func (Not) isNode()         {}
func (Cast) isNode()        {}
func (Choice) isNode()      {}
func (InList) isNode()      {}
func (Subquery) isNode()    {}
func (Apply) isNode()       {}
func (Absent) isNode()      {}
func (GroupKey) isNode()    {}
func (Aggregate) isNode()   {}
func (WindowCall) isNode()  {}
func (Call) isNode()        {}
func (DialectCall) isNode() {}
func (JSONAccess) isNode()  {}
func (Projection) isNode()  {}
