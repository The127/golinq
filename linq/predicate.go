package linq

import (
	"errors"
	"reflect"
)

// Predicate is a condition on the rows of T that you keep in a variable and
// use in many queries, like Expression<Func<T, bool>> in C#.
//
//	adult := linq.NewPredicate(func(u User) bool { return u.Age >= minAge })
//	adults := db.Source[User]().Where(adult)
//
// A Predicate reads the variables it captured when a query takes it, not when
// you create it. Change minAge between two queries and the second one sees the new value.
type Predicate[T any] struct {
	// fn is the condition as written. Keeping it in the rewritten code means
	// the compiler still sees the variables the condition captures.
	fn   func(T) bool
	body Node
	args func() []any
}

// NewPredicate creates a Predicate from a function literal with a single
// return statement. The golinq precompiler translates it, so build with golinq.
func NewPredicate[T any](condition func(T) bool) Predicate[T] { return Predicate[T]{fn: condition} }

// WithLambda is what the precompiler puts after NewPredicate. Don't call it yourself.
func (predicate Predicate[T]) WithLambda(body Node, args func() []any) Predicate[T] {
	predicate.body, predicate.args = body, args
	return predicate
}

func (predicate Predicate[T]) take() bound {
	body, args, err := predicate.translation()
	if err != nil {
		panic(err)
	}

	return bound{body: body, args: args, rowType: reflect.TypeFor[T]()}
}

// translated is what the renderer needs from a captured Predicate, whatever its T.
type translated interface {
	translation() (Node, []any, error)
}

func (predicate Predicate[T]) translation() (Node, []any, error) {
	if predicate.body == nil {
		return nil, nil, errors.New(notPrecompiled)
	}

	var args []any
	if predicate.args != nil {
		args = predicate.args()
	}

	return predicate.body, args, nil
}

// And is true for the rows where both predicates are.
//
// The result holds both predicates and reads their translations when a query
// takes it, so each keeps its own captured values.
func (predicate Predicate[T]) And(other Predicate[T]) Predicate[T] {
	return Predicate[T]{
		body: Binary{Op: OpAnd, Left: Apply{Predicate: Param{Index: 0}}, Right: Apply{Predicate: Param{Index: 1}}},
		args: func() []any { return []any{predicate, other} },
	}
}

// Or is true for the rows where at least one of the predicates is.
func (predicate Predicate[T]) Or(other Predicate[T]) Predicate[T] {
	return Predicate[T]{
		body: Binary{Op: OpOr, Left: Apply{Predicate: Param{Index: 0}}, Right: Apply{Predicate: Param{Index: 1}}},
		args: func() []any { return []any{predicate, other} },
	}
}

// Not is true for the rows where the predicate is not.
func (predicate Predicate[T]) Not() Predicate[T] {
	return Predicate[T]{
		body: Not{Operand: Apply{Predicate: Param{Index: 0}}},
		args: func() []any { return []any{predicate} },
	}
}
