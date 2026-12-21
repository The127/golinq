package linq

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
)

// Set is a query on the rows of T that a Session tracks. It works like a
// Query, except that it returns pointers, and the Session remembers them. If
// the Session tracks a row already, the Set returns the pointer it has and
// doesn't touch the changes you made to it. Get a Set from Session.Source.
//
// T needs a key. Select, the aggregates and GroupBy read values, not entities,
// so they track nothing. Call AsNoTracking for Join, which takes a Query.
type Set[T any] struct {
	session *Session
	query   Query[T]
}

// Source starts a query on the table of T whose rows the Session tracks.
func (s *Session) Source[T any]() Set[T] {
	return Set[T]{session: s, query: s.db.Source[T]()}
}

// WithLambda is what the precompiler puts in front of a call that takes a
// lambda, like Where. Don't call it yourself.
func (set Set[T]) WithLambda(body Node, args func() []any) Set[T] {
	set.query = set.query.WithLambda(body, args)
	return set
}

// IgnoreQueryFilters leaves out the filters of HasQueryFilter. See Query.IgnoreQueryFilters.
func (set Set[T]) IgnoreQueryFilters() Set[T] {
	set.query = set.query.IgnoreQueryFilters()
	return set
}

// Where keeps the rows that match. See Query.Where.
func (set Set[T]) Where[P ~func(T) bool | Predicate[T]](predicate P) Set[T] {
	var condition bound
	if stored, isStored := any(predicate).(Predicate[T]); isStored {
		condition = stored.take()
	} else {
		condition = set.query.nextLambda()
	}

	set.query.wheres = append(slices.Clone(set.query.wheres), condition)

	return set
}

// OrderBy replaces the sort order. See Query.OrderBy.
func (set Set[T]) OrderBy(_ func(T) any) Set[T] {
	set.query.orders = []order{{key: set.query.nextLambda()}}
	return set
}

// OrderByDescending sorts the rows from the highest to the lowest key.
func (set Set[T]) OrderByDescending(_ func(T) any) Set[T] {
	set.query.orders = []order{{key: set.query.nextLambda(), descending: true}}
	return set
}

// ThenBy sorts the rows that are equal so far by one more key.
func (set Set[T]) ThenBy(_ func(T) any) Set[T] {
	set.query.orders = append(slices.Clone(set.query.orders), order{key: set.query.nextLambda()})
	return set
}

// ThenByDescending sorts the rows that are equal so far by one more key, from the highest to the lowest.
func (set Set[T]) ThenByDescending(_ func(T) any) Set[T] {
	set.query.orders = append(slices.Clone(set.query.orders), order{key: set.query.nextLambda(), descending: true})
	return set
}

// Skip leaves out the first count rows.
func (set Set[T]) Skip(count int) Set[T] {
	set.query.skip = &count
	return set
}

// Take keeps the first count rows.
func (set Set[T]) Take(count int) Set[T] {
	set.query.take = &count
	return set
}

// Include loads a navigation property of the rows. See Query.Include. The
// related rows are copies, and the Session doesn't track them. The rows of the
// Set are tracked, also if the Session had them already: they get the related rows.
func (set Set[T]) Include(_ func(T) any) Set[T] {
	set.query.includes = append(slices.Clone(set.query.includes), includeStep{lambda: set.query.nextLambda()})
	return set
}

// ThenInclude loads a navigation property of the rows that the Include or
// ThenInclude before it loaded. See Query.ThenInclude.
func (set Set[T]) ThenInclude[P any](_ func(P) any) Set[T] {
	lambda := set.query.takeLambda()
	lambda.rowType = reflect.TypeFor[P]()
	set.query.includes = append(slices.Clone(set.query.includes), includeStep{lambda: lambda, deeper: true})

	return set
}

// CountRows runs SELECT COUNT(*) and ignores ordering and paging.
func (set Set[T]) CountRows(ctx context.Context) (int, error) { return set.query.CountRows(ctx) }

// Exists reports whether the query has at least one row.
func (set Set[T]) Exists(ctx context.Context) (bool, error) { return set.query.Exists(ctx) }

// SumOf adds up the selected values. See Query.SumOf.
func (set Set[T]) SumOf[V Number](ctx context.Context, _ func(T) V) (V, error) {
	total, err := aggregate[V](ctx, set.query.queryState, "SUM", set.query.nextLambda())
	if errors.Is(err, ErrNotFound) {
		return 0, nil
	}

	return total, err
}

// AvgOf returns the average of the selected values. See Query.AvgOf.
func (set Set[T]) AvgOf[V Number](ctx context.Context, _ func(T) V) (float64, error) {
	return aggregate[float64](ctx, set.query.queryState, "AVG", set.query.nextLambda())
}

// MinOf returns the smallest selected value. See Query.MinOf.
func (set Set[T]) MinOf[V any](ctx context.Context, _ func(T) V) (V, error) {
	return aggregate[V](ctx, set.query.queryState, "MIN", set.query.nextLambda())
}

// MaxOf returns the largest selected value. See Query.MaxOf.
func (set Set[T]) MaxOf[V any](ctx context.Context, _ func(T) V) (V, error) {
	return aggregate[V](ctx, set.query.queryState, "MAX", set.query.nextLambda())
}

// Select maps each row to R. The result is read only, so nothing is tracked. See Query.Select.
func (set Set[T]) Select[R any](_ func(T) R) Query[R] {
	taken := set.query.nextLambda()
	state := set.query.over().queryState
	state.projection = &taken

	return Query[R]{queryState: state}
}

// GroupBy puts the rows that have the same key in a group. See Query.GroupBy.
func (set Set[T]) GroupBy[K any](_ func(T) K) Grouped[K, T] {
	grouped := Grouped[K, T]{queryState: set.query.queryState}
	if len(set.query.orders) > 0 || set.query.skip != nil || set.query.take != nil {
		grouped.problem = "OrderBy, Skip and Take must come after GroupBy, where they sort and page the groups"
	}

	keyBody := set.query.nextLambda()
	grouped.groupKey = &keyBody

	return grouped
}

// AsNoTracking returns the query without tracking. Its rows are copies, which
// is what you want for a read-only endpoint.
func (set Set[T]) AsNoTracking() Query[T] {
	return set.query
}

// ToSQL returns the statement and arguments that ToList would run.
func (set Set[T]) ToSQL() (string, []any, error) {
	return set.query.ToSQL()
}

// ToList runs the query and returns pointers to its rows.
func (set Set[T]) ToList(ctx context.Context) ([]*T, error) {
	facts, err := set.session.factsOf(reflect.TypeFor[T]())
	if err != nil {
		return nil, err
	}

	loads, err := set.query.planIncludes()
	if err != nil {
		return nil, err
	}

	// The related rows go through the Session too, so first read the rows alone.
	reading := set.query
	reading.includes = nil

	rows, err := reading.ToList(ctx)
	if err != nil {
		return nil, err
	}

	tracked := make([]*T, len(rows))
	for index := range rows {
		tracked[index], _ = set.session.trackRead(facts, reflect.ValueOf(&rows[index])).pointer.Interface().(*T)
	}

	err = set.query.db.loadIncludes(ctx, reflect.ValueOf(tracked), loads, sessionTracker{set.session})

	return tracked, err
}

// First runs the query and returns a pointer to its first row. It returns
// ErrNotFound if no row matches.
func (set Set[T]) First(ctx context.Context) (*T, error) {
	rows, err := set.Take(1).ToList(ctx)
	if err != nil {
		return nil, err
	}

	if len(rows) == 0 {
		return nil, ErrNotFound
	}

	return rows[0], nil
}

// Single runs the query and returns a pointer to its only row. It returns ErrNotFound if no row
// matches and ErrMoreThanOne if several do.
func (set Set[T]) Single(ctx context.Context) (*T, error) {
	rows, err := set.Take(2).ToList(ctx)
	if err != nil {
		return nil, err
	}

	switch len(rows) {
	case 0:
		return nil, ErrNotFound
	case 1:
		return rows[0], nil
	}

	return nil, ErrMoreThanOne
}

// Last runs the query and returns a pointer to its last row. See Query.Last.
func (set Set[T]) Last(ctx context.Context) (*T, error) {
	reversed, err := set.query.reversed()
	if err != nil {
		return nil, err
	}

	set.query = reversed

	return set.First(ctx)
}

// All is true if every row meets the condition. See Query.All.
func (set Set[T]) All(ctx context.Context, _ func(T) bool) (bool, error) {
	return set.query.allMeet(ctx, set.query.nextLambda())
}

// Find returns the row with the key. If the Session tracks it already, Find
// returns that pointer without a query. It returns ErrNotFound if there is no
// such row.
func (set Set[T]) Find(ctx context.Context, key any) (*T, error) {
	facts, err := set.session.factsOf(reflect.TypeFor[T]())
	if err != nil {
		return nil, err
	}

	keyType := reflect.TypeFor[T]().Field(facts.key.Index).Type
	keyValue := reflect.ValueOf(key)

	if !keyValue.IsValid() || keyValue.Type() != keyType {
		return nil, fmt.Errorf("linq: the key of %s is a %s, not a %T", facts.entityType.Name(), keyType, key)
	}

	if known, found := set.session.byIdentity[identity{facts.entityType, key}]; found && known.state != stateAdded {
		pointer, _ := known.pointer.Interface().(*T)
		return pointer, nil
	}

	byKey := bound{
		body:    Binary{Op: OpEqual, Left: Field{Name: facts.key.Name}, Right: Param{Index: 0}},
		args:    []any{key},
		rowType: facts.entityType,
	}
	set.query.wheres = append(set.query.wheres, byKey)

	return set.First(ctx)
}
