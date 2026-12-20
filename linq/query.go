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

// DB is a database connection with a dialect and the entity mapping.
type DB struct {
	conn    *sql.DB
	dialect Dialect
	mapping *Mapping
	// interceptors hook into SaveChanges, see Intercept.
	interceptors interceptors
	// triggers run the triggers of Triggers, as an interceptor.
	triggers triggerRegistry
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

// queryState is what Query and Projected share. Methods copy it, so a query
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
	// problem is something the query asked for that can't work. The statement reports it.
	problem string
}

// joinSpec is one JOIN of a query, from Join or LeftJoin.
type joinSpec struct {
	innerType reflect.Type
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

	q.wheres = append(slices.Clone(q.wheres), condition)

	return q
}

// OrderBy replaces the sort order. Use ThenBy to add more keys.
func (q Query[T]) OrderBy(key func(T) any) Query[T] {
	q.orders = []order{{key: q.nextLambda()}}
	return q
}

// OrderByDescending sorts the rows from the highest to the lowest key.
func (q Query[T]) OrderByDescending(key func(T) any) Query[T] {
	q.orders = []order{{key: q.nextLambda(), descending: true}}
	return q
}

// ThenBy sorts the rows that are equal so far by one more key.
func (q Query[T]) ThenBy(key func(T) any) Query[T] {
	q.orders = append(slices.Clone(q.orders), order{key: q.nextLambda()})
	return q
}

// ThenByDescending sorts the rows that are equal so far by one more key, from the highest to the lowest.
func (q Query[T]) ThenByDescending(key func(T) any) Query[T] {
	q.orders = append(slices.Clone(q.orders), order{key: q.nextLambda(), descending: true})
	return q
}

// Skip leaves out the first count rows.
func (q Query[T]) Skip(count int) Query[T] {
	q.skip = &count
	return q
}

// Take keeps the first count rows.
func (q Query[T]) Take(count int) Query[T] {
	q.take = &count
	return q
}

// ToSQL returns the statement and arguments that ToList would run.
func (q Query[T]) ToSQL() (string, []any, error) {
	return q.sqlFor(nil)
}

// ToList runs the query and returns its rows.
func (q Query[T]) ToList(ctx context.Context) ([]T, error) {
	if _, _, isPair := pairTypes(q.entityType); isPair {
		return nil, errors.New("linq: a query of joined rows can't be read as it is, pick the columns you need with Select")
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
			destinations[index] = reflect.ValueOf(row).Elem().Field(field.Index).Addr().Interface()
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

// CountRows runs SELECT COUNT(*) and ignores ordering and paging.
func (q Query[T]) CountRows(ctx context.Context) (int, error) { return q.countRows(ctx) }

func (state queryState) countRows(ctx context.Context) (int, error) {
	counting := state
	counting.orders, counting.skip, counting.take = nil, nil, nil

	statement, args, err := counting.sqlFor(func(*renderer) (string, error) { return "COUNT(*)", nil })
	if err != nil {
		return 0, err
	}

	var count int

	err = state.db.conn.QueryRowContext(ctx, statement, args...).Scan(&count)

	return count, err
}

// Exists reports whether the query has at least one row.
func (q Query[T]) Exists(ctx context.Context) (bool, error) {
	probing := q
	probing.orders, probing.skip = nil, nil
	one := 1
	probing.take = &one

	statement, args, err := probing.sqlFor(func(*renderer) (string, error) { return "1", nil })
	if err != nil {
		return false, err
	}

	rows, err := q.db.conn.QueryContext(ctx, statement, args...)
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
	total, err := aggregate[T, V](ctx, q, "SUM", q.nextLambda())
	if errors.Is(err, ErrNotFound) {
		return 0, nil
	}

	return total, err
}

// AvgOf returns the average of the selected values, or ErrNotFound if there are no rows.
// The average of integers is a float64, because the database does not round it.
func (q Query[T]) AvgOf[V Number](ctx context.Context, _ func(T) V) (float64, error) {
	return aggregate[T, float64](ctx, q, "AVG", q.nextLambda())
}

// MinOf returns the smallest selected value, or ErrNotFound if there are no rows.
func (q Query[T]) MinOf[V any](ctx context.Context, _ func(T) V) (V, error) {
	return aggregate[T, V](ctx, q, "MIN", q.nextLambda())
}

// MaxOf returns the largest selected value, or ErrNotFound if there are no rows.
func (q Query[T]) MaxOf[V any](ctx context.Context, _ func(T) V) (V, error) {
	return aggregate[T, V](ctx, q, "MAX", q.nextLambda())
}

func aggregate[T, V any](ctx context.Context, q Query[T], function string, selector bound) (V, error) {
	var none V

	aggregating := q
	aggregating.orders, aggregating.skip, aggregating.take = nil, nil, nil

	statement, args, err := aggregating.sqlFor(func(r *renderer) (string, error) {
		selected, err := r.renderBody(selector)
		return function + "(" + selected + ")", err
	})
	if err != nil {
		return none, err
	}

	// The aggregate of no rows is NULL.
	var result sql.Null[V]
	if err := q.db.conn.QueryRowContext(ctx, statement, args...).Scan(&result); err != nil {
		return none, err
	}

	if !result.Valid {
		return none, ErrNotFound
	}

	return result.V, nil
}

// Projected is a query after Select. It can only be read.
type Projected[R any] struct {
	queryState
	projection bound
}

// Select maps each row to R. The lambda must return a struct literal with
// keyed fields, or a single value.
func (q Query[T]) Select[R any](projection func(T) R) Projected[R] {
	return Projected[R]{queryState: q.queryState, projection: q.nextLambda()}
}

// Distinct drops the rows that repeat. Note that Postgres only allows a sort by
// something that is selected, so sort by the selected value, or not at all.
func (p Projected[R]) Distinct() Projected[R] {
	p.distinct = true
	return p
}

// ToSQL returns the SQL and the arguments of the query.
func (p Projected[R]) ToSQL() (string, []any, error) {
	return p.sqlFor(p.selectList)
}

func (p Projected[R]) selectList(r *renderer) (string, error) {
	items := projectionItems(p.projection.body)

	rendered := make([]string, len(items))
	for index, item := range items {
		value, err := r.renderBody(bound{body: item.Value, args: p.projection.args, rowType: p.projection.rowType})
		if err != nil {
			return "", err
		}

		rendered[index] = value
	}

	return strings.Join(rendered, ", "), nil
}

// ToList runs the query and returns the projected values.
func (p Projected[R]) ToList(ctx context.Context) ([]R, error) {
	if len(p.includes) > 0 {
		return nil, errors.New("linq: Include loads the rows of a query, and Select picks columns instead. Drop one of them, or Select the related column with a reference like o.User.Row.Name")
	}

	statement, args, err := p.ToSQL()
	if err != nil {
		return nil, err
	}

	items := projectionItems(p.projection.body)

	return scanAll(ctx, p.db, statement, args, func(row *R) []any {
		if items[0].Field == "" {
			return []any{row}
		}

		destinations := make([]any, len(items))
		for index, item := range items {
			destinations[index] = reflect.ValueOf(row).Elem().FieldByName(item.Field).Addr().Interface()
		}

		return destinationsFor(p.db.dialect, destinations)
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
	for _, entityType := range leafTypes(state.entityType) {
		if err := state.db.mapping.validate(entityType); err != nil {
			return "", nil, err
		}
	}

	r := newRenderer(state.db.dialect, state.db.mapping, state.db.mapping.forType(leafTypes(state.entityType)[0]))
	for _, join := range state.joins {
		if join.problem != "" {
			return "", nil, errors.New("linq: " + join.problem)
		}

		r.rows = append(r.rows, source{alias: r.newAlias(), entity: state.db.mapping.forType(join.innerType)})
		r.joins = append(r.joins, join)
		r.topLevel[len(r.rows)-1] = true
	}

	// The pieces are rendered in the order of the SQL text, because arguments
	// are numbered in that order.
	if state.problem != "" {
		return "", nil, errors.New("linq: " + state.problem)
	}

	r.groupKey = state.groupKey
	columns := r.allColumns()

	if selectList != nil {
		var err error
		if columns, err = selectList(r); err != nil {
			return "", nil, err
		}
	}

	from, err := r.fromClause()
	if err != nil {
		return "", nil, err
	}

	where, err := r.whereClause(state.wheres)
	if err != nil {
		return "", nil, err
	}

	groupBy, err := r.groupByClause(state.groupKey)
	if err != nil {
		return "", nil, err
	}

	having, err := r.havingClause(state.havings)
	if err != nil {
		return "", nil, err
	}

	orderBy, err := r.orderByClause(state.orders)
	if err != nil {
		return "", nil, err
	}

	keyword := "SELECT "
	if state.distinct {
		keyword = "SELECT DISTINCT "
	}

	statement := keyword + columns + from + r.referenceJoins + where + groupBy + having + orderBy + r.dialect.Paging(state.take, state.skip)

	return statement, r.args, nil
}

func scanAll[R any](ctx context.Context, db *DB, statement string, args []any, destinationsOf func(*R) []any) ([]R, error) {
	rows, err := db.conn.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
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

	return result, rows.Err()
}

// pointersTo returns the address of every element, as a slice of pointers.
func pointersTo[T any](rows []T) reflect.Value {
	pointers := reflect.MakeSlice(reflect.TypeFor[[]*T](), 0, len(rows))
	for index := range rows {
		pointers = reflect.Append(pointers, reflect.ValueOf(&rows[index]))
	}

	return pointers
}
