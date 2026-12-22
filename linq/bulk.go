package linq

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// rawSQL is a statement that FromSQL gave, which the query reads rows from.
type rawSQL struct {
	statement string
	args      []any
}

// FromSQL starts a query on the rows of your own statement. The statement has to
// return a column for every mapped field of T, named like the column, as
// SELECT * does. Write the placeholders of your database, like $1 for PostgreSQL
// and ? for MySQL, and pass their values:
//
//	db.FromSQL[User]("SELECT * FROM users WHERE age > $1", 18).Where(...)
//
// The query goes on like any other, and golinq writes your statement as a
// subquery in FROM. That means it can't end in a semicolon, and a Select that
// takes arguments after it is an error, because the placeholders of your
// statement would be numbered wrong.
func (db *DB) FromSQL[T any](statement string, args ...any) Query[T] {
	query := db.Source[T]()
	query.raw = &rawSQL{statement: strings.TrimSpace(statement), args: args}

	return query
}

// FromSQL starts a query on the rows of your own statement, and the Session
// tracks the rows. See DB.FromSQL.
func (s *Session) FromSQL[T any](statement string, args ...any) Set[T] {
	return Set[T]{session: s, query: s.db.FromSQL[T](statement, args...)}
}

// ExecuteSQL runs a statement that doesn't return rows, like an UPDATE, and says
// how many rows it changed. Write the placeholders of your database. A Session
// doesn't know about the change.
func (db *DB) ExecuteSQL(ctx context.Context, statement string, args ...any) (int64, error) {
	result, err := db.executor().ExecContext(ctx, statement, argumentsFor(db.dialect, args)...)
	if err != nil {
		return 0, db.translate(err, "")
	}

	return result.RowsAffected()
}

// ExecuteDelete deletes the rows that match with one DELETE and says how many it
// deleted. The rows are not loaded, so a Session doesn't know about the delete,
// and interceptors and triggers don't run. A query with Skip, Take, a join or a
// Select can't be deleted.
func (q Query[T]) ExecuteDelete(ctx context.Context) (int64, error) {
	return q.executeBulk(ctx, nil)
}

// ExecuteUpdate sets columns of the rows that match with one UPDATE and says how
// many it changed. The function returns a struct literal that names the fields to
// set, and its values can read the row:
//
//	q.Where(func(a Account) bool { return a.Balance < 0 }).
//		ExecuteUpdate(ctx, func(a Account) Account { return Account{Balance: a.Balance * 2, Note: "reviewed"} })
//
// The key can't be set. Like ExecuteDelete, it doesn't load the rows, so a
// Session doesn't know about the change. A version field goes up by one, unless the function sets it.
func (q Query[T]) ExecuteUpdate(ctx context.Context, _ func(T) T) (int64, error) {
	set := q.nextLambda()

	return q.executeBulk(ctx, &set)
}

// ExecuteDelete deletes the rows that match. See Query.ExecuteDelete.
func (set Set[T]) ExecuteDelete(ctx context.Context) (int64, error) {
	return set.query.ExecuteDelete(ctx)
}

// ExecuteUpdate sets columns of the rows that match. See Query.ExecuteUpdate.
func (set Set[T]) ExecuteUpdate(ctx context.Context, _ func(T) T) (int64, error) {
	setter := set.query.nextLambda()

	return set.query.executeBulk(ctx, &setter)
}

func (q Query[T]) executeBulk(ctx context.Context, set *bound) (int64, error) {
	statement, args, err := q.bulkStatement(set)
	if err != nil {
		return 0, err
	}

	result, err := q.db.executor().ExecContext(ctx, statement, args...)
	if err != nil {
		return 0, q.db.translate(err, q.db.mapping.forType(q.entityType).Table)
	}

	return result.RowsAffected()
}

// bulkStatement writes the DELETE, or the UPDATE if there is something to set.
func (state queryState) bulkStatement(set *bound) (string, []any, error) {
	if err := state.bulkProblem(); err != nil {
		return "", nil, err
	}

	if err := state.db.mapping.validate(state.entityType); err != nil {
		return "", nil, err
	}

	entity := state.db.mapping.forType(state.entityType)
	r := newRenderer(state.db.dialect, state.db.mapping, entity)
	r.functions, r.ignoreFilters = state.db.functions, state.ignoreFilters

	// The alias lets the conditions and the values read the row like in a query.
	target := r.quote(entity.Table) + " AS " + r.quote(r.rows[0].alias)

	assignments := ""

	if set != nil {
		var err error
		if assignments, err = r.assignments(entity, *set, "ExecuteUpdate"); err != nil {
			return "", nil, err
		}
	}

	where, err := r.whereClause(state.wheres)
	if err != nil {
		return "", nil, err
	}

	if len(r.referenceList) > 0 {
		return "", nil, errors.New("linq: ExecuteDelete and ExecuteUpdate can't follow a ManyToOne field in a condition. Use a subquery, like db.Source[User]().Where(...).Any()")
	}

	if set == nil {
		return "DELETE FROM " + target + where, r.args, nil
	}

	return "UPDATE " + target + " SET " + assignments + where, r.args, nil
}

func (state queryState) bulkProblem() error {
	switch {
	case state.problem != "":
		return errors.New("linq: " + state.problem)
	case state.projection != nil || state.derived != nil:
		return errors.New("linq: ExecuteDelete and ExecuteUpdate work on the rows of a table, not after Select")
	case len(state.joins) > 0:
		return errors.New("linq: ExecuteDelete and ExecuteUpdate can't have a join. Use a subquery in Where")
	case state.skip != nil || state.take != nil:
		return errors.New("linq: ExecuteDelete and ExecuteUpdate can't have Skip or Take. Select the keys with Take and use them in Where")
	case state.groupKey != nil:
		return errors.New("linq: ExecuteDelete and ExecuteUpdate can't follow GroupBy")
	case state.raw != nil:
		return errors.New("linq: ExecuteDelete and ExecuteUpdate can't follow FromSQL. Write the statement and run it with ExecuteSQL")
	}

	return nil
}

// assignments writes the SET list from the fields of the struct literal.
func (r *renderer) assignments(entity *EntityMap, set bound, method string) (string, error) {
	projection, isLiteral := set.body.(Projection)
	if !isLiteral || len(projection.Items) == 0 {
		return "", fmt.Errorf("linq: %s needs a function that returns a struct literal with the fields to set, like func(a Account) Account { return Account{Balance: 0} }", method)
	}

	items := make([]string, len(projection.Items))

	for index, item := range projection.Items {
		field, found := entity.fieldNamed(item.Field)

		switch {
		case !found:
			return "", fmt.Errorf("linq: %s has no mapped field %s to set", entity.Table, item.Field)
		case field.Name == entity.Key:
			return "", fmt.Errorf("linq: %s can't set the key %s", method, field.Name)
		}

		value, err := r.assignedValue(field, item.Value, set)
		if err != nil {
			return "", err
		}

		items[index] = r.quote(field.Column) + " = " + value
	}

	raised, err := r.versionRaise(entity, projection, set)
	if err != nil {
		return "", err
	}

	return strings.Join(append(items, raised...), ", "), nil
}

// versionRaise writes the assignment that raises the version of the row, unless the function sets
// it. Without it, a Session that read the row before would save over the change without a conflict.
// PostgreSQL keeps an xmin version itself.
func (r *renderer) versionRaise(entity *EntityMap, projection Projection, set bound) ([]string, error) {
	for _, field := range entity.Fields {
		if !field.Version || field.Xmin || slices.ContainsFunc(projection.Items, func(item ProjectionItem) bool { return item.Field == field.Name }) {
			continue
		}

		raised, err := r.renderBody(bound{
			body:    Binary{Op: OpAdd, Left: Field{Name: field.Name}, Right: Const{Value: 1}},
			args:    set.args,
			rowType: set.rowType,
		})
		if err != nil {
			return nil, err
		}

		return []string{r.quote(field.Column) + " = " + raised}, nil
	}

	return nil, nil
}

// assignedValue writes the value that a field is set to. A JSON field gets the JSON text of a
// value that the function captured, like a struct or a nil pointer. Anything else is SQL that reads
// the database, like another column, and is written as it is.
func (r *renderer) assignedValue(field FieldMap, value Node, set bound) (string, error) {
	if field.JSON {
		switch node := value.(type) {
		case Const:
			return r.bindArgument(jsonValue{node.Value}), nil
		case Param:
			captured := set.args
			if node.Index < len(captured) {
				return r.bindArgument(jsonValue{captured[node.Index]}), nil
			}
		}
	}

	return r.renderBody(bound{body: value, args: set.args, rowType: set.rowType})
}

// rawSource writes the statement of FromSQL as the table of the query.
func (r *renderer) rawSource() (string, error) {
	if len(r.args) > 0 {
		return "", errors.New("linq: FromSQL can't go with a Select that takes arguments, because the placeholders of the statement are numbered from 1. Write the values into the statement, or Select plain columns")
	}

	r.args = argumentsFor(r.dialect, r.raw.args)

	return "(" + r.raw.statement + ") AS " + r.quote(r.rows[0].alias), nil
}
