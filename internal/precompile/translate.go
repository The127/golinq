package precompile

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/constant"
	"go/format"
	"go/token"
	"go/types"
	"reflect"
	"slices"
	"strings"
)

// The values are the names of constants in package linq.
var binaryOperators = map[token.Token]string{
	token.EQL: "OpEqual", token.NEQ: "OpNotEqual", token.LSS: "OpLess", token.LEQ: "OpLessOrEqual",
	token.GTR: "OpGreater", token.GEQ: "OpGreaterOrEqual", token.LAND: "OpAnd", token.LOR: "OpOr",
	token.ADD: "OpAdd", token.SUB: "OpSubtract", token.MUL: "OpMultiply", token.QUO: "OpDivide", token.REM: "OpModulo",
}

var stringFunctions = map[string]string{
	"Contains": "FuncContains", "HasPrefix": "FuncHasPrefix", "HasSuffix": "FuncHasSuffix",
	"ToLower": "FuncToLower", "ToUpper": "FuncToUpper", "ReplaceAll": "FuncReplace",
}

// subqueryKinds maps the terminal methods of linq.Query inside a lambda to constants of package linq.
var subqueryKinds = map[string]string{
	"Any": "SubAny", "Count": "SubCount", "Sum": "SubSum", "Avg": "SubAvg", "Min": "SubMin", "Max": "SubMax", "Contains": "SubIn", "FirstValue": "SubFirst",
}

// translator turns the body of one lambda into Go source that builds the
// linq.Node tree. Every part of the body that doesn't use a row is captured as
// an argument and evaluated by Go itself when the query is built.
type translator struct {
	fileSet *token.FileSet
	info    *types.Info
	// typeNames writes the types in the generated code.
	typeNames types.Qualifier
	qualifier string
	// sources maps each parameter of a lambda to the row it reads. The
	// outermost parameter is source 0 and every subquery adds one.
	sources    map[types.Object]int
	nextSource int
	captures   []string
}

// newTranslator reads a lambda. Its parameters are sources 0, 1 and so on.
// Subqueries get the numbers after them.
func newTranslator(fileSet *token.FileSet, info *types.Info, typeNames types.Qualifier, qualifier string, lambda *ast.FuncLit) *translator {
	t := &translator{fileSet: fileSet, info: info, typeNames: typeNames, qualifier: qualifier, sources: map[types.Object]int{}}

	for _, field := range lambda.Type.Params.List {
		for _, name := range field.Names {
			t.sources[info.Defs[name]] = t.nextSource
			t.nextSource++
		}
	}

	return t
}

// translateBody returns the node source and the source of the captured values.
func (t *translator) translateBody(lambda *ast.FuncLit) (nodeSource, argsSource string, err error) {
	nodeSource, err = t.lambdaNode(lambda, true)
	if err != nil {
		return "", "", err
	}

	argsSource = "nil"
	if len(t.captures) > 0 {
		argsSource = "func() []any { return []any{" + strings.Join(t.captures, ", ") + "} }"
	}

	return nodeSource, argsSource, nil
}

// lambdaNode reads a lambda body: one return, or if and switch statements that all end in a return. A single return can be a struct literal if
// the function is a Select.
func (t *translator) lambdaNode(lambda *ast.FuncLit, allowStruct bool) (string, error) {
	statements := lambda.Body.List

	if len(statements) == 1 {
		if returned, isReturn := statements[0].(*ast.ReturnStmt); isReturn {
			if len(returned.Results) != 1 {
				return "", t.errorf(returned, "a lambda must return exactly one value")
			}

			if literal, isLiteral := returned.Results[0].(*ast.CompositeLit); isLiteral && allowStruct {
				return t.projection(literal)
			}
		}
	}

	return t.blockNode(statements, lambda.Body)
}

// blockNode reads statements that end in a return on every path. An if or a switch becomes a CASE.
// The enclosing node is where an error points to when there are no statements.
func (t *translator) blockNode(statements []ast.Stmt, enclosing ast.Node) (string, error) {
	if len(statements) == 0 {
		return "", t.errorf(enclosing, "every path of a lambda must end in a return")
	}

	switch first := statements[0].(type) {
	case *ast.ReturnStmt:
		if len(first.Results) != 1 {
			return "", t.errorf(first, "a lambda must return exactly one value")
		}

		if _, isLiteral := first.Results[0].(*ast.CompositeLit); isLiteral && len(statements) == 1 {
			return "", t.errorf(first, "an if or a switch returns a value, not a struct. Return a value in each branch and build the struct after, or use one return with the struct")
		}

		return t.node(first.Results[0])
	case *ast.IfStmt:
		return t.ifNode(first, statements[1:])
	case *ast.SwitchStmt:
		return t.switchNode(first, statements[1:])
	}

	return "", t.errorf(statements[0], "a lambda body is one return statement, or if and switch statements that all end in a return")
}

func (t *translator) caseNode(whens []string, otherwise string) string {
	return fmt.Sprintf("%s.Choice{Whens: []%s.ChoiceWhen{%s}, Else: %s}", t.qualifier, t.qualifier, strings.Join(whens, ", "), otherwise)
}

func (t *translator) caseWhen(condition, result string) string {
	return fmt.Sprintf("{Condition: %s, Result: %s}", condition, result)
}

// ifNode reads if cond { ... } with or without else. Without else, the statements after it are the else.
func (t *translator) ifNode(statement *ast.IfStmt, following []ast.Stmt) (string, error) {
	if statement.Init != nil {
		return "", t.errorf(statement, "an if of a lambda can't declare a variable in its head")
	}

	condition, err := t.node(statement.Cond)
	if err != nil {
		return "", err
	}

	result, err := t.blockNode(statement.Body.List, statement.Body)
	if err != nil {
		return "", err
	}

	var otherwise string

	switch branch := statement.Else.(type) {
	case nil:
		otherwise, err = t.blockNode(following, statement)
	case *ast.BlockStmt:
		otherwise, err = t.blockNode(branch.List, branch)
	case *ast.IfStmt:
		otherwise, err = t.blockNode([]ast.Stmt{branch}, branch)
	}

	if err != nil {
		return "", err
	}

	return t.caseNode([]string{t.caseWhen(condition, result)}, otherwise), nil
}

// switchNode reads a switch with or without a tag. Each case ends in a return. Without a default, the
// statements after the switch are the else.
func (t *translator) switchNode(statement *ast.SwitchStmt, following []ast.Stmt) (string, error) {
	if statement.Init != nil {
		return "", t.errorf(statement, "a switch of a lambda can't declare a variable in its head")
	}

	var (
		whens     []string
		otherwise string
		hasElse   bool
	)

	for _, statement2 := range statement.Body.List {
		clause := statement2.(*ast.CaseClause)

		result, err := t.blockNode(clause.Body, clause)
		if err != nil {
			return "", err
		}

		if clause.List == nil {
			otherwise, hasElse = result, true
			continue
		}

		conditions := make([]string, len(clause.List))

		for index, expression := range clause.List {
			if conditions[index], err = t.switchCondition(statement.Tag, expression); err != nil {
				return "", err
			}
		}

		condition := conditions[0]
		for _, next := range conditions[1:] {
			condition = fmt.Sprintf("%s.Binary{Op: %s.OpOr, Left: %s, Right: %s}", t.qualifier, t.qualifier, condition, next)
		}

		whens = append(whens, t.caseWhen(condition, result))
	}

	if !hasElse {
		var err error
		if otherwise, err = t.blockNode(following, statement); err != nil {
			return "", err
		}
	}

	if len(whens) == 0 {
		return otherwise, nil
	}

	return t.caseNode(whens, otherwise), nil
}

// switchCondition is the condition of one value of a case. With a tag, it is tag == value.
func (t *translator) switchCondition(tag, expression ast.Expr) (string, error) {
	if tag == nil {
		return t.node(expression)
	}

	left, err := t.node(tag)
	if err != nil {
		return "", err
	}

	right, err := t.node(expression)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("%s.Binary{Op: %s.OpEqual, Left: %s, Right: %s}", t.qualifier, t.qualifier, left, right), nil
}

func (t *translator) projection(literal *ast.CompositeLit) (string, error) {
	items := make([]string, len(literal.Elts))
	for index, element := range literal.Elts {
		keyed, isKeyed := element.(*ast.KeyValueExpr)
		if !isKeyed {
			return "", t.errorf(element, "a projection needs keyed fields, like Name: u.Name")
		}

		value, err := t.node(keyed.Value)
		if err != nil {
			return "", err
		}

		items[index] = fmt.Sprintf("{Field: %q, Value: %s}", keyed.Key.(*ast.Ident).Name, value)
	}

	return fmt.Sprintf("%s.Projection{Items: []%s.ProjectionItem{%s}}", t.qualifier, t.qualifier, strings.Join(items, ", ")), nil
}

func (t *translator) node(expr ast.Expr) (string, error) {
	expr = ast.Unparen(expr)
	if identifier, isIdentifier := expr.(*ast.Ident); isIdentifier {
		if _, isNil := t.info.Uses[identifier].(*types.Nil); isNil {
			return t.qualifier + ".Const{}", nil
		}
	}

	if !t.readsRows(expr) {
		return t.capture(expr)
	}

	if identifier, isIdentifier := expr.(*ast.Ident); isIdentifier {
		// The parameter itself is the row, which is a single value after a Select of one.
		return fmt.Sprintf("%s.Field{Source: %d}", t.qualifier, t.sources[t.info.Uses[identifier]]), nil
	}

	if access, isAccess, err := t.jsonAccess(expr); isAccess || err != nil {
		return access, err
	}

	switch expr := expr.(type) {
	case *ast.SelectorExpr:
		return t.field(expr)
	case *ast.BinaryExpr:
		return t.binary(expr)
	case *ast.StarExpr:
		// *u.Email reads a column that may be NULL, like &u.Email does. SQL needs nothing for it, and
		// a comparison with NULL is not true, where Go would panic.
		return t.node(expr.X)
	case *ast.UnaryExpr:
		if expr.Op == token.AND {
			// &p.Right.Total reads a column that may be NULL. The address is how
			// the result says so, and SQL needs nothing for it.
			return t.node(expr.X)
		}

		if expr.Op == token.SUB {
			return t.negation(expr)
		}

		if expr.Op != token.NOT {
			return "", t.errorf(expr, "unsupported operator %s", expr.Op)
		}

		operand, err := t.node(expr.X)

		return fmt.Sprintf("%s.Not{Operand: %s}", t.qualifier, operand), err
	case *ast.CallExpr:
		return t.call(expr)
	}

	return "", t.errorf(expr, "unsupported expression %T", expr)
}

// readsRows tells whether an expression has to become SQL. That is the case
// if it uses a lambda parameter or calls a method that starts or continues a
// subquery. Anything else, like a call on a Predicate, Go can evaluate when
// the query is built.
func (t *translator) readsRows(expr ast.Expr) bool {
	found := false

	ast.Inspect(expr, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.Ident:
			_, isParameter := t.sources[t.info.Uses[node]]
			found = found || isParameter
		case *ast.CallExpr:
			found = found || t.isSubqueryCall(node) || t.isSQLFunction(node)
		}

		return !found
	})

	return found
}

// isSQLFunction tells whether a call is linq.Like or a function of a package like
// linqpq, which only exist as SQL. Go can't run them, also if they don't use a row.
func (t *translator) isSQLFunction(call *ast.CallExpr) bool {
	if function := t.linqFunction(call); function != nil {
		return receiverName(function) == "" && (function.Name() == "Like" || function.Name() == "ILike" || function.Name() == "JSONContains")
	}

	if selector, isSelector := ast.Unparen(call.Fun).(*ast.SelectorExpr); isSelector {
		if function, isFunction := t.info.Uses[selector.Sel].(*types.Func); isFunction && function.Pkg() != nil {
			return sqlFunctionPackage(function) != ""
		}
	}

	return false
}

func (t *translator) linqFunction(call *ast.CallExpr) *types.Func {
	return calledLinqFunction(t.info, call)
}

// isSubqueryCall tells whether a call is a method of Query or DB,
// which inside a lambda make up a subquery.
func (t *translator) isSubqueryCall(call *ast.CallExpr) bool {
	function := t.linqFunction(call)
	if function == nil {
		return false
	}

	switch receiverName(function) {
	case "Query", "DB", "OneToMany", "Window":
		return true
	}

	return false
}

func (t *translator) capture(expr ast.Expr) (string, error) {
	var source bytes.Buffer
	if err := format.Node(&source, t.fileSet, expr); err != nil {
		return "", err
	}

	t.captures = append(t.captures, source.String())

	return fmt.Sprintf("%s.Param{Index: %d}", t.qualifier, len(t.captures)-1), nil
}

func (t *translator) field(selector *ast.SelectorExpr) (string, error) {
	if path, isKey, err := t.groupKeyPath(selector); isKey || err != nil {
		if err != nil {
			return "", err
		}

		if len(path) == 0 {
			return t.qualifier + ".GroupKey{}", nil
		}

		return fmt.Sprintf("%s.GroupKey{Path: %s}", t.qualifier, t.pathSource(path)), nil
	}

	selection := t.info.Selections[selector]
	if selection == nil || selection.Kind() != types.FieldVal {
		return "", t.errorf(selector, "only fields of a lambda parameter are supported")
	}

	source, path, err := t.rowPath(selector.X)
	if err != nil {
		return "", err
	}

	if len(path) == 0 {
		return fmt.Sprintf("%s.Field{Source: %d, Name: %q}", t.qualifier, source, selector.Sel.Name), nil
	}

	return fmt.Sprintf("%s.Field{Source: %d, Path: %s, Name: %q}", t.qualifier, source, t.pathSource(path), selector.Sel.Name), nil
}

// groupKeyPath reads g.Key and g.Key.UserID, where g is the Group that a function
// after GroupBy takes. The path is the field of the key that was read.
func (t *translator) groupKeyPath(expr ast.Expr) (path []string, isKey bool, err error) {
	selector, isSelector := ast.Unparen(expr).(*ast.SelectorExpr)
	if !isSelector {
		return nil, false, nil
	}

	if selector.Sel.Name == "Key" && isLinqType(t.info.TypeOf(selector.X), "Group") {
		return nil, true, nil
	}

	parent, parentIsKey, _ := t.groupKeyPath(selector.X)
	if !parentIsKey {
		return nil, false, nil
	}

	if len(parent) > 0 {
		return nil, true, t.errorf(selector, "the key of a group is flat, read one of its fields like g.Key.UserID")
	}

	return []string{selector.Sel.Name}, true, nil
}

// groupAggregate reads g.Count(), g.Sum(func(o Order) int { return o.Total }) and
// the like. The function reads one row of the group, like the one of a subquery.
func (t *translator) groupAggregate(call *ast.CallExpr, function *types.Func) (string, error) {
	kind, known := subqueryKinds[function.Name()]
	if !known || function.Name() == "Any" || function.Name() == "Contains" || function.Name() == "FirstValue" {
		return "", t.errorf(call, "a group has Count, Sum, Avg, Min and Max")
	}

	if function.Name() == "Count" {
		return fmt.Sprintf("%s.Aggregate{Kind: %s.SubCount}", t.qualifier, t.qualifier), nil
	}

	lambda, isLiteral := call.Args[0].(*ast.FuncLit)
	if !isLiteral {
		return "", t.errorf(call.Args[0], "pass a function literal to %s", function.Name())
	}

	// The row of the function is the row of the group, so it is source 0 as well.
	for _, field := range lambda.Type.Params.List {
		for _, name := range field.Names {
			t.sources[t.info.Defs[name]] = 0
		}
	}

	selector, err := t.lambdaNode(lambda, false)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("%s.Aggregate{Kind: %s.%s, Selector: %s}", t.qualifier, t.qualifier, kind, selector), nil
}

// rowPath reads an expression like p.Left.Right. The root is a lambda
// parameter, and every field after it is the Left or Right side of a Pair.
func (t *translator) rowPath(expr ast.Expr) (source int, path []string, err error) {
	expr = ast.Unparen(expr)
	switch expr := expr.(type) {
	case *ast.Ident:
		source, isParameter := t.sources[t.info.Uses[expr]]
		if !isParameter {
			return 0, nil, t.errorf(expr, "only fields of a lambda parameter are supported")
		}

		return source, nil, nil
	case *ast.SelectorExpr:
		selection := t.info.Selections[expr]
		if selection == nil || selection.Kind() != types.FieldVal || (!isPair(selection.Recv()) && !isLinqType(selection.Recv(), "ManyToOne") && !isLinqType(selection.Obj().Type(), "ManyToOne")) {
			return 0, nil, t.errorf(expr, "only the fields Left and Right of a joined row and the Row of a ManyToOne field can be followed, like p.Right.Total or o.User.Row.Age")
		}

		source, path, err = t.rowPath(expr.X)

		return source, append(path, expr.Sel.Name), err
	}

	return 0, nil, t.errorf(expr, "only fields of a lambda parameter are supported")
}

func (t *translator) pathSource(path []string) string {
	quoted := make([]string, len(path))
	for index, name := range path {
		quoted[index] = fmt.Sprintf("%q", name)
	}

	return "[]string{" + strings.Join(quoted, ", ") + "}"
}

// isPair tells whether a type is linq.Pair, after a join.
func isPair(t types.Type) bool { return isLinqType(t, "Pair") }

// isLinqType tells whether a type is the named generic type of package linq, or a pointer to it.
func isLinqType(t types.Type, name string) bool {
	if pointer, isPointer := t.(*types.Pointer); isPointer {
		t = pointer.Elem()
	}

	named, isNamed := types.Unalias(t).(*types.Named)

	return isNamed && named.Obj().Name() == name && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == linqPackagePath
}

// absence reads "p.Right == nil" and "p.Right != nil", which ask whether a left join found a row.
func (t *translator) absence(expr *ast.BinaryExpr) (string, bool, error) {
	if expr.Op != token.EQL && expr.Op != token.NEQ {
		return "", false, nil
	}

	operand := ast.Unparen(expr.X)
	if t.isNil(expr.X) {
		operand = ast.Unparen(expr.Y)
	} else if !t.isNil(expr.Y) {
		return "", false, nil
	}

	selector, isSelector := operand.(*ast.SelectorExpr)
	if !isSelector || t.info.Selections[selector] == nil || !isPair(t.info.Selections[selector].Recv()) {
		return "", false, nil
	}

	source, path, err := t.rowPath(selector.X)
	if err != nil {
		return "", true, err
	}

	node := fmt.Sprintf("%s.Absent{Source: %d, Path: %s}", t.qualifier, source, t.pathSource(append(path, selector.Sel.Name)))
	if expr.Op == token.NEQ {
		node = fmt.Sprintf("%s.Not{Operand: %s}", t.qualifier, node)
	}

	return node, true, nil
}

func (t *translator) isNil(expr ast.Expr) bool {
	identifier, isIdentifier := ast.Unparen(expr).(*ast.Ident)
	if !isIdentifier {
		return false
	}

	_, isNil := t.info.Uses[identifier].(*types.Nil)

	return isNil
}

func (t *translator) binary(expr *ast.BinaryExpr) (string, error) {
	if absent, isAbsence, err := t.absence(expr); isAbsence {
		return absent, err
	}

	operator, supported := binaryOperators[expr.Op]
	if !supported {
		return "", t.errorf(expr, "unsupported operator %s", expr.Op)
	}

	if basic, isBasic := t.info.TypeOf(expr).Underlying().(*types.Basic); isBasic && expr.Op == token.ADD && basic.Info()&types.IsString != 0 {
		operator = "OpConcat"
	}

	if basic, isBasic := t.info.TypeOf(expr).Underlying().(*types.Basic); isBasic && expr.Op == token.QUO && basic.Info()&types.IsInteger != 0 {
		operator = "OpIntDivide"
	}

	left, err := t.node(expr.X)
	if err != nil {
		return "", err
	}

	right, err := t.node(expr.Y)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("%s.Binary{Op: %s.%s, Left: %s, Right: %s}", t.qualifier, t.qualifier, operator, left, right), nil
}

// negation reads -x as 0 - x, which needs no node of its own.
func (t *translator) negation(expr *ast.UnaryExpr) (string, error) {
	operand, err := t.node(expr.X)
	if err != nil {
		return "", err
	}

	zero := "0"
	if basic, isBasic := t.info.TypeOf(expr).Underlying().(*types.Basic); isBasic && basic.Info()&types.IsFloat != 0 {
		zero = "0.0"
	}

	return fmt.Sprintf("%s.Binary{Op: %s.OpSubtract, Left: %s.Const{Value: %s}, Right: %s}", t.qualifier, t.qualifier, t.qualifier, zero, operand), nil
}

// conversion reads float64(x), int(x) and the like, where x is a number. A conversion to a type with the same
// underlying type, like Status(code), is no change in SQL.
func (t *translator) conversion(expr *ast.CallExpr) (string, bool, error) {
	if len(expr.Args) != 1 || !t.info.Types[expr.Fun].IsType() {
		return "", false, nil
	}

	target, source := t.info.TypeOf(expr), t.info.TypeOf(expr.Args[0])
	if types.Identical(target.Underlying(), source.Underlying()) {
		converted, err := t.node(expr.Args[0])

		return converted, true, err
	}

	targetBasic, isTargetBasic := target.Underlying().(*types.Basic)
	sourceBasic, isSourceBasic := source.Underlying().(*types.Basic)

	if !isTargetBasic || !isSourceBasic || targetBasic.Info()&types.IsNumeric == 0 || sourceBasic.Info()&types.IsNumeric == 0 {
		return "", false, nil
	}

	operand, err := t.node(expr.Args[0])
	if err != nil {
		return "", true, err
	}

	switch {
	case targetBasic.Info()&types.IsFloat != 0 && sourceBasic.Info()&types.IsFloat != 0,
		targetBasic.Info()&types.IsInteger != 0 && sourceBasic.Info()&types.IsInteger != 0:
		return operand, true, nil
	case targetBasic.Info()&types.IsFloat != 0:
		return fmt.Sprintf("%s.Cast{Operand: %s, To: %s.CastFloat}", t.qualifier, operand, t.qualifier), true, nil
	}

	return fmt.Sprintf("%s.Cast{Operand: %s, To: %s.CastInteger}", t.qualifier, operand, t.qualifier), true, nil
}

func (t *translator) call(expr *ast.CallExpr) (string, error) {
	if converted, isConversion, err := t.conversion(expr); isConversion {
		return converted, err
	}

	if function := t.linqFunction(expr); function != nil {
		if receiverName(function) == "" && function.Name() == "Like" {
			return t.stringCall(expr, "FuncLike")
		}

		if receiverName(function) == "" && function.Name() == "ILike" {
			return t.stringCall(expr, "FuncILike")
		}

		if receiverName(function) == "" && function.Name() == "JSONContains" {
			return t.stringCall(expr, "FuncJSONContains")
		}

		switch receiverName(function) {
		case "Group":
			return t.groupAggregate(expr, function)
		case "Window":
			return t.windowCall(expr, function)
		}

		return t.subquery(expr, function)
	}

	if length, isLength, err := t.textLength(expr); isLength {
		return length, err
	}

	var function *types.Func
	if selector, isSelector := expr.Fun.(*ast.SelectorExpr); isSelector {
		function, _ = t.info.Uses[selector.Sel].(*types.Func)
	}

	if function == nil || function.Pkg() == nil {
		return "", t.errorf(expr, "unsupported call, only some functions of the strings and slices packages are known")
	}

	switch {
	case sqlFunctionPackage(function) != "":
		return t.dialectCall(expr, sqlFunctionPackage(function), function.Name())
	case function.Pkg().Path() == "strings" && function.Name() == "Replace":
		return t.replaceCall(expr)
	case function.Pkg().Path() == "time" && timeParts[function.Name()] != "" && receiverIsTime(function):
		return t.timePart(expr, timeParts[function.Name()])
	case function.Pkg().Path() == "math" && function.Name() == "Abs":
		return t.stringCall(expr, "FuncAbs")
	case function.Pkg().Path() == "strings" && stringFunctions[function.Name()] != "":
		return t.stringCall(expr, stringFunctions[function.Name()])
	case function.Pkg().Path() == "slices" && function.Name() == "Contains":
		return t.sliceContains(expr)
	case function.Pkg().Path() == "time" && timeComparisons[function.Name()] != "" && receiverIsTime(function):
		return t.timeComparison(expr, timeComparisons[function.Name()])
	}

	return "", t.errorf(expr, "unsupported call, only some functions of the strings and slices packages are known")
}

// timeParts maps the methods of time.Time that read a part of the time to functions of package linq.
var timeParts = map[string]string{
	"Year": "FuncYear", "Month": "FuncMonth", "Day": "FuncDay", "Hour": "FuncHour", "Minute": "FuncMinute", "Second": "FuncSecond",
}

// timePart reads t.Year() and the like, where t is the receiver.
func (t *translator) timePart(expr *ast.CallExpr, function string) (string, error) {
	operand, err := t.node(expr.Fun.(*ast.SelectorExpr).X)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("%s.Call{Func: %s.%s, Args: []%s.Node{%s}}", t.qualifier, t.qualifier, function, t.qualifier, operand), nil
}

// timeComparisons maps the methods of time.Time that compare two times to their operators.
var timeComparisons = map[string]string{"After": "OpGreater", "Before": "OpLess", "Equal": "OpEqual"}

func receiverIsTime(function *types.Func) bool {
	receiver := function.Type().(*types.Signature).Recv()
	if receiver == nil {
		return false
	}

	named, isNamed := types.Unalias(receiver.Type()).(*types.Named)

	return isNamed && named.Obj().Name() == "Time"
}

// timeComparison reads a.After(b), a.Before(b) and a.Equal(b), where a is the receiver.
func (t *translator) timeComparison(expr *ast.CallExpr, operator string) (string, error) {
	selector := expr.Fun.(*ast.SelectorExpr)

	left, err := t.node(selector.X)
	if err != nil {
		return "", err
	}

	right, err := t.node(expr.Args[0])
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("%s.Binary{Op: %s.%s, Left: %s, Right: %s}", t.qualifier, t.qualifier, operator, left, right), nil
}

// textLength reads len(text), which counts bytes, and utf8.RuneCountInString(text), which counts characters.
func (t *translator) textLength(expr *ast.CallExpr) (string, bool, error) {
	if len(expr.Args) != 1 {
		return "", false, nil
	}

	function := "FuncCharLength"

	switch called := ast.Unparen(expr.Fun).(type) {
	case *ast.Ident:
		builtin, isBuiltin := t.info.Uses[called].(*types.Builtin)
		if !isBuiltin || builtin.Name() != "len" {
			return "", false, nil
		}

		function = "FuncByteLength"
	case *ast.SelectorExpr:
		used, isFunction := t.info.Uses[called.Sel].(*types.Func)
		if !isFunction || used.Pkg() == nil || used.Pkg().Path() != "unicode/utf8" || used.Name() != "RuneCountInString" {
			return "", false, nil
		}
	default:
		return "", false, nil
	}

	if basic, isBasic := t.info.TypeOf(expr.Args[0]).Underlying().(*types.Basic); !isBasic || basic.Info()&types.IsString == 0 {
		return "", false, nil
	}

	call, err := t.stringCall(expr, function)

	return call, true, err
}

// replaceCall reads strings.Replace(text, old, new, -1). Databases replace every match, so a count
// that limits the replacements can't be written.
func (t *translator) replaceCall(expr *ast.CallExpr) (string, error) {
	if len(expr.Args) != 4 {
		return "", t.errorf(expr, "unsupported call")
	}

	count := t.info.Types[expr.Args[3]].Value
	if count == nil || count.String() != "-1" {
		return "", t.errorf(expr, "strings.Replace replaces every match in SQL, so the count must be the constant -1. Use strings.ReplaceAll")
	}

	return t.stringCall(&ast.CallExpr{Fun: expr.Fun, Args: expr.Args[:3]}, "FuncReplace")
}

func (t *translator) stringCall(expr *ast.CallExpr, function string) (string, error) {
	arguments := make([]string, len(expr.Args))
	for index, argument := range expr.Args {
		translated, err := t.node(argument)
		if err != nil {
			return "", err
		}

		arguments[index] = translated
	}

	return fmt.Sprintf("%s.Call{Func: %s.%s, Args: []%s.Node{%s}}",
		t.qualifier, t.qualifier, function, t.qualifier, strings.Join(arguments, ", ")), nil
}

func (t *translator) sliceContains(expr *ast.CallExpr) (string, error) {
	if t.readsRows(expr.Args[0]) {
		return "", t.errorf(expr.Args[0], "the slice of slices.Contains must not depend on a lambda parameter")
	}

	list, err := t.capture(expr.Args[0])
	if err != nil {
		return "", err
	}

	value, err := t.node(expr.Args[1])
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("%s.InList{Value: %s, List: %s}", t.qualifier, value, list), nil
}

// subquery translates the end of a chain like
// db.Source[Order]().Where(...).Any().
func (t *translator) subquery(call *ast.CallExpr, function *types.Func) (string, error) {
	kind, isTerminal := subqueryKinds[function.Name()]

	terminalReceiver := receiverName(function)
	if !isTerminal || (terminalReceiver != "Query" && terminalReceiver != "OneToMany") {
		return "", t.errorf(call, "%s can't be used inside a lambda, a subquery ends with Any, Count, Sum, Avg, Min, Max, Select(...).Contains or Select(...).FirstValue", function.Name())
	}

	chain, err := t.subqueryRows(methodReceiver(call))
	if err != nil {
		return "", err
	}

	entityType, predicates, projection, navigation := chain.entityType, chain.predicates, chain.projection, chain.link

	if function.Name() == "FirstValue" && chain.take > 0 {
		return "", t.errorf(call, "FirstValue takes one row, so leave out Take")
	}

	if function.Name() == "FirstValue" && (projection == nil || len(chain.orders) == 0) {
		return "", t.errorf(call, "FirstValue needs an OrderBy and a Select before it, because without them the first row and its value are not defined")
	}

	// Any and Count may take a condition, which is one more Where. After Skip or Take it would
	// be applied before them, so it is refused there.
	if (function.Name() == "Any" || function.Name() == "Count") && len(call.Args) == 1 {
		if chain.skip > 0 || chain.take > 0 {
			return "", t.errorf(call, "a condition in %s after Skip or Take would change which rows they count. Put it in a Where before them", function.Name())
		}

		predicates = append(slices.Clone(predicates), call.Args[0])
	}

	// Contains tests a value against the column that Select picked. Sum, Min
	// and Max take the function themselves.
	var value, selector ast.Expr

	switch {
	case function.Name() == "Contains":
		value, selector = call.Args[0], projection
	case function.Name() == "FirstValue":
		selector = projection
	case function.Name() == "Any" || function.Name() == "Count":
	case len(call.Args) == 1:
		selector = call.Args[0]
	}

	source := t.nextSource
	t.nextSource++

	parts := []string{
		fmt.Sprintf("Kind: %s.%s", t.qualifier, kind),
		fmt.Sprintf("Entity: %s.EntityOf[%s]()", t.qualifier, entityType),
		fmt.Sprintf("Source: %d", source),
	}
	if navigation != nil {
		via, err := t.navigationVia(navigation)
		if err != nil {
			return "", err
		}

		parts = append(parts, "Via: "+via)
	}

	if value != nil {
		translated, err := t.node(value)
		if err != nil {
			return "", err
		}

		parts = append(parts, "Value: "+translated)
	}

	if len(predicates) > 0 {
		wheres, err := t.subqueryWheres(predicates, source)
		if err != nil {
			return "", err
		}

		parts = append(parts, wheres)
	}

	if selector != nil {
		translated, err := t.subqueryLambda(selector, source)
		if err != nil {
			return "", err
		}

		parts = append(parts, "Selector: "+translated)
	}

	if len(chain.orders) > 0 {
		orders := make([]string, len(chain.orders))

		for index, order := range chain.orders {
			key, err := t.subqueryLambda(order.key, source)
			if err != nil {
				return "", err
			}

			orders[index] = fmt.Sprintf("{Key: %s, Descending: %t}", key, order.descending)
		}

		parts = append(parts, fmt.Sprintf("Orders: []%s.SubqueryOrder{%s}", t.qualifier, strings.Join(orders, ", ")))
	}

	if chain.skip > 0 {
		parts = append(parts, fmt.Sprintf("Skip: %d", chain.skip))
	}

	if chain.take > 0 {
		parts = append(parts, fmt.Sprintf("Take: %d", chain.take))
	}

	if chain.ignoreFilters {
		parts = append(parts, "IgnoreFilters: true")
	}

	return fmt.Sprintf("%s.Subquery{%s}", t.qualifier, strings.Join(parts, ", ")), nil
}

// navigationVia translates the navigation a subquery starts from into the
// field of the surrounding row. The renderer finds the key and the foreign key
// in the mapping, which can be configured in code that runs later.
func (t *translator) navigationVia(start *navigation) (string, error) {
	owner, path, err := t.rowPath(start.field.X)
	if err != nil {
		return "", err
	}

	if len(path) > 0 {
		return fmt.Sprintf("%s.Field{Source: %d, Path: %s, Name: %q}", t.qualifier, owner, t.pathSource(path), start.field.Sel.Name), nil
	}

	return fmt.Sprintf("%s.Field{Source: %d, Name: %q}", t.qualifier, owner, start.field.Sel.Name), nil
}

// subqueryWheres translates the predicates of a subquery into its Wheres field.
func (t *translator) subqueryWheres(predicates []ast.Expr, source int) (string, error) {
	wheres := make([]string, len(predicates))

	for index, predicate := range predicates {
		translated, err := t.subqueryCondition(predicate, source)
		if err != nil {
			return "", err
		}

		wheres[index] = translated
	}

	return fmt.Sprintf("Wheres: []%s.Node{%s}", t.qualifier, strings.Join(wheres, ", ")), nil
}

// navigation is a field of type linq.OneToMany that starts a subquery, like u.Orders.
type navigation struct {
	field *ast.SelectorExpr
}

// subqueryChain is what the methods of a subquery before its last one say.
type subqueryChain struct {
	entityType string
	predicates []ast.Expr
	projection ast.Expr
	link       *navigation
	orders     []orderStep
	skip       int
	take       int
	// ignoreFilters is set by IgnoreQueryFilters.
	ignoreFilters bool
}

// orderStep is one OrderBy or ThenBy of a subquery.
type orderStep struct {
	key        ast.Expr
	descending bool
}

// subqueryRows follows db.Source[T]().Where(...).OrderBy(...).Select(...), or u.Orders.Where(...),
// back to its start. It returns the source text of T, the predicates and the order keys in
// order, the function of Select if there is one, and the navigation if it starts there.
func (t *translator) subqueryRows(expr ast.Expr) (subqueryChain, error) {
	expr = ast.Unparen(expr)
	if selector, isSelector := expr.(*ast.SelectorExpr); isSelector {
		return t.navigationRows(selector)
	}

	call, isCall := expr.(*ast.CallExpr)

	var function *types.Func
	if isCall {
		function = t.linqFunction(call)
	}

	switch {
	case function != nil && function.Name() == "Source" && receiverName(function) == "DB":
		indexed, hasTypeArgument := ast.Unparen(call.Fun).(*ast.IndexExpr)
		if !hasTypeArgument {
			return subqueryChain{}, t.errorf(call, "write the type of the table, like db.Source[Order]()")
		}

		var source bytes.Buffer
		if err := format.Node(&source, t.fileSet, indexed.Index); err != nil {
			return subqueryChain{}, err
		}

		return subqueryChain{entityType: source.String()}, nil
	case function != nil && (receiverName(function) == "Query" || receiverName(function) == "OneToMany"):
		chain, err := t.subqueryRows(methodReceiver(call))
		if err != nil {
			return subqueryChain{}, err
		}

		return t.continueSubquery(chain, call, function)
	}

	return subqueryChain{}, t.errorf(expr, "a subquery must start with db.Source[T]() or a linq.OneToMany field and can continue with Where, OrderBy, Skip and Select")
}

// continueSubquery adds one method of a chain, like Where or OrderBy, to what came before it.
func (t *translator) continueSubquery(chain subqueryChain, call *ast.CallExpr, function *types.Func) (subqueryChain, error) {
	switch function.Name() {
	case "Where":
		if chain.skip > 0 || chain.take > 0 {
			return chain, t.errorf(call, "a Where after Take or Skip would change which rows they count. Put the Where before them")
		}

		chain.predicates = append(chain.predicates, call.Args[0])
	case "Select":
		chain.projection = call.Args[0]
	case "IgnoreQueryFilters":
		chain.ignoreFilters = true
	case "OrderBy", "OrderByDescending":
		if chain.projection != nil || chain.skip > 0 || chain.take > 0 {
			return chain, t.errorf(call, "put %s before Select, Skip and Take", function.Name())
		}

		chain.orders = append(chain.orders, orderStep{key: call.Args[0], descending: function.Name() == "OrderByDescending"})
	case "ThenBy", "ThenByDescending":
		if len(chain.orders) == 0 {
			return chain, t.errorf(call, "%s needs an OrderBy before it", function.Name())
		}

		chain.orders = append(chain.orders, orderStep{key: call.Args[0], descending: function.Name() == "ThenByDescending"})
	case "Skip":
		count, err := t.constantCount(call.Args[0])
		if err != nil {
			return chain, err
		}

		if chain.take > 0 {
			return chain, t.errorf(call, "Skip goes before Take, because Take counts the rows that Skip leaves")
		}

		chain.skip = count
	case "Take":
		count, err := t.constantCount(call.Args[0])
		if err != nil {
			return chain, err
		}

		if count == 0 || chain.take > 0 {
			return chain, t.errorf(call, "a subquery has one Take, and it keeps one row or more")
		}

		chain.take = count
	default:
		return chain, t.errorf(call, "a subquery must start with db.Source[T]() or a linq.OneToMany field and can continue with Where, OrderBy, Skip and Select")
	}

	return chain, nil
}

// constantCount reads the number of Skip, which has to be a constant, because the SQL has no argument for it.
func (t *translator) constantCount(expr ast.Expr) (int, error) {
	value := t.info.Types[expr].Value
	if value == nil || value.Kind() != constant.Int {
		return 0, t.errorf(expr, "Skip and Take in a subquery need a constant number")
	}

	count, exact := constant.Int64Val(value)
	if !exact || count < 0 {
		return 0, t.errorf(expr, "Skip and Take in a subquery need a number of zero or more")
	}

	return int(count), nil
}

func (t *translator) navigationRows(selector *ast.SelectorExpr) (subqueryChain, error) {
	selection := t.info.Selections[selector]

	many, isMany := types.Unalias(t.info.TypeOf(selector)).(*types.Named)
	if selection == nil || selection.Kind() != types.FieldVal || !isMany || many.Obj().Name() != "OneToMany" || many.Obj().Pkg().Path() != linqPackagePath {
		return subqueryChain{}, t.errorf(selector, "a subquery must start with db.Source[T]() or a linq.OneToMany field")
	}

	return subqueryChain{entityType: types.TypeString(many.TypeArgs().At(0), t.typeNames), link: &navigation{field: selector}}, nil
}

// receiverName is the type name of a method's receiver, or "" for a function.
func receiverName(function *types.Func) string {
	receiver := function.Type().(*types.Signature).Recv()
	if receiver == nil {
		return ""
	}

	receiverType := receiver.Type()
	if pointer, isPointer := receiverType.(*types.Pointer); isPointer {
		receiverType = pointer.Elem()
	}

	if named, isNamed := receiverType.(*types.Named); isNamed {
		return named.Obj().Name()
	}

	return ""
}

// methodSelector returns x.Method of a call like x.Method(...) or x.Method[T](...).
func methodSelector(call *ast.CallExpr) *ast.SelectorExpr {
	function := ast.Unparen(call.Fun)
	switch indexed := function.(type) {
	case *ast.IndexExpr:
		function = indexed.X
	case *ast.IndexListExpr:
		function = indexed.X
	}

	return function.(*ast.SelectorExpr)
}

// methodReceiver returns x of a call like x.Method(...) or x.Method[T](...).
func methodReceiver(call *ast.CallExpr) ast.Expr { return methodSelector(call).X }

// subqueryCondition translates the argument of a Where inside a subquery. It
// is a function literal, or a linq.Predicate that exists only at run time.
func (t *translator) subqueryCondition(expr ast.Expr, source int) (string, error) {
	if _, isLiteral := ast.Unparen(expr).(*ast.FuncLit); isLiteral || !isPredicate(t.info.TypeOf(expr)) {
		return t.subqueryLambda(expr, source)
	}

	if t.readsRows(expr) {
		return "", t.errorf(expr, "a predicate in a subquery must not depend on a lambda parameter")
	}

	captured, err := t.capture(expr)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("%s.Apply{Source: %d, Predicate: %s}", t.qualifier, source, captured), nil
}

// subqueryLambda translates a function literal whose parameter reads the rows of source.
func (t *translator) subqueryLambda(expr ast.Expr, source int) (string, error) {
	literal, isLiteral := ast.Unparen(expr).(*ast.FuncLit)
	if !isLiteral {
		return "", t.errorf(expr, "write the function of a subquery as a function literal, or use a linq.Predicate in Where")
	}

	for _, field := range literal.Type.Params.List {
		for _, name := range field.Names {
			t.sources[t.info.Defs[name]] = source
		}
	}

	return t.lambdaNode(literal, false)
}

func (t *translator) errorf(at ast.Node, format string, arguments ...any) error {
	return fmt.Errorf("%s: golinq: %s", t.fileSet.Position(at.Pos()), fmt.Sprintf(format, arguments...))
}

// windowKinds maps the methods that end a window function to constants of package linq.
var windowKinds = map[string]string{
	"RowNumber": "WindowRowNumber", "Rank": "WindowRank", "DenseRank": "WindowDenseRank", "PercentRank": "WindowPercentRank",
	"Ntile": "WindowNtile", "Count": "WindowCount", "Sum": "WindowSum", "Avg": "WindowAvg", "Min": "WindowMin", "Max": "WindowMax",
	"Lag": "WindowLag", "Lead": "WindowLead", "FirstValue": "WindowFirstValue", "LastValue": "WindowLastValue",
}

// windowCall reads linq.Over().PartitionBy(o.UserID).OrderBy(o.Total).RowNumber()
// and the like. The method at the end says the function, and the calls before it say the window.
func (t *translator) windowCall(call *ast.CallExpr, function *types.Func) (string, error) {
	kind, known := windowKinds[function.Name()]
	if !known {
		return "", t.errorf(call, "%s doesn't end a window function. End it with RowNumber, Rank, DenseRank, PercentRank, Ntile, Count, Sum, Avg, Min, Max, Lag, Lead, FirstValue or LastValue", function.Name())
	}

	parts := []string{fmt.Sprintf("Kind: %s.%s", t.qualifier, kind)}

	// The arguments of the function: the value it reads, and a number for Ntile, Lag and Lead.
	var arguments []ast.Expr

	switch function.Name() {
	case "Ntile":
		number, err := t.node(call.Args[0])
		if err != nil {
			return "", err
		}

		parts = append(parts, "Number: "+number)
	case "Lag", "Lead":
		arguments = call.Args[:1]

		number, err := t.node(call.Args[1])
		if err != nil {
			return "", err
		}

		parts = append(parts, "Number: "+number)
	case "Sum", "Avg", "Min", "Max", "FirstValue", "LastValue":
		arguments = call.Args[:1]
	}

	for _, argument := range arguments {
		value, err := t.node(argument)
		if err != nil {
			return "", err
		}

		parts = append(parts, "Arg: "+value)
	}

	spec, err := t.windowSpec(methodReceiver(call))
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("%s.WindowCall{%s}", t.qualifier, strings.Join(append(parts, spec...), ", ")), nil
}

// windowSpec walks the calls of a window back to Over, and returns the pieces of the OVER.
func (t *translator) windowSpec(expr ast.Expr) ([]string, error) {
	var (
		partitions, orders []string
		frame              string
	)

	for {
		call, isCall := ast.Unparen(expr).(*ast.CallExpr)
		if !isCall {
			return nil, t.errorf(expr, "write the whole window in the lambda, starting with linq.Over(), because the lambda can't use a variable")
		}

		function := t.linqFunction(call)
		if function == nil {
			return nil, t.errorf(call, "a window starts with linq.Over()")
		}

		if receiverName(function) == "" && function.Name() == "Over" {
			break
		}

		switch function.Name() {
		case "PartitionBy":
			if call.Ellipsis.IsValid() {
				return nil, t.errorf(call, "list the values of PartitionBy one by one")
			}

			keys := make([]string, len(call.Args))

			for index, argument := range call.Args {
				key, err := t.node(argument)
				if err != nil {
					return nil, err
				}

				keys[index] = key
			}

			partitions = append(keys, partitions...)
		case "OrderBy", "OrderByDescending":
			key, err := t.node(call.Args[0])
			if err != nil {
				return nil, err
			}

			orders = append([]string{fmt.Sprintf("{Key: %s, Descending: %t}", key, function.Name() == "OrderByDescending")}, orders...)
		case "Rows", "Range", "Groups":
			var err error
			if frame, err = t.windowFrame(call, function.Name()); err != nil {
				return nil, err
			}
		default:
			return nil, t.errorf(call, "%s can't be in the middle of a window. Use PartitionBy, OrderBy, OrderByDescending, Rows, Range or Groups", function.Name())
		}

		expr = methodReceiver(call)
	}

	var spec []string

	if len(partitions) > 0 {
		spec = append(spec, fmt.Sprintf("Partition: []%s.Node{%s}", t.qualifier, strings.Join(partitions, ", ")))
	}

	if len(orders) > 0 {
		spec = append(spec, fmt.Sprintf("Order: []%s.WindowOrder{%s}", t.qualifier, strings.Join(orders, ", ")))
	}

	if frame != "" {
		spec = append(spec, frame)
	}

	return spec, nil
}

func (t *translator) windowFrame(call *ast.CallExpr, method string) (string, error) {
	from, err := t.frameEdge(call.Args[0])
	if err != nil {
		return "", err
	}

	to, err := t.frameEdge(call.Args[1])
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("Frame: &%s.WindowFrame{From: %s, To: %s, Mode: %s.Frame%s}", t.qualifier, from, to, t.qualifier, method), nil
}

// frameEdge reads linq.UnboundedPreceding, linq.CurrentRow, linq.UnboundedFollowing, linq.Preceding(2) or linq.Following(2).
func (t *translator) frameEdge(expr ast.Expr) (string, error) {
	switch expr := ast.Unparen(expr).(type) {
	case *ast.SelectorExpr:
		kinds := map[string]string{"UnboundedPreceding": "FrameUnboundedPreceding", "CurrentRow": "FrameCurrentRow", "UnboundedFollowing": "FrameUnboundedFollowing"}
		if variable, isVariable := t.info.Uses[expr.Sel].(*types.Var); isVariable && variable.Pkg() != nil && variable.Pkg().Path() == linqPackagePath && kinds[variable.Name()] != "" {
			return fmt.Sprintf("%s.FrameEdge{Kind: %s.%s}", t.qualifier, t.qualifier, kinds[variable.Name()]), nil
		}
	case *ast.CallExpr:
		function := t.linqFunction(expr)
		if function != nil && (function.Name() == "Preceding" || function.Name() == "Following") {
			offset, err := t.node(expr.Args[0])
			if err != nil {
				return "", err
			}

			return fmt.Sprintf("%s.FrameEdge{Kind: %s.Frame%s, Offset: %s}", t.qualifier, t.qualifier, function.Name(), offset), nil
		}
	}

	return "", t.errorf(expr, "an end of a frame is linq.UnboundedPreceding, linq.Preceding(n), linq.CurrentRow, linq.Following(n) or linq.UnboundedFollowing")
}

// sqlFunctionPackage returns the name of the package of a function if the package
// has functions that only exist as SQL, or "". A package says so with
//
//	const GolinqSQLFunctions = "linqpq"
//
// Its exported functions are then translated to a linq.DialectCall with that
// name, and the dialect or the DB writes their SQL. This is how a package of
// your own adds functions, with no change to golinq.
func sqlFunctionPackage(function *types.Func) string {
	if function.Pkg() == nil {
		return ""
	}

	marker, isConstant := function.Pkg().Scope().Lookup("GolinqSQLFunctions").(*types.Const)
	if !isConstant || marker.Val().Kind() != constant.String {
		return ""
	}

	return constant.StringVal(marker.Val())
}

// dialectCall translates a call of a function of a package like linqpq. The dialect writes the SQL.
func (t *translator) dialectCall(call *ast.CallExpr, packageName, name string) (string, error) {
	arguments := make([]string, len(call.Args))

	for index, argument := range call.Args {
		translated, err := t.node(argument)
		if err != nil {
			return "", err
		}

		arguments[index] = translated
	}

	return fmt.Sprintf("%s.DialectCall{Package: %q, Name: %q, Args: []%s.Node{%s}}", t.qualifier, packageName, name, t.qualifier, strings.Join(arguments, ", ")), nil
}

// jsonAccess reads p.Settings.Theme, p.Settings.Sizes["font"] and p.Tags[0], where
// p.Settings is a column that holds JSON. The steps after the column are what the
// database reads inside the document. It says false for anything else.
func (t *translator) jsonAccess(expr ast.Expr) (code string, isAccess bool, err error) {
	var steps []string

	current := expr

	for {
		switch node := ast.Unparen(current).(type) {
		case *ast.StarExpr:
			current = node.X
		case *ast.IndexExpr:
			if !isDocumentContainer(t.info.TypeOf(node.X)) {
				return "", false, nil
			}

			key, err := t.node(node.Index)
			if err != nil {
				return "", true, err
			}

			steps = append([]string{fmt.Sprintf("{Key: %s, IsIndex: %t}", key, isSliceType(t.info.TypeOf(node.X)))}, steps...)
			current = node.X
		case *ast.SelectorExpr:
			if _, isKey, _ := t.groupKeyPath(node); isKey {
				return "", false, nil
			}

			if t.isDocumentColumn(node) {
				return t.jsonAccessCode(expr, node, steps)
			}

			name, found := t.jsonName(node)
			if !found {
				return "", false, nil
			}

			steps = append([]string{fmt.Sprintf("{Name: %q}", name)}, steps...)
			current = node.X
		default:
			return "", false, nil
		}
	}
}

func (t *translator) jsonAccessCode(expr ast.Expr, column *ast.SelectorExpr, steps []string) (string, bool, error) {
	if len(steps) == 0 {
		return "", false, nil
	}

	field, err := t.field(column)
	if err != nil {
		return "", true, err
	}

	return fmt.Sprintf("%s.JSONAccess{Column: %s, Steps: []%s.JSONStep{%s}, Leaf: %s.%s}",
		t.qualifier, field, t.qualifier, strings.Join(steps, ", "), t.qualifier, jsonLeaf(t.info.TypeOf(expr))), true, nil
}

// isDocumentColumn tells whether a selector is a field of a row that is a struct, a
// map or a slice, which only fits a column if it holds JSON. The database checks the tag.
func (t *translator) isDocumentColumn(selector *ast.SelectorExpr) bool {
	selection := t.info.Selections[selector]
	if selection == nil || selection.Kind() != types.FieldVal || isPair(selection.Recv()) || isLinqType(selection.Recv(), "ManyToOne") ||
		isLinqType(selection.Obj().Type(), "ManyToOne") || isLinqType(selection.Obj().Type(), "OneToMany") {
		return false
	}

	if _, _, err := t.rowPath(selector.X); err != nil {
		return false
	}

	return isDocumentContainer(selection.Obj().Type())
}

// jsonName is the name that encoding/json gives to a field of a struct inside a document.
func (t *translator) jsonName(selector *ast.SelectorExpr) (string, bool) {
	selection := t.info.Selections[selector]
	if selection == nil || selection.Kind() != types.FieldVal || len(selection.Index()) != 1 {
		return "", false
	}

	owner := selection.Recv()
	if pointer, isPointer := owner.(*types.Pointer); isPointer {
		owner = pointer.Elem()
	}

	structure, isStruct := owner.Underlying().(*types.Struct)
	if !isStruct || isPair(selection.Recv()) || isLinqType(selection.Recv(), "ManyToOne") {
		return "", false
	}

	name, _, _ := strings.Cut(reflect.StructTag(structure.Tag(selection.Index()[0])).Get("json"), ",")
	if name == "" {
		name = selection.Obj().Name()
	}

	return name, name != "-"
}

// isDocumentContainer tells whether a type is something that JSON holds more in:
// a struct, a map or a slice, or a pointer to one. time.Time and the types that
// scan themselves are one value.
func isDocumentContainer(documentType types.Type) bool {
	if pointer, isPointer := documentType.(*types.Pointer); isPointer {
		documentType = pointer.Elem()
	}

	if named, isNamed := types.Unalias(documentType).(*types.Named); isNamed {
		if object := named.Obj(); object.Pkg() != nil && (object.Pkg().Path() == "time" || object.Pkg().Path() == linqPackagePath) {
			return false
		}
	}

	switch underlying := documentType.Underlying().(type) {
	case *types.Struct, *types.Map, *types.Array:
		return true
	case *types.Slice:
		basic, isBasic := underlying.Elem().Underlying().(*types.Basic)

		return !isBasic || basic.Kind() != types.Byte
	}

	return false
}

func isSliceType(documentType types.Type) bool {
	if pointer, isPointer := documentType.(*types.Pointer); isPointer {
		documentType = pointer.Elem()
	}

	switch documentType.Underlying().(type) {
	case *types.Slice, *types.Array:
		return true
	}

	return false
}

func jsonLeaf(leafType types.Type) string {
	if pointer, isPointer := leafType.(*types.Pointer); isPointer {
		leafType = pointer.Elem()
	}

	if basic, isBasic := leafType.Underlying().(*types.Basic); isBasic {
		switch {
		case basic.Info()&types.IsString != 0:
			return "JSONLeafString"
		case basic.Info()&types.IsInteger != 0:
			return "JSONLeafInteger"
		case basic.Info()&types.IsFloat != 0:
			return "JSONLeafFloat"
		case basic.Info()&types.IsBoolean != 0:
			return "JSONLeafBool"
		}
	}

	return "JSONLeafOther"
}
