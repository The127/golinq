package linq

import (
	"reflect"
	"slices"
)

// Join combines each row of q with the rows of inner that have the same key,
// like an INNER JOIN. Each lambda reads one key. The result is a query of Pair
// rows, so every later lambda takes one parameter:
//
//	type userOrder = linq.Pair[User, Order]
//
//	linq.Join(db.Source[User](), db.Source[Order](),
//		func(u User) int { return u.ID },
//		func(o Order) int { return o.UserID },
//	).
//		Where(func(p userOrder) bool { return p.Right.Total > 60 && p.Left.Age >= 18 }).
//		Select(func(p userOrder) UserOrder { return UserOrder{Name: p.Left.Name, Total: p.Right.Total} })
//
// To join a third query, pass the joined query to Join again.
//
// Join is a function and not a method of Query, because Go can't give
// Query[T] a method that returns Query[Pair[T, U]]: Query[Pair[T, U]] would
// need the same method, and so on without end.
//
// A key is one value, or a struct literal with keyed fields for a composite key.
// The inner query can only have Where, because its order and paging can't be
// written correctly next to a join. Put them after the Join.
func Join[T, U, K any](q Query[T], inner Query[U], _ func(T) K, _ func(U) K) Query[Pair[T, U]] {
	outer, innerBound := q.nextLambda(), q.takeLambda()
	innerBound.rowType = reflect.TypeFor[U]()

	return Query[Pair[T, U]]{queryState: q.withJoin(reflect.TypeFor[Pair[T, U]](), inner.queryState, false, outer, innerBound)}
}

// LeftJoin is like Join, but keeps the rows of q that have no match. The right
// side of the Pair is then a pointer that is nil. Test it with p.Right == nil,
// and read a column that may be NULL with &p.Right.Total, which is a *int:
//
//	Select(func(p linq.Pair[User, *Order]) Row { return Row{Name: p.Left.Name, Total: &p.Right.Total} })
func LeftJoin[T, U, K any](q Query[T], inner Query[U], _ func(T) K, _ func(U) K) Query[Pair[T, *U]] {
	outer, innerBound := q.nextLambda(), q.takeLambda()
	innerBound.rowType = reflect.TypeFor[U]()

	return Query[Pair[T, *U]]{queryState: q.withJoin(reflect.TypeFor[Pair[T, *U]](), inner.queryState, true, outer, innerBound)}
}

// withJoin returns the state with one more join. The rows are then of type shape.
func (state queryState) withJoin(shape reflect.Type, inner queryState, nullable bool, outerKey, innerKey bound) queryState {
	spec := &joinSpec{
		innerType:   inner.entityType,
		nullable:    nullable,
		outerKey:    outerKey,
		innerKey:    innerKey,
		innerWheres: inner.wheres,

		ignoreFilters: inner.ignoreFilters,
	}
	switch {
	case len(inner.joins) > 0:
		spec.problem = "the inner query of a join can't have a join of its own"
	case len(inner.orders) > 0 || inner.skip != nil || inner.take != nil:
		spec.problem = "the inner query of a join can only have Where. Put OrderBy, Skip and Take after the join"
	}

	if inner.readsColumns() || state.readsColumns() {
		state.problem = "a join can't have a query after Select on either side yet. Join the entities, and Select after the Join"
	}

	state.joins = append(slices.Clone(state.joins), spec)
	state.entityType = shape

	return state
}
