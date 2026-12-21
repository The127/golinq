package linq

import "reflect"

// over returns a query that reads the result of the Select before it, if
// there is one. The statement of the Select becomes a derived table, which is
// a subquery in FROM, and the calls that follow go around it:
//
//	SELECT ... FROM (SELECT user_id AS "UserID", SUM(total) AS "Total" FROM orders GROUP BY user_id) AS t0 WHERE ...
//
// So a condition on a computed column or an aggregate works, and so does a
// second Select. A query that didn't Select is returned as it is.
//
// The columns of the derived table are named like the fields of the projected
// struct, so only a Select of a struct with keyed fields can go on.
func (q Query[T]) over() Query[T] {
	if q.projection == nil {
		return q
	}

	items := projectionItems(q.projection.body)
	problem := ""

	switch {
	case len(q.includes) > 0:
		problem = "Include loads the rows of a query, and Select picks columns instead. Drop one of them, or Select the related column with a reference like o.User.Row.Name"
	}

	if problem != "" {
		q.problem = problem
		return q
	}

	inner := q.queryState
	derived := &derivation{
		inner:      inner,
		selectList: func(r *renderer) (string, error) { return inner.projectionList(r, true) },
		entity:     derivedEntityOf(items),
	}

	return Query[T]{
		queryState:     queryState{db: q.db, entityType: reflect.TypeFor[T](), derived: derived},
		pendingLambdas: q.pendingLambdas,
	}
}

// derivedEntityOf describes the derived table of a Select. Its columns are named like the fields of the projected struct.
func derivedEntityOf(items []ProjectionItem) *EntityMap {
	entity := &EntityMap{Table: "derived", Fields: make([]FieldMap, len(items))}
	for index, item := range items {
		entity.Fields[index] = FieldMap{Name: item.Field, Column: item.Field, Index: index}
	}

	if items[0].Field == "" {
		// A single value has no name of its own, so its column is called Value.
		entity.scalar = true
		entity.Fields[0] = FieldMap{Name: "Value", Column: "Value"}
	}

	return entity
}
