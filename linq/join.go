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
// A query after Select can be either side. It joins as a derived table, a subquery in the JOIN.
//
// To join a third query, pass the joined query to Join again.
//
// Join is a function and not a method of Query, because Go can't give
// Query[T] a method that returns Query[Pair[T, U]]: Query[Pair[T, U]] would
// need the same method, and so on without end.
//
// A key is one value, or a struct literal with keyed fields for a composite key.
// Each query can have Where, OrderBy, Skip and Take before the join. They apply
// to that query alone, so Take(5) joins the first five rows of it. golinq writes
// a query with an order or paging as a subquery in the join. To order or page the
// joined rows, write the call after the Join.
func Join[T, U, K any](q Query[T], inner Query[U], _ func(T) K, _ func(U) K) Query[Pair[T, U]] {
	outer, innerBound := q.nextLambda(), q.takeLambda()
	innerBound.rowType = reflect.TypeFor[U]()
	q = q.over().beforeJoin()

	return Query[Pair[T, U]]{queryState: q.withJoin(reflect.TypeFor[Pair[T, U]](), inner.over().queryState, false, outer, innerBound)}
}

// LeftJoin is like Join, but keeps the rows of q that have no match. The right
// side of the Pair is then a pointer that is nil. Test it with p.Right == nil,
// and read a column that may be NULL with &p.Right.Total, which is a *int:
//
//	Select(func(p linq.Pair[User, *Order]) Row { return Row{Name: p.Left.Name, Total: &p.Right.Total} })
func LeftJoin[T, U, K any](q Query[T], inner Query[U], _ func(T) K, _ func(U) K) Query[Pair[T, *U]] {
	outer, innerBound := q.nextLambda(), q.takeLambda()
	innerBound.rowType = reflect.TypeFor[U]()
	q = q.over().beforeJoin()

	return Query[Pair[T, *U]]{queryState: q.withJoin(reflect.TypeFor[Pair[T, *U]](), inner.over().queryState, true, outer, innerBound)}
}

// beforeJoin makes a query that has paging a table of its own. Otherwise the paging would
// count the joined rows and not the rows of this query. A query that has joins can't be one.
func (q Query[T]) beforeJoin() Query[T] {
	if q.skip == nil && q.take == nil {
		return q
	}

	if len(q.joins) > 0 {
		q.problem = "Skip and Take before a Join count the rows of the first query, and this query has joins already. Put them after the last Join"
		return q
	}

	q.queryState = q.asTable()

	return q
}

// asTable returns a query that reads the rows of this one as a derived table, with its conditions,
// order and paging inside. It has the same entity, so it reads the same fields.
func (state queryState) asTable() queryState {
	entity := state.derivedEntity()
	if entity == nil {
		entity = state.db.mapping.forType(leafTypes(state.entityType)[0])
	}

	return queryState{db: state.db, entityType: state.entityType, derived: &derivation{inner: state, entity: entity, wrapsEntity: true}}
}

// withJoin returns the state with one more join. The rows are then of type shape.
func (state queryState) withJoin(shape reflect.Type, inner queryState, nullable bool, outerKey, innerKey bound) queryState {
	spec := &joinSpec{
		derived:     inner.derived,
		innerType:   inner.entityType,
		nullable:    nullable,
		outerKey:    outerKey,
		innerKey:    innerKey,
		innerWheres: inner.wheres,

		ignoreFilters: inner.ignoreFilters,
	}
	switch {
	case inner.problem != "":
		spec.problem = inner.problem
	case len(inner.joins) > 0:
		spec.problem = "the inner query of a join can't have a join of its own"
	case len(inner.orders) > 0 || inner.skip != nil || inner.take != nil:
		// The order and the paging belong to the inner query, so it is a table of its own, with its filters and conditions.
		spec.derived, spec.innerWheres, spec.ownTable = inner.asTable().derived, nil, true
	}

	state.joins = append(slices.Clone(state.joins), spec)
	state.entityType = shape

	return state
}
