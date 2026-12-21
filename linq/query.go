package linq

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"slices"
	"strings"
)

// ErrNotFound is returned by First when no row matches.
var ErrNotFound = errors.New("linq: no rows")

// ErrMoreThanOne is returned by Single when more than one row matches.
var ErrMoreThanOne = errors.New("linq: more than one row")

// DB is a database connection with a dialect and the entity mapping.
type DB struct {
	conn    *sql.DB
	dialect Dialect
	mapping *Mapping
	// functions are the SQL functions that you registered with WithFunction.
	functions map[string]func(arguments []string) string
	// interceptors hook into SaveChanges, see Intercept.
	interceptors interceptors
	// triggers run the triggers of Triggers, as an interceptor.
	triggers triggerRegistry
	// scope is the transaction that the DB of a Transaction runs in. A DB
	// that Open returned has none.
	scope *transaction
	// parent is the DB that Transaction was called on. The DB of a transaction
	// has the interceptors and triggers of it.
	parent *DB
}

// executor is what runs the statements of queries: the transaction, if there is one.
func (db *DB) executor() Executor {
	if db.scope != nil {
		return db.scope.tx
	}

	return db.conn
}

// root is the DB that Open returned, which holds the interceptors and the triggers.
func (db *DB) root() *DB {
	if db.parent != nil {
		return db.parent
	}

	return db
}

// Open returns a DB that runs its queries on conn and writes them for dialect.
func Open(conn *sql.DB, dialect Dialect, options ...Option) *DB {
	db := &DB{conn: conn, dialect: dialect, mapping: newMapping(Naming{})}
	for _, option := range options {
		option(db)
	}

	return db
}

type order struct {
	key        bound
	descending bool
}

// queryState is what the types of a query share. Methods copy it, so a query
// value can be reused.
type queryState struct {
	db         *DB
	entityType reflect.Type
	wheres     []bound
	orders     []order
	skip, take *int
	// joins are in the order they were added. The row of the first is source 1.
	joins []*joinSpec
	// includes name the navigation properties to load with the rows.
	includes []includeStep
	// groupKey is set after GroupBy, and havings are the conditions on the groups.
	groupKey *bound
	havings  []bound
	// distinct is set by Distinct.
	distinct bool
	// ignoreFilters is set by IgnoreQueryFilters.
	ignoreFilters bool
	// raw is the statement that FromSql gave, and the query reads its rows.
	raw *rawSQL
	// lock is set by ForUpdate and ForShare.
	lock *rowLock
	// problem is something the query asked for that can't work. The statement reports it.
	problem string
	// derived is set when the query reads the result of another query, like
	// after Select, and its FROM is that query as a derived table.
	derived *derivation
	// projection is what Select picks. A query with one reads columns of its
	// table for the values that it returns. The calls after the Select don't
	// change it, they wrap it in a derived table first, see over.
	projection *bound
}

func (state queryState) derivedEntity() *EntityMap {
	if state.derived == nil {
		return nil
	}

	return state.derived.entity
}

// entityOr is the entity of the derived table, or the one that other finds for a table of the mapping.
func (derived *derivation) entityOr(other func() *EntityMap) *EntityMap {
	if derived == nil {
		return other()
	}

	return derived.entity
}

// derivation is the query that a query after Select reads from. The columns of
// its derived table are named like the fields of the projected struct.
type derivation struct {
	inner      queryState
	selectList func(*renderer) (string, error)
	entity     *EntityMap
	// wrapsEntity is set if the inner query reads the entity itself, so it applied the query filter already.
	wrapsEntity bool
	// compound is set instead of inner and selectList if the derived table is a set operation.
	compound *compound
	// entityRows is set if the derived table has the columns of the entity of the query, so the
	// rows are read like those of the table.
	entityRows bool
}

// statement writes the SELECT that is the derived table.
func (derived *derivation) statement(previous []any) (string, []any, error) {
	if derived.compound != nil {
		return derived.compound.statement(previous)
	}

	return derived.inner.build(previous, derived.selectList)
}

// joinSpec is one JOIN of a query, from Join or LeftJoin.
type joinSpec struct {
	innerType reflect.Type
	// derived is set if the inner query went on after Select, or has an order or paging.
	// Its statement is the joined table.
	derived *derivation
	// ownTable is set if the derived table reads the entity itself, with its filter inside.
	ownTable bool
	// nullable is true for a LEFT JOIN, where the inner row can be absent.
	nullable bool
	// outerKey reads the rows before this join, innerKey reads the joined row.
	// They use the same source numbers as any lambda of the joined query.
	outerKey, innerKey bound
	// innerWheres are the conditions of the inner query. They go into the ON
	// clause, because in the WHERE they would turn a LEFT JOIN into an inner
	// join. Their parameter is source 0, because they were written for that
	// query on its own.
	innerWheres []bound
	// ignoreFilters is set if the inner query left out the query filter of its entity.
	ignoreFilters bool
	// problem is set when the inner query uses something a join can't express.
	problem string
}

// Query reads rows of T. Every method returns a new query.
type Query[T any] struct {
	queryState
	pendingLambdas
}

// pendingLambdas holds the translations of the functions that the next call
// takes, in the order of its arguments. WithLambda adds one and the call takes
// them.
type pendingLambdas struct {
	lambdas []translation
}

func (pending *pendingLambdas) addLambda(body Node, args func() []any) {
	pending.lambdas = append(slices.Clone(pending.lambdas), translation{body: body, args: args})
}

// takeLambda returns the translation of the next function of the call that is
// running, and removes it so the next call can't use it by mistake.
func (pending *pendingLambdas) takeLambda() bound {
	if len(pending.lambdas) == 0 {
		panic(notPrecompiled)
	}

	next := pending.lambdas[0]
	pending.lambdas = pending.lambdas[1:]

	taken := bound{body: next.body}
	if next.args != nil {
		taken.args = next.args()
	}

	return taken
}

// translation is a lambda body as the precompiler wrote it. Its captured
// values are read when the query takes it, so they are the ones at that moment.
type translation struct {
	body Node
	args func() []any
}

// bound is a lambda body together with the captured values at query build time.
type bound struct {
	body Node
	args []any
	// rowType is what the parameter of the lambda was: the row type of the
	// query that took it, which can be a Pair after a join.
	rowType reflect.Type
}

const notPrecompiled = "linq: this query was not precompiled, build with the golinq command"

// WithLambda is what the precompiler puts in front of a call that takes a
// lambda, like Where. Don't call it yourself.
func (q Query[T]) WithLambda(body Node, args func() []any) Query[T] {
	q.addLambda(body, args)
	return q
}

// nextLambda takes the next translation for a lambda that reads rows of T.
func (q *Query[T]) nextLambda() bound {
	taken := q.takeLambda()
	taken.rowType = reflect.TypeFor[T]()

	return taken
}

// Source starts a query over the table of T. Inside a lambda it starts a
// subquery instead, see the methods in subquery.go.
func (db *DB) Source[T any]() Query[T] {
	return Query[T]{queryState: queryState{db: db, entityType: reflect.TypeFor[T]()}}
}

// Where keeps the rows that match. It also takes a Predicate, to use one
// condition in many queries.
//
// The methods that take a function need the precompiler. Write a function
// literal with a single return statement, like
// q.Where(func(u User) bool { return u.Age > 18 }), and build with golinq.
// Without it these methods panic.
func (q Query[T]) Where[P ~func(T) bool | Predicate[T]](predicate P) Query[T] {
	var condition bound
	if stored, isStored := any(predicate).(Predicate[T]); isStored {
		condition = stored.take()
	} else {
		condition = q.nextLambda()
	}

	q = q.over()
	q.wheres = append(slices.Clone(q.wheres), condition)

	return q
}

// OrderBy replaces the sort order. Use ThenBy to add more keys.
func (q Query[T]) OrderBy(key func(T) any) Query[T] {
	taken := q.nextLambda()
	q = q.over()
	q.orders = []order{{key: taken}}

	return q
}

// OrderByDescending sorts the rows from the highest to the lowest key.
func (q Query[T]) OrderByDescending(key func(T) any) Query[T] {
	taken := q.nextLambda()
	q = q.over()
	q.orders = []order{{key: taken, descending: true}}

	return q
}

// ThenBy sorts the rows that are equal so far by one more key.
func (q Query[T]) ThenBy(key func(T) any) Query[T] {
	taken := q.nextLambda()
	q = q.over()
	q.orders = append(slices.Clone(q.orders), order{key: taken})

	return q
}

// ThenByDescending sorts the rows that are equal so far by one more key, from the highest to the lowest.
func (q Query[T]) ThenByDescending(key func(T) any) Query[T] {
	taken := q.nextLambda()
	q = q.over()
	q.orders = append(slices.Clone(q.orders), order{key: taken, descending: true})

	return q
}

// Skip leaves out the first count rows.
func (q Query[T]) Skip(count int) Query[T] {
	q = q.over()
	q.skip = &count

	return q
}

// Take keeps the first count rows.
func (q Query[T]) Take(count int) Query[T] {
	q = q.over()
	q.take = &count

	return q
}

// ToSQL returns the statement and arguments that ToList would run.
func (q Query[T]) ToSQL() (string, []any, error) {
	return q.sqlFor(nil)
}

// ToList runs the query and returns its rows.
func (q Query[T]) ToList(ctx context.Context) ([]T, error) {
	if _, _, isPair := pairTypes(q.entityType); isPair && q.projection == nil {
		return nil, errors.New("linq: a query of joined rows can't be read as it is, pick the columns you need with Select")
	}

	if q.readsColumns() {
		return q.listColumns(ctx)
	}

	loads, err := q.planIncludes()
	if err != nil {
		return nil, err
	}

	statement, args, err := q.ToSQL()
	if err != nil {
		return nil, err
	}

	entity := q.db.mapping.forType(q.entityType)

	result, err := scanAll(ctx, q.db, statement, args, func(row *T) []any {
		destinations := make([]any, len(entity.Fields))
		for index, field := range entity.Fields {
			destinations[index] = field.destination(reflect.ValueOf(row).Elem().Field(field.Index).Addr().Interface())
		}

		return destinationsFor(q.db.dialect, destinations)
	})
	if err != nil {
		return nil, err
	}

	return result, q.db.loadIncludes(ctx, pointersTo(result), loads, nil)
}

// First runs the query and returns its first row.
func (q Query[T]) First(ctx context.Context) (T, error) {
	rows, err := q.Take(1).ToList(ctx)
	if err != nil {
		var none T
		return none, err
	}

	if len(rows) == 0 {
		var none T
		return none, ErrNotFound
	}

	return rows[0], nil
}

// Single runs the query and returns its only row. It returns ErrNotFound if no row matches
// and ErrMoreThanOne if several do.
func (q Query[T]) Single(ctx context.Context) (T, error) {
	var none T

	rows, err := q.Take(2).ToList(ctx)
	if err != nil {
		return none, err
	}

	switch len(rows) {
	case 0:
		return none, ErrNotFound
	case 1:
		return rows[0], nil
	}

	return none, ErrMoreThanOne
}

// Last runs the query and returns its last row. It needs an OrderBy, because without one the
// last row is not defined. It returns ErrNotFound if no row matches. The database reads the
// first row of the reversed order, so it doesn't load the rows before it.
func (q Query[T]) Last(ctx context.Context) (T, error) {
	reversed, err := q.reversed()
	if err != nil {
		var none T
		return none, err
	}

	return reversed.First(ctx)
}

// reversed is the query with the opposite order.
func (q Query[T]) reversed() (Query[T], error) {
	if len(q.orders) == 0 {
		return q, errors.New("linq: Last needs an OrderBy before it, because without one the last row is not defined")
	}

	q = q.over()
	q.orders = slices.Clone(q.orders)

	for index := range q.orders {
		q.orders[index].descending = !q.orders[index].descending
	}

	return q, nil
}

// All is true if every row meets the condition, and also if there are no rows. It asks the
// database whether a row breaks the condition, so it reads no rows.
func (q Query[T]) All(ctx context.Context, _ func(T) bool) (bool, error) {
	return q.allMeet(ctx, q.nextLambda())
}

// allMeet is All for a condition that is taken already.
func (q Query[T]) allMeet(ctx context.Context, condition bound) (bool, error) {
	condition.body = Not{Operand: condition.body}

	q = q.over()
	q.wheres = append(slices.Clone(q.wheres), condition)

	found, err := q.exists(ctx)

	return !found, err
}

// CountRows runs SELECT COUNT(*) and ignores ordering and paging.
func (q Query[T]) CountRows(ctx context.Context) (int, error) { return q.over().countRows(ctx) }

func (state queryState) countRows(ctx context.Context) (int, error) {
	counting := state
	counting.orders, counting.skip, counting.take, counting.lock = nil, nil, nil, nil

	statement, args, err := counting.sqlFor(func(*renderer) (string, error) { return "COUNT(*)", nil })
	if err != nil {
		return 0, err
	}

	var count int

	err = state.db.executor().QueryRowContext(ctx, statement, args...).Scan(&count)

	return count, err
}

// Exists reports whether the query has at least one row.
func (q Query[T]) Exists(ctx context.Context) (bool, error) { return q.exists(ctx) }

func (state queryState) exists(ctx context.Context) (bool, error) {
	probing := state
	probing.orders, probing.skip, probing.lock = nil, nil, nil
	one := 1
	probing.take = &one

	statement, args, err := probing.sqlFor(func(*renderer) (string, error) { return "1", nil })
	if err != nil {
		return false, err
	}

	rows, err := state.db.executor().QueryContext(ctx, statement, args...)
	if err != nil {
		return false, err
	}
	defer rows.Close()

	found := rows.Next()

	return found, rows.Err()
}

// SumOf adds up the selected values. It is zero when there are no rows.
// Like CountRows, it ignores ordering and paging.
func (q Query[T]) SumOf[V Number](ctx context.Context, _ func(T) V) (V, error) {
	selector := q.nextLambda()

	total, err := aggregate[V](ctx, q.over().queryState, "SUM", selector)
	if errors.Is(err, ErrNotFound) {
		return 0, nil
	}

	return total, err
}

// AvgOf returns the average of the selected values, or ErrNotFound if there are no rows.
// The average of integers is a float64, because the database does not round it.
func (q Query[T]) AvgOf[V Number](ctx context.Context, _ func(T) V) (float64, error) {
	selector := q.nextLambda()

	return aggregate[float64](ctx, q.over().queryState, "AVG", selector)
}

// MinOf returns the smallest selected value, or ErrNotFound if there are no rows.
func (q Query[T]) MinOf[V any](ctx context.Context, _ func(T) V) (V, error) {
	selector := q.nextLambda()

	return aggregate[V](ctx, q.over().queryState, "MIN", selector)
}

// MaxOf returns the largest selected value, or ErrNotFound if there are no rows.
func (q Query[T]) MaxOf[V any](ctx context.Context, _ func(T) V) (V, error) {
	selector := q.nextLambda()

	return aggregate[V](ctx, q.over().queryState, "MAX", selector)
}

func aggregate[V any](ctx context.Context, state queryState, function string, selector bound) (V, error) {
	var none V

	aggregating := state
	aggregating.orders, aggregating.skip, aggregating.take, aggregating.lock = nil, nil, nil, nil

	statement, args, err := aggregating.sqlFor(func(r *renderer) (string, error) {
		selected, err := r.renderBody(selector)
		return r.aggregateCall(function, selected), err
	})
	if err != nil {
		return none, err
	}

	// The aggregate of no rows is NULL.
	var result sql.Null[V]
	if err := state.db.executor().QueryRowContext(ctx, statement, args...).Scan(&result); err != nil {
		return none, err
	}

	if !result.Valid {
		return none, ErrNotFound
	}

	return result.V, nil
}

// Select maps each row to R. The lambda must return a struct literal with
// keyed fields, or a single value. The result is a query of R, so it goes on
// like any other: Where, OrderBy, Skip, Take, Select and the rest read the
// fields of R. golinq writes the Select as a subquery in FROM, see over.
func (q Query[T]) Select[R any](_ func(T) R) Query[R] {
	taken := q.nextLambda()
	q = q.over()
	q.projection = &taken

	return Query[R]{queryState: q.queryState}
}

// IgnoreQueryFilters leaves out the filters of HasQueryFilter, for the rows of
// this query, the tables it joins and the rows it includes. A subquery in a lambda
// keeps its filters.
func (q Query[T]) IgnoreQueryFilters() Query[T] {
	q.ignoreFilters = true
	return q
}

// Distinct drops the rows that repeat. Note that Postgres only allows a sort by
// something that is selected, so sort by the selected value, or not at all.
func (q Query[T]) Distinct() Query[T] {
	q.distinct = true
	return q
}

// projectionList writes what Select picks. A derived table needs a name for each column.
func (state queryState) projectionList(r *renderer, named bool) (string, error) {
	items := projectionItems(state.projection.body)
	rendered := make([]string, len(items))

	for index, item := range items {
		value, err := r.renderBody(bound{body: item.Value, args: state.projection.args, rowType: state.projection.rowType})
		if err != nil {
			return "", err
		}

		if named {
			name := item.Field
			if name == "" {
				name = "Value"
			}

			value += " AS " + r.quote(name)
		}

		rendered[index] = value
	}

	return strings.Join(rendered, ", "), nil
}

// readsColumns tells whether the query reads columns that are not the ones of its entity: after Select, or from a derived table.
func (state queryState) readsColumns() bool {
	return state.projection != nil || (state.derived != nil && !state.derived.entityRows)
}

// items are what a query after Select returns, in the order of the columns.
func (state queryState) items() []ProjectionItem {
	if state.projection != nil {
		return projectionItems(state.projection.body)
	}

	if state.derived.entity.scalar {
		return []ProjectionItem{{}}
	}

	items := make([]ProjectionItem, len(state.derived.entity.Fields))
	for index, field := range state.derived.entity.Fields {
		items[index] = ProjectionItem{Field: field.Name}
	}

	return items
}

// listColumns runs a query after Select and returns the values that it picks.
func (q Query[T]) listColumns(ctx context.Context) ([]T, error) {
	if len(q.includes) > 0 {
		return nil, errors.New("linq: Include loads the rows of a query, and Select picks columns instead. Drop one of them, or Select the related column with a reference like o.User.Row.Name")
	}

	statement, args, err := q.ToSQL()
	if err != nil {
		return nil, err
	}

	items := q.items()

	return scanAll(ctx, q.db, statement, args, func(row *T) []any {
		if items[0].Field == "" {
			return []any{row}
		}

		destinations := make([]any, len(items))
		for index, item := range items {
			destinations[index] = reflect.ValueOf(row).Elem().FieldByName(item.Field).Addr().Interface()
		}

		return destinationsFor(q.db.dialect, destinations)
	})
}

func projectionItems(body Node) []ProjectionItem {
	if projection, isStruct := body.(Projection); isStruct {
		return projection.Items
	}

	return []ProjectionItem{{Value: body}}
}

// sqlFor builds the statement. A nil selectList selects every mapped column.
func (state queryState) sqlFor(selectList func(*renderer) (string, error)) (string, []any, error) {
	return state.build(nil, selectList)
}

// build writes the statement. The arguments of the statement that comes before
// in the SQL text are given, because positional markers number them in the order of the text.
func (state queryState) build(previous []any, selectList func(*renderer) (string, error)) (string, []any, error) {
	if state.problem != "" {
		return "", nil, errors.New("linq: " + state.problem)
	}

	mainEntity := state.derivedEntity()

	if mainEntity == nil {
		mainType := leafTypes(state.entityType)[0]
		if err := state.db.mapping.validate(mainType); err != nil {
			return "", nil, err
		}

		mainEntity = state.db.mapping.forType(mainType)
	}

	for _, join := range state.joins {
		if join.derived != nil {
			continue
		}

		if err := state.db.mapping.validate(join.innerType); err != nil {
			return "", nil, err
		}
	}

	setup := func() (*renderer, error) {
		r := newRenderer(state.db.dialect, state.db.mapping, mainEntity)

		r.args, r.derived, r.functions, r.ignoreFilters, r.raw = previous, state.derived, state.db.functions, state.ignoreFilters, state.raw
		for _, join := range state.joins {
			if join.problem != "" {
				return nil, errors.New("linq: " + join.problem)
			}

			joined := join.derived.entityOr(func() *EntityMap { return state.db.mapping.forType(join.innerType) })
			r.rows = append(r.rows, source{alias: r.newAlias(), entity: joined})
			r.joins = append(r.joins, join)
			r.topLevel[len(r.rows)-1] = true
		}

		return r, nil
	}

	if state.problem != "" {
		return "", nil, errors.New("linq: " + state.problem)
	}

	r, err := setup()
	if err != nil {
		return "", nil, err
	}

	// The filter of a referenced entity goes into the ON clause of its join, which comes
	// before the WHERE. The arguments of a filter have to be numbered there, so the
	// references are found with a first run, and the second run knows them in advance.
	if state.db.mapping.hasQueryFilters() {
		probe, err := setup()
		if err != nil {
			return "", nil, err
		}

		probe.collecting = true
		_, _ = state.renderParts(probe, selectList)
		r.replayReferences(probe)
	}

	parts, err := state.renderParts(r, selectList)
	if err != nil {
		return "", nil, err
	}

	keyword := "SELECT "
	if state.distinct {
		keyword = "SELECT DISTINCT "
	}

	locking, err := state.lockClause()
	if err != nil {
		return "", nil, err
	}

	statement := keyword + parts.columns + parts.from + parts.where + parts.groupBy + parts.having + parts.orderBy + r.dialect.Paging(state.take, state.skip) + locking

	return statement, r.args, nil
}

// statementParts are the pieces of a SELECT, each one written by the renderer.
type statementParts struct {
	columns, from, where, groupBy, having, orderBy string
}

// renderParts writes the pieces in the order of the SQL text, because arguments
// are numbered in that order.
func (state queryState) renderParts(r *renderer, selectList func(*renderer) (string, error)) (statementParts, error) {
	var parts statementParts

	r.groupKey = state.groupKey
	parts.columns = r.allColumns()

	switch {
	case selectList != nil:
		var err error

		r.windowsAllowed = true
		parts.columns, err = selectList(r)
		r.windowsAllowed = false

		if err != nil {
			return parts, err
		}
	case state.projection != nil:
		var err error

		r.windowsAllowed = true
		parts.columns, err = state.projectionList(r, false)
		r.windowsAllowed = false

		if err != nil {
			return parts, err
		}
	}

	var err error

	if parts.from, err = r.fromClause(); err != nil {
		return parts, err
	}

	if parts.where, err = r.whereClause(state.wheres); err != nil {
		return parts, err
	}

	if parts.groupBy, err = r.groupByClause(state.groupKey); err != nil {
		return parts, err
	}

	if parts.having, err = r.havingClause(state.havings); err != nil {
		return parts, err
	}

	if parts.orderBy, err = r.orderByClause(state.orders); err != nil {
		return parts, err
	}

	// A reference that the first run didn't find is joined here. Without a filter this is always right.
	late, err := r.referenceClauses()
	parts.from += late

	return parts, err
}

func scanAll[R any](ctx context.Context, db *DB, statement string, args []any, destinationsOf func(*R) []any) ([]R, error) {
	rows, err := db.executor().QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, db.translate(err, "")
	}
	defer rows.Close()

	var result []R

	for rows.Next() {
		var row R
		if err := rows.Scan(destinationsOf(&row)...); err != nil {
			return nil, err
		}

		result = append(result, row)
	}

	return result, db.translate(rows.Err(), "")
}

// pointersTo returns the address of every element, as a slice of pointers.
func pointersTo[T any](rows []T) reflect.Value {
	pointers := reflect.MakeSlice(reflect.TypeFor[[]*T](), 0, len(rows))
	for index := range rows {
		pointers = reflect.Append(pointers, reflect.ValueOf(&rows[index]))
	}

	return pointers
}

// Like is true if the text matches the pattern, in a lambda. In the pattern, %
// stands for any text and _ for one character. Escape one of them with !. The
// case follows the column: PostgreSQL tells A from a, and MySQL doesn't with most collations.
// Use ILike to ignore the case on every database.
func Like(_, _ string) bool { panic(outsideLambda) }

// ILike is like Like, but ignores the case on every database. It lowers both
// sides, so an index on the column isn't used. PostgreSQL has linqpq.ILike, which is its
// own operator and can use a trigram index.
func ILike(_, _ string) bool { panic(outsideLambda) }

// JSONContains is true if the JSON column holds the document, in a lambda. A
// document holds another if every key and value of the other is in it, and
// every element of an array, so p.Tags holds []string{"a"} if "a" is a tag.
// PostgreSQL writes @> and MySQL writes JSON_CONTAINS.
func JSONContains(_, _ any) bool { panic(outsideLambda) }

// EscapeLike escapes the wildcards of a text, so a pattern like
// "%" + linq.EscapeLike(typed) + "%" finds the text itself.
func EscapeLike(text string) string { return escapeLike(text) }
