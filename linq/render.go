package linq

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// source is a table in the FROM clause, with the alias that columns use.
type source struct {
	alias  string
	entity *EntityMap
}

// renderer builds the SQL text. Every constant and captured value becomes an
// argument, so values never end up in the SQL text. Arguments are bound in the
// order the SQL text is written, because some databases use positional markers.
type renderer struct {
	dialect    Dialect
	mapping    *Mapping
	args       []any
	aliasCount int
	// rows are the tables of the statement. The first is the table of the
	// query itself, then come the tables of its joins in order, then the tables
	// of the subqueries as they are rendered.
	rows  []source
	joins []*joinSpec
	// references are the joins that ManyToOne fields caused. They are found
	// while the lambdas render, so their SQL is added after the FROM clause.
	// A reference is the row at the given index, and only rows of the
	// statement itself can have one, not the rows of a subquery.
	references map[referenceKey]int
	// referenceList are the references in the order they were found. Their joins are written
	// by referenceClauses, and rendered counts the ones that are written already.
	referenceList    []pendingReference
	rendered         int
	collecting       bool
	topLevel         map[int]bool
	refusedReference string
	// ignoreFilters leaves out the query filter of the main entity.
	ignoreFilters bool
	// raw is set if the statement reads the rows of a statement of FromSql.
	raw *rawSQL
	// inlineNumbers is set while the key of a group renders. The key is in the
	// column list and in GROUP BY, and the database only sees them as the same
	// expression if the numbers in them are not arguments.
	inlineNumbers bool
	// groupKey is the key of the query after GroupBy, which g.Key reads.
	groupKey *bound
	// unqualified writes a column without its table alias, for the CHECK of a table.
	unqualified bool
	// incomingRow is the row of the second parameter of the update of an upsert, which is the row
	// that was proposed for insertion. A field of it is written by incomingColumn, because the
	// databases name that row in different ways. Without an upsert, incomingColumn is nil.
	incomingRow    int
	incomingColumn func(quotedColumn string) string
	// derived is set if the statement reads from the result of another query.
	derived *derivation
	// functions are the SQL functions of the DB, see WithFunction.
	functions map[string]func(arguments []string) string
	// windowsAllowed is set while the column list and the ORDER BY render, the
	// only places of a statement where SQL accepts a window function.
	windowsAllowed bool
	// scope and captured belong to the lambda that is being rendered.
	scope    map[int]binding
	captured []any
}

// binding says what a lambda parameter reads. The shape is the row type of the
// query, which is a Pair after a join, and first is the number of its first row in rows.
type binding struct {
	shape reflect.Type
	first int
}

// pendingReference is the LEFT JOIN of a ManyToOne field that a lambda followed.
type pendingReference struct {
	ownerRow, targetRow      int
	ownerShape               reflect.Type
	field                    string
	foreignColumn, keyColumn string
}

type referenceKey struct {
	row   int
	field string
}

func newRenderer(dialect Dialect, mapping *Mapping, mainEntity *EntityMap) *renderer {
	r := &renderer{dialect: dialect, mapping: mapping, references: map[referenceKey]int{}, topLevel: map[int]bool{0: true}}
	r.rows = []source{{alias: r.newAlias(), entity: mainEntity}}

	return r
}

func (r *renderer) newAlias() string {
	alias := fmt.Sprintf("t%d", r.aliasCount)
	r.aliasCount++

	return alias
}

func (r *renderer) bindArgument(value any) string {
	r.args = append(r.args, argumentFor(r.dialect, value))
	return r.dialect.Placeholder(len(r.args))
}

func (r *renderer) quote(name string) string { return r.dialect.QuoteIdentifier(name) }

func (r *renderer) allColumns() string {
	main := r.rows[0]

	columns := make([]string, len(main.entity.Fields))
	for index, field := range main.entity.Fields {
		columns[index] = r.quote(main.alias) + "." + r.quote(field.Column)
	}

	return strings.Join(columns, ", ")
}

func (r *renderer) fromClause() (string, error) {
	if r.collecting {
		// The first run only looks for references, and the tables of the FROM can't have any.
		return "", nil
	}

	main := r.rows[0]

	from := " FROM " + r.quote(main.entity.Table) + " AS " + r.quote(main.alias)

	if r.raw != nil {
		source, err := r.rawSource()
		if err != nil {
			return "", err
		}

		from = " FROM " + source
	}

	if r.derived != nil {
		statement, args, err := r.derived.statement(r.args)
		if err != nil {
			return "", err
		}

		r.args = args
		from = " FROM (" + statement + ") AS " + r.quote(main.alias)
	}

	for index, join := range r.joins {
		clause, err := r.joinClause(join, index+1)
		if err != nil {
			return "", err
		}

		from += clause
	}

	references, err := r.referenceClauses()

	return from + references, err
}

// joinClause writes one JOIN. The conditions of the inner query belong in ON.
func (r *renderer) joinClause(join *joinSpec, innerRow int) (string, error) {
	inner := r.rows[innerRow]

	r.refusedReference = "in the keys or conditions of a join"
	defer func() { r.refusedReference = "" }()

	keyword := " INNER JOIN "
	if join.nullable {
		keyword = " LEFT JOIN "
	}

	// The arguments of the subquery come first in the text, so it is built before the conditions.
	table := r.quote(inner.entity.Table)

	if join.derived != nil {
		statement, args, err := join.derived.inner.build(r.args, join.derived.selectList)
		if err != nil {
			return "", err
		}

		r.args = args
		table = "(" + statement + ")"
	}

	conditions, err := r.keyConditions(join, innerRow)
	if err != nil {
		return "", err
	}

	if !join.ignoreFilters && !join.ownTable {
		filter, hasFilter, err := r.queryFilter(innerRow)
		if err != nil {
			return "", err
		}

		if hasFilter {
			conditions = append(conditions, filter)
		}
	}

	for _, where := range join.innerWheres {
		condition, err := r.renderBodyAt(where, innerRow)
		if err != nil {
			return "", err
		}

		conditions = append(conditions, condition)
	}

	on := conditions[0]
	if len(conditions) > 1 {
		on = "(" + strings.Join(conditions, " AND ") + ")"
	}

	return keyword + table + " AS " + r.quote(inner.alias) + " ON " + on, nil
}

// keyConditions compares the keys. A key that is a struct literal has one
// condition for each field, matched by field name.
func (r *renderer) keyConditions(join *joinSpec, innerRow int) ([]string, error) {
	outer, outerIsStruct := join.outerKey.body.(Projection)

	inner, innerIsStruct := join.innerKey.body.(Projection)
	if outerIsStruct != innerIsStruct {
		return nil, fmt.Errorf("linq: the two keys of a join must both be a value or both be a struct")
	}

	if !outerIsStruct {
		left, err := r.renderBodyAt(join.outerKey, 0)
		if err != nil {
			return nil, err
		}

		right, err := r.renderBodyAt(join.innerKey, innerRow)
		if err != nil {
			return nil, err
		}

		return []string{"(" + left + " = " + right + ")"}, nil
	}

	conditions := make([]string, 0, len(outer.Items))
	for _, item := range outer.Items {
		matching := slices.IndexFunc(inner.Items, func(other ProjectionItem) bool { return other.Field == item.Field })
		if matching < 0 {
			return nil, fmt.Errorf("linq: the keys of a join differ, the inner key has no field %s", item.Field)
		}

		outerPart, innerPart := join.outerKey, join.innerKey
		outerPart.body, innerPart.body = item.Value, inner.Items[matching].Value

		left, err := r.renderBodyAt(outerPart, 0)
		if err != nil {
			return nil, err
		}

		right, err := r.renderBodyAt(innerPart, innerRow)
		if err != nil {
			return nil, err
		}

		conditions = append(conditions, "("+left+" = "+right+")")
	}

	return conditions, nil
}

// renderAbsent tests a row of a LEFT JOIN for absence. An absent row has only
// NULL columns, and a row that matched has a key, so the key is NULL if and only if
// there was no match.
func (r *renderer) renderAbsent(node Absent) (string, error) {
	reading, found := r.scope[node.Source]
	if !found {
		return "", fmt.Errorf("linq: a row is tested for absence that is not in scope")
	}

	reading, err := r.followPath(reading, node.Path)
	if err != nil {
		return "", err
	}

	if reading.first < 1 || reading.first > len(r.joins) {
		return "", fmt.Errorf("linq: only the row of a join can be tested for absence")
	}

	key := r.joins[reading.first-1].innerKey
	if composite, isStruct := key.body.(Projection); isStruct {
		key.body = composite.Items[0].Value
	}

	outerScope, outerCaptured := r.scope, r.captured
	defer func() { r.scope, r.captured = outerScope, outerCaptured }()

	rendered, err := r.renderBodyAt(key, reading.first)

	return "(" + rendered + " IS NULL)", err
}

// followPath goes from what a lambda parameter reads to what the fields of
// path lead to. After a join, Left and Right lead to the rows on each side.
// A ManyToOne field leads to a joined table, and its Row to the row in it.
func (r *renderer) followPath(reading binding, path []string) (binding, error) {
	for _, field := range path {
		left, right, isPair := pairTypes(reading.shape)
		switch {
		case isPair && field == "Left":
			reading = binding{shape: left, first: reading.first}
		case isPair && field == "Right":
			reading = binding{shape: right, first: reading.first + rowCount(left)}
		case isPair:
			return reading, fmt.Errorf("linq: a joined row has the fields Left and Right, not %s", field)
		case field == "Row" && reading.shape.Implements(referenceInterface):
			target, _ := referenceTarget(reading.shape)
			reading = binding{shape: target, first: reading.first}
		default:
			followed, err := r.followReference(reading, field)
			if err != nil {
				return reading, err
			}

			reading = followed
		}
	}

	return reading, nil
}

// followReference joins the table that a ManyToOne field of the row points to.
// Every use of the same field shares one join.
func (r *renderer) followReference(owner binding, fieldName string) (binding, error) {
	ownerType := owner.shape
	if ownerType.Kind() == reflect.Pointer {
		ownerType = ownerType.Elem()
	}

	var (
		field       reflect.StructField
		target      reflect.Type
		isReference bool
	)
	if ownerType.Kind() == reflect.Struct {
		if field, isReference = ownerType.FieldByName(fieldName); isReference {
			target, isReference = referenceTarget(field.Type)
		}
	}

	if !isReference {
		return owner, fmt.Errorf("linq: %s is not a ManyToOne field of %s", fieldName, ownerType.Name())
	}

	key := referenceKey{row: owner.first, field: fieldName}
	if index, joined := r.references[key]; joined {
		return binding{shape: field.Type, first: index}, nil
	}

	switch {
	case r.refusedReference != "":
		return owner, fmt.Errorf("linq: %s.%s can't be followed %s. Join the table yourself", ownerType.Name(), fieldName, r.refusedReference)
	case !r.topLevel[owner.first]:
		return owner, fmt.Errorf("linq: %s.%s can't be followed from the rows of a subquery. Join the table yourself", ownerType.Name(), fieldName)
	}

	foreignColumn, err := r.mapping.foreignKeyColumn(ownerType, fieldName)
	if err != nil {
		return owner, fmt.Errorf("linq: %w", err)
	}

	targetRow := source{alias: r.newAlias(), entity: r.mapping.forType(target)}

	keyColumn, err := r.mapping.principalColumn(ownerType, fieldName)
	if err != nil {
		return owner, fmt.Errorf("linq: %w", err)
	}

	r.rows = append(r.rows, targetRow)
	index := len(r.rows) - 1
	r.references[key] = index
	r.topLevel[index] = true
	r.referenceList = append(r.referenceList, pendingReference{owner.first, index, owner.shape, fieldName, foreignColumn, keyColumn})

	return binding{shape: field.Type, first: index}, nil
}

// replayReferences adds the references that another run of the same statement found, in the same order.
// The rows of references start after the ones of the joins, so the owner of a reference that follows a
// reference is found by its place in the list.
func (r *renderer) replayReferences(found *renderer) {
	baseRows := len(r.rows)
	replayedRow := map[int]int{}

	for _, reference := range found.referenceList {
		owner := reference.ownerRow
		if mapped, isReference := replayedRow[owner]; isReference {
			owner = mapped
		} else if owner >= baseRows {
			// An owner that is the row of a subquery can't be followed, so this doesn't happen.
			continue
		}

		followed, err := r.followReference(binding{shape: reference.ownerShape, first: owner}, reference.field)
		if err != nil {
			return
		}

		replayedRow[reference.targetRow] = followed.first
	}
}

// referenceClauses writes the LEFT JOIN of each reference that is not written yet. The query
// filter of the referenced entity goes into ON, so a row that the filter hides reads as absent
// and the row that points to it stays.
func (r *renderer) referenceClauses() (string, error) {
	if r.collecting {
		return "", nil
	}

	var clauses strings.Builder

	for ; r.rendered < len(r.referenceList); r.rendered++ {
		reference := r.referenceList[r.rendered]
		ownerRow, targetRow := r.rows[reference.ownerRow], r.rows[reference.targetRow]

		on := r.quote(ownerRow.alias) + "." + r.quote(reference.foreignColumn) + " = " + r.quote(targetRow.alias) + "." + r.quote(reference.keyColumn)

		if !r.ignoreFilters {
			filter, hasFilter, err := r.queryFilter(reference.targetRow)
			if err != nil {
				return "", err
			}

			if hasFilter {
				on += " AND " + filter
			}
		}

		clauses.WriteString(" LEFT JOIN " + r.quote(targetRow.entity.Table) + " AS " + r.quote(targetRow.alias) + " ON (" + on + ")")
	}

	return clauses.String(), nil
}

// renderBody renders the body of a top-level lambda. Its parameter reads the
// rows of the query, which start with the table of the query itself.
func (r *renderer) renderBody(body bound) (string, error) { return r.renderBodyAt(body, 0) }

// renderBodyAt renders a lambda whose parameter reads the rows that start at
// rows[first]. The conditions and the key of a joined query are written for
// that query alone, so their rows start at the table of the join.
func (r *renderer) renderBodyAt(body bound, first int) (string, error) {
	r.captured = body.args
	r.scope = map[int]binding{0: {shape: body.rowType, first: first}}

	if r.incomingColumn != nil {
		r.scope[1] = binding{shape: body.rowType, first: r.incomingRow}
	}

	return r.render(body.body)
}

func (r *renderer) render(node Node) (string, error) {
	switch node := node.(type) {
	case Field:
		return r.renderField(node)
	case Const:
		return r.renderValue(node.Value)
	case Param:
		return r.renderValue(r.captured[node.Index])
	case Cast:
		return r.renderCast(node)
	case Choice:
		return r.renderChoice(node)
	case Not:
		operand, err := r.render(node.Operand)
		return "(NOT " + operand + ")", err
	case Binary:
		return r.renderBinary(node)
	case Call:
		return r.renderCall(node)
	case InList:
		return r.renderInList(node)
	case Subquery:
		return r.renderSubquery(node)
	case Apply:
		return r.renderApply(node)
	case Absent:
		return r.renderAbsent(node)
	case GroupKey:
		return r.renderGroupKey(node)
	case Aggregate:
		return r.renderAggregate(node)
	case WindowCall:
		return r.renderWindowCall(node)
	case DialectCall:
		return r.renderDialectCall(node)
	case JSONAccess:
		return r.renderJSONAccess(node)
	default:
		return "", fmt.Errorf("linq: cannot render %T here", node)
	}
}

func (r *renderer) renderField(node Field) (string, error) {
	reading, found := r.scope[node.Source]
	if !found {
		return "", fmt.Errorf("linq: field %s reads a row that is not in scope", node.Name)
	}

	reading, err := r.followPath(reading, node.Path)
	if err != nil {
		return "", err
	}

	name := node.Name

	// p.Right is a field of the pair, and a value if that side was a Select of a single value.
	if _, _, isPair := pairTypes(reading.shape); isPair && (name == "Left" || name == "Right") {
		if reading, err = r.followPath(reading, []string{name}); err != nil {
			return "", err
		}

		name = ""
	}

	if _, _, isPair := pairTypes(reading.shape); isPair {
		return "", fmt.Errorf("linq: %s is a joined row, read a column of one side, like p.Right.%s", node.Name, node.Name)
	}

	row := r.rows[reading.first]

	column, found := row.entity.column(name)
	if !found {
		if name == "" {
			return "", fmt.Errorf("linq: a row of %s can't be read as a whole, read one of its fields", row.entity.Table)
		}

		return "", fmt.Errorf("linq: %s has no mapped field %q", row.entity.Table, name)
	}

	if r.incomingColumn != nil && reading.first == r.incomingRow {
		return r.incomingColumn(r.quote(column)), nil
	}

	if r.unqualified {
		return r.quote(column), nil
	}

	return r.quote(row.alias) + "." + r.quote(column), nil
}

// CastDialect is a dialect that converts numbers, which a Cast needs.
type CastDialect interface {
	// CastToFloat writes the conversion of a number to a floating point number.
	CastToFloat(value string) string
	// CastToInteger writes the conversion of a number to a whole number that drops the fraction.
	CastToInteger(value string) string
}

func (r *renderer) renderChoice(node Choice) (string, error) {
	var text strings.Builder

	text.WriteString("CASE")

	for _, when := range node.Whens {
		condition, err := r.render(when.Condition)
		if err != nil {
			return "", err
		}

		result, err := r.choiceResult(when.Result)
		if err != nil {
			return "", err
		}

		text.WriteString(" WHEN " + condition + " THEN " + result)
	}

	otherwise, err := r.choiceResult(node.Else)
	if err != nil {
		return "", err
	}

	return text.String() + " ELSE " + otherwise + " END", nil
}

// choiceResult writes a value of a CASE. A number or a bool that is an argument would make PostgreSQL
// read the whole CASE as text, because it has no other type to go by, so they are written into the SQL.
func (r *renderer) choiceResult(node Node) (string, error) {
	var value any

	switch node := node.(type) {
	case Const:
		value = node.Value
	case Param:
		value = r.captured[node.Index]
	default:
		return r.render(node)
	}

	reflected := reflect.ValueOf(value)
	if !reflected.IsValid() {
		return r.render(node)
	}

	switch reflected.Kind() {
	case reflect.Bool:
		return strings.ToUpper(strconv.FormatBool(reflected.Bool())), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(reflected.Int(), 10), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.FormatUint(reflected.Uint(), 10), nil
	case reflect.Float32, reflect.Float64:
		number := reflected.Float()
		if !math.IsNaN(number) && !math.IsInf(number, 0) {
			return strconv.FormatFloat(number, 'f', -1, 64), nil
		}
	}

	return r.render(node)
}

func (r *renderer) renderCast(node Cast) (string, error) {
	operand, err := r.render(node.Operand)
	if err != nil {
		return "", err
	}

	dialect, canCast := r.dialect.(CastDialect)
	if !canCast {
		return "", errors.New("linq: this database can't convert a number in a lambda")
	}

	if node.To == CastInteger {
		return dialect.CastToInteger(operand), nil
	}

	return dialect.CastToFloat(operand), nil
}

var operatorSQL = map[Operator]string{
	OpEqual: "=", OpNotEqual: "<>", OpLess: "<", OpLessOrEqual: "<=",
	OpGreater: ">", OpGreaterOrEqual: ">=", OpAnd: "AND", OpOr: "OR",
	OpAdd: "+", OpSubtract: "-", OpMultiply: "*", OpDivide: "/", OpModulo: "%",
}

func (r *renderer) renderBinary(node Binary) (string, error) {
	if node.Op == OpEqual || node.Op == OpNotEqual {
		if rendered, handled, err := r.renderNullComparison(node); handled {
			return rendered, err
		}
	}

	left, err := r.render(node.Left)
	if err != nil {
		return "", err
	}

	right, err := r.render(node.Right)
	if err != nil {
		return "", err
	}

	if node.Op == OpConcat {
		return r.dialect.Concat(left, right), nil
	}

	if node.Op == OpIntDivide {
		return r.dialect.IntegerDivide(left, right), nil
	}

	symbol, found := operatorSQL[node.Op]
	if !found {
		return "", fmt.Errorf("linq: unknown operator %d", node.Op)
	}

	return "(" + left + " " + symbol + " " + right + ")", nil
}

// renderNullComparison turns "x == nil" into IS NULL. SQL's "= NULL" is never
// true, and the value may only be nil at run time, like a captured pointer.
func (r *renderer) renderNullComparison(node Binary) (string, bool, error) {
	operand, other := node.Left, node.Right
	if !r.isNull(other) {
		operand, other = other, operand
		if !r.isNull(other) {
			return "", false, nil
		}
	}

	rendered, err := r.render(operand)
	if node.Op == OpEqual {
		return "(" + rendered + " IS NULL)", true, err
	}

	return "(" + rendered + " IS NOT NULL)", true, err
}

func (r *renderer) isNull(node Node) bool {
	switch node := node.(type) {
	case Const:
		return isNil(node.Value)
	case Param:
		return isNil(r.captured[node.Index])
	}

	return false
}

func isNil(value any) bool {
	if value == nil {
		return true
	}

	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface:
		return reflected.IsNil()
	}

	return false
}

// likeEscape is the escape character of LIKE patterns. It is not a backslash,
// because databases disagree on how a backslash in a string literal works.
const likeEscape = "!"

func (r *renderer) renderCall(node Call) (string, error) {
	switch node.Func {
	case FuncToLower, FuncToUpper:
		operand, err := r.render(node.Args[0])
		if node.Func == FuncToLower {
			return "LOWER(" + operand + ")", err
		}

		return "UPPER(" + operand + ")", err
	case FuncYear, FuncMonth, FuncDay, FuncHour, FuncMinute, FuncSecond:
		return r.renderTimePart(node)
	case FuncReplace:
		return r.renderFunction("REPLACE", node)
	case FuncAbs:
		return r.renderFunction("ABS", node)
	case FuncByteLength, FuncCharLength:
		return r.renderLength(node)
	case FuncContains, FuncHasPrefix, FuncHasSuffix:
		return r.renderLike(node)
	case FuncLike:
		return r.renderPatternLike(node)
	case FuncILike:
		return r.renderCaseInsensitiveLike(node)
	case FuncJSONContains:
		return r.renderJSONContains(node)
	}

	return "", fmt.Errorf("linq: unknown function %d", node.Func)
}

// renderFunction writes name(arguments), which PostgreSQL, MySQL and SQLite all understand.
func (r *renderer) renderFunction(name string, node Call) (string, error) {
	arguments := make([]string, len(node.Args))

	for index, argument := range node.Args {
		text, err := r.render(argument)
		if err != nil {
			return "", err
		}

		arguments[index] = text
	}

	return name + "(" + strings.Join(arguments, ", ") + ")", nil
}

// TimePart is a part of a time that a database can read.
type TimePart string

// The parts of a time.
const (
	PartYear   TimePart = "year"
	PartMonth  TimePart = "month"
	PartDay    TimePart = "day"
	PartHour   TimePart = "hour"
	PartMinute TimePart = "minute"
	PartSecond TimePart = "second"
)

// TimePartDialect is a dialect that reads a part of a time as an integer.
type TimePartDialect interface {
	TimePart(part TimePart, value string) string
}

var timeParts = map[Function]TimePart{
	FuncYear: PartYear, FuncMonth: PartMonth, FuncDay: PartDay, FuncHour: PartHour, FuncMinute: PartMinute, FuncSecond: PartSecond,
}

func (r *renderer) renderTimePart(node Call) (string, error) {
	operand, err := r.render(node.Args[0])
	if err != nil {
		return "", err
	}

	dialect, canRead := r.dialect.(TimePartDialect)
	if !canRead {
		return "", errors.New("linq: this database can't read a part of a time in a lambda")
	}

	return dialect.TimePart(timeParts[node.Func], operand), nil
}

// LengthDialect is a dialect that counts the bytes and the characters of a text. Go counts bytes in
// len(text) and characters in utf8.RuneCountInString(text), and databases name them in different ways.
type LengthDialect interface {
	ByteLength(text string) string
	CharLength(text string) string
}

func (r *renderer) renderLength(node Call) (string, error) {
	operand, err := r.render(node.Args[0])
	if err != nil {
		return "", err
	}

	dialect, canCount := r.dialect.(LengthDialect)
	if !canCount {
		return "", errors.New("linq: this database can't count the length of a text in a lambda")
	}

	if node.Func == FuncByteLength {
		return dialect.ByteLength(operand), nil
	}

	return dialect.CharLength(operand), nil
}

func (r *renderer) renderLike(node Call) (string, error) {
	operand, err := r.render(node.Args[0])
	if err != nil {
		return "", err
	}

	searched, err := r.renderLikeText(node.Args[1])
	if err != nil {
		return "", err
	}

	pattern := searched
	if node.Func != FuncHasPrefix {
		pattern = r.dialect.Concat("'%'", pattern)
	}

	if node.Func != FuncHasSuffix {
		pattern = r.dialect.Concat(pattern, "'%'")
	}

	return "(" + operand + " LIKE " + pattern + " ESCAPE '" + likeEscape + "')", nil
}

// renderLikeText escapes the wildcards of the searched text, so searching for "50%" finds a percent
// sign. A text we know before the query runs is escaped in Go. A column or another expression is
// escaped by the database with REPLACE, which all of them have.
func (r *renderer) renderLikeText(node Node) (string, error) {
	var value any

	switch node := node.(type) {
	case Const:
		value = node.Value
	case Param:
		value = r.captured[node.Index]
	default:
		rendered, err := r.render(node)
		if err != nil {
			return "", err
		}

		return escapeLikeSQL(rendered), nil
	}

	if reflected := reflect.ValueOf(value); reflected.Kind() == reflect.String {
		value = escapeLike(reflected.String())
	}

	return r.bindArgument(value), nil
}

// escapeLikeSQL escapes the wildcards of a SQL expression that holds text. The escape character comes
// first, so the ones that the next steps add are not escaped again.
func escapeLikeSQL(expression string) string {
	for _, character := range []string{likeEscape, "%", "_"} {
		expression = "REPLACE(" + expression + ", '" + character + "', '" + likeEscape + character + "')"
	}

	return expression
}

func escapeLike(text string) string {
	return strings.NewReplacer(likeEscape, likeEscape+likeEscape, "%", likeEscape+"%", "_", likeEscape+"_").Replace(text)
}

func (r *renderer) renderInList(node InList) (string, error) {
	list, isParam := node.List.(Param)
	if !isParam {
		return "", fmt.Errorf("linq: the list of an IN test must be a captured slice")
	}

	elements := reflect.ValueOf(r.captured[list.Index])
	if elements.Len() == 0 {
		// "IN ()" is a syntax error, and nothing is in an empty list.
		return "(1 = 0)", nil
	}

	value, err := r.render(node.Value)
	if err != nil {
		return "", err
	}

	placeholders := make([]string, elements.Len())
	for index := range placeholders {
		placeholders[index] = r.bindArgument(elements.Index(index).Interface())
	}

	return "(" + value + " IN (" + strings.Join(placeholders, ", ") + "))", nil
}

// renderApply renders the condition of a captured Predicate. The predicate was
// translated on its own, so it has its own captured values and its parameter is
// source 0. Here that parameter reads the rows of the subquery it is used in.
func (r *renderer) renderApply(node Apply) (string, error) {
	param, isParam := node.Predicate.(Param)
	if !isParam {
		return "", fmt.Errorf("linq: a predicate in a subquery must be a captured value")
	}

	predicate, isPredicate := r.captured[param.Index].(translated)
	if !isPredicate {
		return "", fmt.Errorf("linq: %T is not a linq.Predicate", r.captured[param.Index])
	}

	body, args, err := predicate.translation()
	if err != nil {
		return "", err
	}

	reading, found := r.scope[node.Source]
	if !found {
		return "", fmt.Errorf("linq: a predicate reads a row that is not in scope")
	}

	outerScope, outerCaptured := r.scope, r.captured
	defer func() { r.scope, r.captured = outerScope, outerCaptured }()

	r.scope, r.captured = map[int]binding{0: reading}, args

	return r.render(body)
}

var aggregateFunctions = map[SubqueryKind]string{SubSum: "SUM", SubAvg: "AVG", SubMin: "MIN", SubMax: "MAX"}

func (r *renderer) renderSubquery(node Subquery) (string, error) {
	if err := r.mapping.validate(node.Entity); err != nil {
		return "", err
	}

	var value string

	if node.Kind == SubIn {
		var err error
		if value, err = r.render(node.Value); err != nil {
			return "", err
		}
	}

	// The subquery's source stays in scope after it, which does no harm because
	// the precompiler gives every subquery of a lambda its own source number.
	subquerySource := source{alias: r.newAlias(), entity: r.mapping.forType(node.Entity)}
	r.rows = append(r.rows, subquerySource)
	r.scope[node.Source] = binding{shape: node.Entity, first: len(r.rows) - 1}

	// A page of rows is read by an inner SELECT, and the kind of the subquery works on its result.
	paged := node.Kind != SubFirst && (node.Skip > 0 || node.Take > 0)

	selected, err := r.subquerySelected(node, paged)
	if err != nil {
		return "", err
	}

	conditions, err := r.subqueryConditions(node, subquerySource)
	if err != nil {
		return "", err
	}

	if paged {
		selected = r.pagedColumn(node, selected)
	}

	statement := "SELECT " + selected + " FROM " + r.quote(subquerySource.entity.Table) + " AS " + r.quote(subquerySource.alias)
	if len(conditions) > 0 {
		statement += " WHERE " + strings.Join(conditions, " AND ")
	}

	if node.Kind == SubFirst || paged {
		ordered, err := r.subqueryOrderAndPaging(node)
		if err != nil {
			return "", err
		}

		statement += ordered
	}

	if paged && node.Kind != SubAny {
		statement = "SELECT " + r.pagedResult(node, r.quote(pagedColumnName)) + " FROM (" + statement + ") AS " + r.quote(r.newAlias())
	}

	switch node.Kind {
	case SubAny:
		return "EXISTS (" + statement + ")", nil
	case SubIn:
		return "(" + value + " IN (" + statement + "))", nil
	}

	return "(" + statement + ")", nil
}

// pagedColumnName is the name of the column of a page of rows, which the SELECT around it reads.
const pagedColumnName = "value"

// pagedColumn is what the inner SELECT of a page of rows picks: the values under one name, so the
// SELECT around it can add them up. Any only needs a row.
func (r *renderer) pagedColumn(node Subquery, selected string) string {
	switch node.Kind {
	case SubCount:
		return "1 AS " + r.quote(pagedColumnName)
	case SubAny:
		return selected
	}

	return selected + " AS " + r.quote(pagedColumnName)
}

// pagedResult is what the SELECT around a page of rows picks.
func (r *renderer) pagedResult(node Subquery, valueColumn string) string {
	switch node.Kind {
	case SubCount:
		return "COUNT(*)"
	case SubIn:
		return valueColumn
	}

	return r.aggregateCall(aggregateFunctions[node.Kind], valueColumn)
}

// subquerySelected renders what the subquery selects. A page of rows selects the plain values,
// and the SELECT around the page adds them up.
func (r *renderer) subquerySelected(node Subquery, paged bool) (string, error) {
	switch node.Kind {
	case SubAny:
		return "1", nil
	case SubCount:
		return "COUNT(*)", nil
	case SubSum, SubAvg, SubMin, SubMax, SubIn, SubFirst:
		selector, err := r.render(node.Selector)
		if err != nil {
			return "", err
		}

		if function, isAggregate := aggregateFunctions[node.Kind]; isAggregate && !paged {
			return r.aggregateCall(function, selector), nil
		}

		return selector, nil
	default:
		return "", fmt.Errorf("linq: unknown subquery kind %d", node.Kind)
	}
}

// subqueryOrderAndPaging writes the ORDER BY of a subquery and its LIMIT and OFFSET. FirstValue reads one row.
func (r *renderer) subqueryOrderAndPaging(node Subquery) (string, error) {
	if len(node.Orders) == 0 && node.Kind == SubFirst {
		return "", errors.New("linq: FirstValue needs an OrderBy before it, because without one the first row is not defined")
	}

	var order string

	if len(node.Orders) > 0 {
		keys := make([]string, len(node.Orders))

		for index, one := range node.Orders {
			key, err := r.render(one.Key)
			if err != nil {
				return "", err
			}

			if one.Descending {
				key += " DESC"
			}

			keys[index] = key
		}

		order = " ORDER BY " + strings.Join(keys, ", ")
	}

	var take, skip *int

	if node.Kind == SubFirst {
		one := 1
		take = &one
	} else if node.Take > 0 {
		take = &node.Take
	}

	if node.Skip > 0 {
		skip = &node.Skip
	}

	return order + r.dialect.Paging(take, skip), nil
}

// subqueryConditions renders the link to the surrounding row, if the subquery
// comes from a navigation, and then its Where conditions.
func (r *renderer) subqueryConditions(node Subquery, subquerySource source) ([]string, error) {
	var conditions []string

	if !node.IgnoreFilters {
		filter, hasFilter, err := r.queryFilter(r.scope[node.Source].first)
		if err != nil {
			return nil, err
		}

		if hasFilter {
			conditions = append(conditions, filter)
		}
	}

	if node.Via.Name != "" {
		link, err := r.renderNavigation(node, subquerySource)
		if err != nil {
			return nil, err
		}

		conditions = append(conditions, link)
	}

	for _, where := range node.Wheres {
		condition, err := r.render(where)
		if err != nil {
			return nil, err
		}

		conditions = append(conditions, condition)
	}

	return conditions, nil
}

// queryFilter renders the filter of the entity of rows[row]. It says false if the entity has none.
func (r *renderer) queryFilter(row int) (condition string, hasFilter bool, err error) {
	filter := r.rows[row].entity.QueryFilter
	if filter == nil {
		return "", false, nil
	}

	outerScope, outerCaptured := r.scope, r.captured
	defer func() { r.scope, r.captured = outerScope, outerCaptured }()

	condition, err = r.renderBodyAt(*filter, row)

	return condition, true, err
}

func (r *renderer) whereClause(wheres []bound) (string, error) {
	var conditions []string

	if !r.ignoreFilters && (r.derived == nil || !r.derived.wrapsEntity) {
		filter, hasFilter, err := r.queryFilter(0)
		if err != nil {
			return "", err
		}

		if hasFilter {
			conditions = append(conditions, filter)
		}
	}

	for _, where := range wheres {
		condition, err := r.renderBody(where)
		if err != nil {
			return "", err
		}

		conditions = append(conditions, condition)
	}

	if len(conditions) == 0 {
		return "", nil
	}

	return " WHERE " + strings.Join(conditions, " AND "), nil
}

func (r *renderer) orderByClause(orders []order) (string, error) {
	r.windowsAllowed = true
	defer func() { r.windowsAllowed = false }()

	keys := make([]string, len(orders))
	for index, order := range orders {
		key, err := r.renderBody(order.key)
		if err != nil {
			return "", err
		}

		if order.descending {
			key += " DESC"
		}

		keys[index] = key
	}

	if len(keys) == 0 {
		return "", nil
	}

	return " ORDER BY " + strings.Join(keys, ", "), nil
}

// renderNavigation writes the condition that ties the rows of a OneToMany
// field to the row that has it: their foreign key equals its key.
func (r *renderer) renderNavigation(node Subquery, child source) (string, error) {
	owner, found := r.scope[node.Via.Source]
	if !found {
		return "", fmt.Errorf("linq: %s reads a row that is not in scope", node.Via.Name)
	}

	owner, err := r.followPath(owner, node.Via.Path)
	if err != nil {
		return "", err
	}

	ownerType := owner.shape
	if ownerType.Kind() == reflect.Pointer {
		ownerType = ownerType.Elem()
	}

	if _, isMany := collectionTarget(mustField(ownerType, node.Via.Name).Type); !isMany {
		return "", fmt.Errorf("linq: %s.%s is not a OneToMany field", ownerType.Name(), node.Via.Name)
	}

	foreignColumn, err := r.mapping.foreignKeyColumn(ownerType, node.Via.Name)
	if err != nil {
		return "", fmt.Errorf("linq: %w", err)
	}

	ownerRow := r.rows[owner.first]

	keyColumn, err := r.mapping.principalColumn(ownerType, node.Via.Name)
	if err != nil {
		return "", fmt.Errorf("linq: %w", err)
	}

	return "(" + r.quote(child.alias) + "." + r.quote(foreignColumn) + " = " + r.quote(ownerRow.alias) + "." + r.quote(keyColumn) + ")", nil
}

// renderValue sends a value as an argument. In the key of a group it writes a
// number into the SQL instead, which can't carry an injection. Other values
// have no such form, so the key can't hold them.
func (r *renderer) renderValue(value any) (string, error) {
	if !r.inlineNumbers {
		return r.bindArgument(value), nil
	}

	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(reflected.Int(), 10), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.FormatUint(reflected.Uint(), 10), nil
	case reflect.Float32, reflect.Float64:
		number := reflected.Float()
		if math.IsNaN(number) || math.IsInf(number, 0) {
			return "", errors.New("linq: a key of a group can't hold NaN or infinity")
		}

		return strconv.FormatFloat(number, 'f', -1, 64), nil
	}

	return "", fmt.Errorf("linq: a key of a group can only hold numbers besides columns, not %v. Group by a column and keep the calculation in Select", value)
}

// groupByClause writes the key of the groups, which is one column per item of the key.
func (r *renderer) groupByClause(key *bound) (string, error) {
	if key == nil {
		return "", nil
	}

	r.inlineNumbers = true
	defer func() { r.inlineNumbers = false }()

	items := projectionItems(key.body)

	columns := make([]string, len(items))
	for index, item := range items {
		column, err := r.renderBody(bound{body: item.Value, args: key.args, rowType: key.rowType})
		if err != nil {
			return "", err
		}

		// A number alone in GROUP BY is the position of a column, so a key that is a constant, like
		// GroupBy(func(o Order) int { return 0 }), is written as an expression.
		switch item.Value.(type) {
		case Const, Param:
			column = "(" + column + " + 0)"
		}

		columns[index] = column
	}

	return " GROUP BY " + strings.Join(columns, ", "), nil
}

func (r *renderer) havingClause(conditions []bound) (string, error) {
	if len(conditions) == 0 {
		return "", nil
	}

	rendered := make([]string, len(conditions))
	for index, condition := range conditions {
		text, err := r.renderBody(condition)
		if err != nil {
			return "", err
		}

		rendered[index] = text
	}

	return " HAVING " + strings.Join(rendered, " AND "), nil
}

// renderGroupKey writes the expression that GroupBy grouped by. It sits in the
// column list again, and the key's own captured values are the ones it needs.
func (r *renderer) renderGroupKey(node GroupKey) (string, error) {
	if r.groupKey == nil {
		return "", errors.New("linq: g.Key can only be read in a function after GroupBy")
	}

	items := projectionItems(r.groupKey.body)
	_, isStruct := r.groupKey.body.(Projection)

	var chosen Node

	switch {
	case len(node.Path) == 0 && !isStruct:
		chosen = items[0].Value
	case len(node.Path) == 0:
		return "", errors.New("linq: the key of the group has more than one column, read one field of it, like g.Key.UserID")
	case !isStruct:
		return "", fmt.Errorf("linq: the key of the group is one value and has no field %s", node.Path[0])
	default:
		index := slices.IndexFunc(items, func(item ProjectionItem) bool { return item.Field == node.Path[0] })
		if index < 0 {
			return "", fmt.Errorf("linq: the key of the group has no field %s", node.Path[0])
		}

		chosen = items[index].Value
	}

	outerArgs, outerScope := r.captured, r.scope

	r.inlineNumbers = true
	defer func() { r.captured, r.scope, r.inlineNumbers = outerArgs, outerScope, false }()

	return r.renderBodyAt(bound{body: chosen, args: r.groupKey.args, rowType: r.groupKey.rowType}, 0)
}

// renderAggregate writes COUNT, SUM and the others over the rows of the group.
func (r *renderer) renderAggregate(node Aggregate) (string, error) {
	if node.Kind == SubCount {
		return "COUNT(*)", nil
	}

	function, known := aggregateFunctions[node.Kind]
	if !known || node.Selector == nil {
		return "", fmt.Errorf("linq: cannot render the aggregate %d", node.Kind)
	}

	selected, err := r.render(node.Selector)

	return r.aggregateCall(function, selected), err
}

// AverageDialect is a dialect whose AVG of whole numbers loses the fraction, and that writes the
// average of a value in a way that keeps it. MySQL gives a DECIMAL with four digits.
type AverageDialect interface {
	Average(value string) string
}

// aggregateCall writes SUM(value), AVG(value) and the other aggregates.
func (r *renderer) aggregateCall(function, value string) string {
	if average, isAverage := r.dialect.(AverageDialect); isAverage && function == "AVG" {
		return average.Average(value)
	}

	return function + "(" + value + ")"
}

var windowFunctions = map[WindowKind]string{
	WindowRowNumber: "ROW_NUMBER", WindowRank: "RANK", WindowDenseRank: "DENSE_RANK", WindowPercentRank: "PERCENT_RANK",
	WindowNtile: "NTILE", WindowCount: "COUNT", WindowSum: "SUM", WindowAvg: "AVG", WindowMin: "MIN", WindowMax: "MAX",
	WindowLag: "LAG", WindowLead: "LEAD", WindowFirstValue: "FIRST_VALUE", WindowLastValue: "LAST_VALUE",
}

func (r *renderer) renderWindowCall(node WindowCall) (string, error) {
	if !r.windowsAllowed {
		return "", errors.New("linq: a window function can only be in a Select or an OrderBy. To filter by it, Select it first, and use Where after the Select")
	}

	arguments, err := r.windowArguments(node)
	if err != nil {
		return "", err
	}

	over, err := r.windowOver(node)
	if err != nil {
		return "", err
	}

	return r.aggregateCall(windowFunctions[node.Kind], arguments) + " OVER (" + over + ")", nil
}

func (r *renderer) windowArguments(node WindowCall) (string, error) {
	var parts []string

	if node.Arg != nil {
		value, err := r.render(node.Arg)
		if err != nil {
			return "", err
		}

		parts = append(parts, value)
	}

	switch {
	case node.Kind == WindowCount:
		parts = append(parts, "*")
	case node.Number != nil:
		number, err := r.inlinedNumber(node.Number)
		if err != nil {
			return "", err
		}

		parts = append(parts, number)
	}

	return strings.Join(parts, ", "), nil
}

func (r *renderer) windowOver(node WindowCall) (string, error) {
	var over []string

	if len(node.Partition) > 0 {
		keys := make([]string, len(node.Partition))

		for index, partition := range node.Partition {
			key, err := r.render(partition)
			if err != nil {
				return "", err
			}

			keys[index] = key
		}

		over = append(over, "PARTITION BY "+strings.Join(keys, ", "))
	}

	if len(node.Order) > 0 {
		keys := make([]string, len(node.Order))

		for index, order := range node.Order {
			key, err := r.render(order.Key)
			if err != nil {
				return "", err
			}

			if order.Descending {
				key += " DESC"
			}

			keys[index] = key
		}

		over = append(over, "ORDER BY "+strings.Join(keys, ", "))
	}

	if node.Frame != nil {
		from, err := r.frameEdge(node.Frame.From)
		if err != nil {
			return "", err
		}

		to, err := r.frameEdge(node.Frame.To)
		if err != nil {
			return "", err
		}

		unit, err := r.frameUnit(node.Frame.Mode)
		if err != nil {
			return "", err
		}

		over = append(over, unit+" BETWEEN "+from+" AND "+to)
	}

	return strings.Join(over, " "), nil
}

// GroupsFrameDialect is a dialect that has GROUPS frames in a window, which MySQL doesn't.
type GroupsFrameDialect interface {
	GroupsFrames() bool
}

func (r *renderer) frameUnit(mode FrameMode) (string, error) {
	switch mode {
	case FrameRange:
		return "RANGE", nil
	case FrameGroups:
		if dialect, canGroup := r.dialect.(GroupsFrameDialect); !canGroup || !dialect.GroupsFrames() {
			return "", errors.New("linq: this database has no GROUPS frame in a window. Use Rows or Range")
		}

		return "GROUPS", nil
	}

	return "ROWS", nil
}

func (r *renderer) frameEdge(edge FrameEdge) (string, error) {
	switch edge.Kind {
	case FrameUnboundedPreceding:
		return "UNBOUNDED PRECEDING", nil
	case FrameCurrentRow:
		return "CURRENT ROW", nil
	case FrameUnboundedFollowing:
		return "UNBOUNDED FOLLOWING", nil
	case FramePreceding, FrameFollowing:
		number, err := r.inlinedNumber(edge.Offset)
		if err != nil {
			return "", err
		}

		if edge.Kind == FramePreceding {
			return number + " PRECEDING", nil
		}

		return number + " FOLLOWING", nil
	}

	return "", fmt.Errorf("linq: unknown end of a frame %d", edge.Kind)
}

// inlinedNumber writes a whole number into the SQL. The offset of a frame and the
// count of NTILE can't be arguments on MySQL.
func (r *renderer) inlinedNumber(node Node) (string, error) {
	var value any

	switch node := node.(type) {
	case Const:
		value = node.Value
	case Param:
		value = r.captured[node.Index]
	default:
		return "", errors.New("linq: a number of a window function must be a constant or a variable, not a column")
	}

	number := reflect.ValueOf(value)
	if !number.IsValid() || !number.CanInt() || number.Int() < 0 {
		return "", fmt.Errorf("linq: a number of a window function must be a whole number from 0 up, got %v", value)
	}

	return strconv.FormatInt(number.Int(), 10), nil
}

// renderPatternLike writes linq.Like. The pattern is the text of the caller, so
// its wildcards work, and ! escapes them.
func (r *renderer) renderPatternLike(node Call) (string, error) {
	operand, err := r.render(node.Args[0])
	if err != nil {
		return "", err
	}

	pattern, err := r.render(node.Args[1])
	if err != nil {
		return "", err
	}

	return "(" + operand + " LIKE " + pattern + " ESCAPE '" + likeEscape + "')", nil
}

// renderCaseInsensitiveLike lowers both sides, because the case of a plain LIKE follows the
// collation of the column on MySQL and is fixed on the other databases.
func (r *renderer) renderCaseInsensitiveLike(node Call) (string, error) {
	operand, err := r.render(node.Args[0])
	if err != nil {
		return "", err
	}

	pattern, err := r.render(node.Args[1])
	if err != nil {
		return "", err
	}

	return "(LOWER(" + operand + ") LIKE LOWER(" + pattern + ") ESCAPE '" + likeEscape + "')", nil
}

func (r *renderer) renderDialectCall(node DialectCall) (string, error) {
	arguments := make([]string, len(node.Args))

	for index, argument := range node.Args {
		rendered, err := r.render(argument)
		if err != nil {
			return "", err
		}

		arguments[index] = rendered
	}

	if render, registered := r.functions[node.Package+"."+node.Name]; registered {
		return render(arguments), nil
	}

	if dialect, hasFunctions := r.dialect.(FunctionDialect); hasFunctions {
		if sql, known := dialect.RenderFunction(node.Package, node.Name, arguments); known {
			return sql, nil
		}
	}

	return "", fmt.Errorf("linq: %s.%s has no SQL for this database. The functions of linqpq only work on PostgreSQL. For your own, give the dialect a RenderFunction or use linq.WithFunction", node.Package, node.Name)
}

func (r *renderer) jsonDialect() (JSONDialect, error) {
	dialect, canRead := r.dialect.(JSONDialect)
	if !canRead {
		return nil, errors.New("linq: this dialect can't read inside a JSON column")
	}

	return dialect, nil
}

func (r *renderer) renderJSONAccess(node JSONAccess) (string, error) {
	dialect, err := r.jsonDialect()
	if err != nil {
		return "", err
	}

	column, err := r.render(node.Column)
	if err != nil {
		return "", err
	}

	path := make([]JSONPathElement, len(node.Steps))

	for index, step := range node.Steps {
		element, err := r.jsonPathElement(step)
		if err != nil {
			return "", err
		}

		path[index] = element
	}

	return dialect.JSONValue(column, path, node.Leaf, r.bindArgument), nil
}

func (r *renderer) jsonPathElement(step JSONStep) (JSONPathElement, error) {
	if step.Key == nil {
		return JSONPathElement{Key: step.Name}, nil
	}

	var value any

	switch key := step.Key.(type) {
	case Const:
		value = key.Value
	case Param:
		value = r.captured[key.Index]
	default:
		return JSONPathElement{}, errors.New("linq: a key inside a JSON field must be a constant or a variable, not a column")
	}

	reflected := reflect.ValueOf(value)

	switch {
	case step.IsIndex && reflected.IsValid() && reflected.CanInt() && reflected.Int() >= 0:
		return JSONPathElement{Index: int(reflected.Int()), IsIndex: true}, nil
	case !step.IsIndex && reflected.IsValid() && reflected.Kind() == reflect.String:
		return JSONPathElement{Key: reflected.String()}, nil
	case !step.IsIndex && reflected.IsValid() && reflected.CanInt():
		return JSONPathElement{Key: strconv.FormatInt(reflected.Int(), 10)}, nil
	}

	return JSONPathElement{}, fmt.Errorf("linq: %v can't be a key inside a JSON field", value)
}

// renderJSONContains writes linq.JSONContains. The candidate is encoded as JSON.
func (r *renderer) renderJSONContains(node Call) (string, error) {
	dialect, canContain := r.dialect.(JSONContainsDialect)
	if !canContain {
		return "", errors.New("linq: this dialect can't test whether a JSON column contains a document")
	}

	column, err := r.render(node.Args[0])
	if err != nil {
		return "", err
	}

	var candidate any

	switch argument := node.Args[1].(type) {
	case Const:
		candidate = argument.Value
	case Param:
		candidate = r.captured[argument.Index]
	default:
		return "", errors.New("linq: the document of JSONContains must be a value, not a column")
	}

	return dialect.JSONContains(column, r.bindArgument(jsonValue{candidate})), nil
}
