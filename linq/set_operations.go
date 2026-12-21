package linq

import "reflect"

// compound is the statement of a set operation: the rows of two queries combined with
// UNION, UNION ALL, INTERSECT or EXCEPT.
type compound struct {
	operator    string
	left, right queryState
}

// Union has the rows of both queries, each one once, like UNION. The queries read the same
// type. Both select values of the same shape, or neither does. The query goes on after it
// with Where, OrderBy, Skip, Take and the rest.
func (q Query[T]) Union(other Query[T]) Query[T] { return q.combine("UNION", other) }

// Concat has the rows of both queries, also the ones that appear twice, like UNION ALL.
func (q Query[T]) Concat(other Query[T]) Query[T] { return q.combine("UNION ALL", other) }

// Intersect has the rows that both queries have, like INTERSECT.
func (q Query[T]) Intersect(other Query[T]) Query[T] { return q.combine("INTERSECT", other) }

// Except has the rows of this query that the other one doesn't have, like EXCEPT.
func (q Query[T]) Except(other Query[T]) Query[T] { return q.combine("EXCEPT", other) }

// combine makes a query that reads the result of the set operation as a derived table.
func (q Query[T]) combine(operator string, other Query[T]) Query[T] {
	left, right := q.queryState, other.queryState

	if problem := setOperationProblem(left, right); problem != "" {
		q.problem = problem
		return q
	}

	derived := &derivation{compound: &compound{operator: operator, left: left, right: right}}

	if left.projection != nil {
		derived.entity = derivedEntityOf(projectionItems(left.projection.body))
	} else {
		entityType := reflect.TypeFor[T]()

		if err := q.db.mapping.validate(entityType); err != nil {
			q.problem = err.Error()
			return q
		}

		// The derived table has the columns of the entity, so the rows are read like any entity.
		derived.entity, derived.entityRows, derived.wrapsEntity = q.db.mapping.forType(entityType), true, true
	}

	return Query[T]{
		queryState: queryState{db: q.db, entityType: reflect.TypeFor[T](), derived: derived},
	}
}

func setOperationProblem(left, right queryState) string {
	switch {
	case left.problem != "":
		return left.problem
	case right.problem != "":
		return right.problem
	case left.db != right.db:
		return "the queries of a set operation belong to different databases"
	case left.lock != nil || right.lock != nil:
		return "a row lock can't go into a set operation, because the database refuses FOR UPDATE with UNION"
	case len(left.includes) > 0 || len(right.includes) > 0:
		return "Include loads the rows of one query and can't go before a set operation. Put the Include after it"
	case (left.projection == nil) != (right.projection == nil):
		return "both queries of a set operation have to Select values, or neither"
	case left.projection != nil && len(projectionItems(left.projection.body)) != len(projectionItems(right.projection.body)):
		return "the queries of a set operation have to select the same number of values"
	}

	if _, _, isPair := pairTypes(left.entityType); isPair && left.projection == nil {
		return "a query of joined rows can't be combined as it is, pick the columns you need with Select"
	}

	return ""
}

// statement writes the set operation. Each side is a SELECT of its own. A side with an order or a
// page is wrapped in a SELECT, because SQLite doesn't accept parentheses around a side.
func (c compound) statement(previous []any) (string, []any, error) {
	left, args, err := c.left.sideStatement(previous, "left")
	if err != nil {
		return "", nil, err
	}

	right, args, err := c.right.sideStatement(args, "right")
	if err != nil {
		return "", nil, err
	}

	return left + " " + c.operator + " " + right, args, nil
}

func (state queryState) sideStatement(previous []any, alias string) (string, []any, error) {
	var selectList func(*renderer) (string, error)

	if state.projection != nil {
		selectList = func(r *renderer) (string, error) { return state.projectionList(r, true) }
	}

	statement, args, err := state.build(previous, selectList)
	if err != nil {
		return "", nil, err
	}

	if len(state.orders) > 0 || state.skip != nil || state.take != nil {
		statement = "SELECT * FROM (" + statement + ") AS " + state.db.dialect.QuoteIdentifier(alias)
	}

	return statement, args, nil
}
