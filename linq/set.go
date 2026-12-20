package linq

import (
	"context"
	"fmt"
	"reflect"
	"slices"
)

// Set is a query on the rows of T that a Session tracks. It works like a
// Query, except that it returns pointers, and the Session remembers them. If
// the Session tracks a row already, the Set returns the pointer it has and
// doesn't touch the changes you made to it. Get a Set from Session.Source.
//
// T needs a key. Call AsNoTracking to get a Query that tracks nothing, which
// you need for Select, aggregates and Include.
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

	rows, err := set.query.ToList(ctx)
	if err != nil {
		return nil, err
	}

	tracked := make([]*T, len(rows))
	for index := range rows {
		tracked[index], _ = set.session.trackRead(facts, reflect.ValueOf(&rows[index])).pointer.Interface().(*T)
	}

	return tracked, nil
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
