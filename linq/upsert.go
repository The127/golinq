package linq

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// UpsertDialect is a dialect that can insert a row, or change the row that it clashes with.
type UpsertDialect interface {
	// UpsertClause is what follows the VALUES of the INSERT. The conflict columns are quoted, and
	// each assignment is "column = value". Without assignments the row that exists stays as it is,
	// and keyColumn, a quoted column, is there for a database that can only say it by setting a column to itself.
	UpsertClause(conflict, assignments []string, keyColumn string) string
	// IncomingColumn reads a quoted column of the row that was proposed for insertion, in the
	// assignments.
	IncomingColumn(quotedColumn string) string
}

// Upsert inserts the row. If a row with the same values in the fields of the first function
// exists, it changes that row instead, in one statement, so callers at the same time can't both
// insert it or fail. The first function names the fields of a unique index or of the key, like
// HasIndex does. The second function gets the row that exists and the row that you pass, and
// returns a struct literal that names the fields to set:
//
//	rows, err := db.Source[Tag]().Upsert(ctx, &tag,
//		func(t Tag) any { return TagName{RepositoryID: t.RepositoryID, Name: t.Name} },
//		func(existing, incoming Tag) Tag {
//			return Tag{ManifestID: incoming.ManifestID, Version: existing.Version + 1}
//		})
//
// When it returns, row holds the row as stored, with its key and the other values that the
// database gave it, also if it was the row that existed. It returns how many rows it wrote, which
// is always one. Like ExecuteUpdate, it raises a version field by one, unless the update sets it, and a
// Session doesn't know about it.
//
// On MySQL the first function is only checked, because MySQL reacts to every unique key of the
// table. The update can't set a field of the first function.
func (q Query[T]) Upsert(ctx context.Context, row *T, _ func(T) any, _ func(existing, incoming T) T) (int64, error) {
	return q.upsert(ctx, row, true)
}

// InsertIgnore inserts the row. If a row with the same values in the fields of the function
// exists, it does nothing, and row holds the row that exists. It returns 1 if it inserted the
// row, and 0 if the row existed. See Upsert for the function.
func (q Query[T]) InsertIgnore(ctx context.Context, row *T, _ func(T) any) (int64, error) {
	return q.upsert(ctx, row, false)
}

// Upsert inserts the row or changes the row that it clashes with. See Query.Upsert.
func (set Set[T]) Upsert(ctx context.Context, row *T, _ func(T) any, _ func(existing, incoming T) T) (int64, error) {
	return set.query.upsert(ctx, row, true)
}

// InsertIgnore inserts the row or leaves the row that it clashes with. See Query.InsertIgnore.
func (set Set[T]) InsertIgnore(ctx context.Context, row *T, _ func(T) any) (int64, error) {
	return set.query.upsert(ctx, row, false)
}

func (q Query[T]) upsert(ctx context.Context, row *T, withUpdate bool) (int64, error) {
	build, err := q.upsertBuilder(row, withUpdate)
	if err != nil {
		return 0, err
	}

	statement, err := build()
	if err != nil {
		return 0, err
	}

	return statement.run(ctx, q.db.executor(), q.db, row)
}

// upsertBuilder checks the call and takes its functions, and returns what builds the statement. It
// reads the row when it is called, so a Session can call it in SaveChanges, after the inserts have
// given their keys.
func (q Query[T]) upsertBuilder(row *T, withUpdate bool) (func() (upsertStatement, error), error) {
	if row == nil {
		return nil, errors.New("linq: Upsert needs a pointer to a row, not nil")
	}

	var problems []error

	conflict := fieldNamesOf(&q.pendingLambdas, q.entityType, &problems)

	var update bound
	if withUpdate {
		update = q.nextLambda()
	}

	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}

	if len(q.wheres) > 0 || q.projection != nil || q.derived != nil || len(q.joins) > 0 || q.raw != nil {
		return nil, errors.New("linq: Upsert and InsertIgnore work on db.Source[T]() itself, without Where, Select or a join")
	}

	return func() (upsertStatement, error) {
		return q.upsertStatement(reflect.ValueOf(row).Elem(), conflict, withUpdate, update)
	}, nil
}

// upsertStatement is an INSERT with the clause for a clash, and how to read the stored row.
type upsertStatement struct {
	facts     entityFacts
	text      string
	args      []any
	conflict  []FieldMap
	row       reflect.Value
	returning bool
	changes   bool
}

func (q Query[T]) upsertStatement(row reflect.Value, conflictNames []string, withUpdate bool, update bound) (upsertStatement, error) {
	facts, err := q.db.factsOf(q.entityType)
	if err != nil {
		return upsertStatement{}, err
	}

	dialect, canUpsert := q.db.dialect.(UpsertDialect)
	if !canUpsert {
		return upsertStatement{}, errors.New("linq: this database can't upsert")
	}

	conflict, err := conflictFields(facts, conflictNames)
	if err != nil {
		return upsertStatement{}, err
	}

	generatesKey := facts.generatesKey(row)
	fromDatabase := facts.leftToDatabase(row, generatesKey)

	insert, args, err := q.db.insertStatement(facts, row, fromDatabase, nil)
	if err != nil {
		return upsertStatement{}, err
	}

	var assignments []string

	if withUpdate {
		if assignments, args, err = q.upsertAssignments(facts, dialect, conflict, update, args); err != nil {
			return upsertStatement{}, err
		}
	}

	quotedConflict := make([]string, len(conflict))
	for index, field := range conflict {
		quotedConflict[index] = q.db.dialect.QuoteIdentifier(field.Column)
	}

	_, canReturn := q.db.dialect.(returningDialect)

	return upsertStatement{
		facts:     facts,
		text:      insert + dialect.UpsertClause(quotedConflict, assignments, q.db.dialect.QuoteIdentifier(facts.key.Column)),
		args:      args,
		conflict:  conflict,
		row:       row,
		returning: canReturn && withUpdate,
		changes:   withUpdate,
	}, nil
}

// conflictFields checks that the fields are the key or the fields of a unique index, because
// otherwise the database refuses the statement, or does not see a clash.
func conflictFields(facts entityFacts, names []string) ([]FieldMap, error) {
	fields := make([]FieldMap, len(names))

	for index, name := range names {
		field, found := facts.entity.fieldNamed(name)
		if !found {
			return nil, fmt.Errorf("linq: %s has no mapped field %s to find a clash by", facts.entityType.Name(), name)
		}

		fields[index] = field
	}

	sameFields := func(other []string) bool { return len(other) == len(names) && containsAll(other, names) }

	isUnique := sameFields([]string{facts.key.Name}) ||
		slices.ContainsFunc(facts.entity.Indexes, func(index IndexMap) bool { return index.Unique && sameFields(index.Fields) })

	if !isUnique {
		return nil, fmt.Errorf("linq: no unique index or key of %s has exactly the fields %s, so a clash can't be found. Add one with HasIndex(...).IsUnique()", facts.entityType.Name(), strings.Join(names, ", "))
	}

	return fields, nil
}

func containsAll(set, wanted []string) bool {
	for _, name := range wanted {
		if !slices.Contains(set, name) {
			return false
		}
	}

	return true
}

// upsertAssignments writes the SET list of the clash. The arguments of the INSERT come first, so
// the placeholders of the list are numbered after them.
func (q Query[T]) upsertAssignments(facts entityFacts, dialect UpsertDialect, conflict []FieldMap, update bound, args []any) ([]string, []any, error) {
	if projection, isLiteral := update.body.(Projection); isLiteral {
		for _, item := range projection.Items {
			if slices.ContainsFunc(conflict, func(field FieldMap) bool { return field.Name == item.Field }) {
				return nil, nil, fmt.Errorf("linq: the update of an Upsert can't set %s, because the clash is found by it", item.Field)
			}
		}
	}

	r := newRenderer(q.db.dialect, q.db.mapping, facts.entity)
	r.functions = q.db.functions
	r.args = args
	// The update names the row that exists by its table, as PostgreSQL wants it.
	r.rows[0].alias = facts.entity.Table
	r.rows = append(r.rows, source{alias: "incoming", entity: facts.entity})
	r.incomingRow, r.incomingColumn = 1, dialect.IncomingColumn

	list, err := r.assignments(facts.entity, update, "Upsert")
	if err != nil {
		return nil, nil, err
	}

	if len(r.referenceList) > 0 {
		return nil, nil, errors.New("linq: the update of an Upsert can't follow a ManyToOne field. Use a subquery")
	}

	return []string{list}, r.args, nil
}

// run runs the statement and writes the stored row into the row that the caller passed.
func (statement upsertStatement) run(ctx context.Context, executor Executor, db *DB, target any) (int64, error) {
	table := statement.facts.entity.Table
	arguments := argumentsFor(db.dialect, statement.args)

	if statement.returning {
		columns := make([]string, len(statement.facts.entity.Fields))
		for index, field := range statement.facts.entity.Fields {
			columns[index] = field.Column
		}

		stored := reflect.New(statement.facts.entityType)

		err := executor.QueryRowContext(ctx, statement.text+db.dialect.(returningDialect).Returning(columns...), arguments...).Scan(statement.destinations(db, stored.Elem())...)
		if err != nil {
			return 0, db.translate(err, table)
		}

		reflect.ValueOf(target).Elem().Set(stored.Elem())

		return 1, nil
	}

	result, err := executor.ExecContext(ctx, statement.text, arguments...)
	if err != nil {
		return 0, db.translate(err, table)
	}

	// A database counts the row that it changed as two, or as none if the values stayed the same.
	written, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}

	if statement.changes {
		written = 1
	} else if written > 1 {
		written = 1
	}

	if err := statement.readStoredRow(ctx, executor, db, target); err != nil {
		return 0, err
	}

	return written, nil
}

// readStoredRow reads the row by the fields of the clash, for a statement that has no RETURNING.
func (statement upsertStatement) readStoredRow(ctx context.Context, executor Executor, db *DB, target any) error {
	query, arguments := statement.storedRowQuery(db)
	stored := reflect.New(statement.facts.entityType)

	if err := executor.QueryRowContext(ctx, query, arguments...).Scan(statement.destinations(db, stored.Elem())...); err != nil {
		return db.translate(err, statement.facts.entity.Table)
	}

	reflect.ValueOf(target).Elem().Set(stored.Elem())

	return nil
}

// storedRowQuery selects the row that the clash fields of the statement find.
func (statement upsertStatement) storedRowQuery(db *DB) (query string, arguments []any) {
	columns := make([]string, len(statement.facts.entity.Fields))
	for index, field := range statement.facts.entity.Fields {
		columns[index] = db.dialect.QuoteIdentifier(field.Column)
	}

	var conditions []string

	for _, field := range statement.conflict {
		arguments = append(arguments, argumentFor(db.dialect, field.argument(statement.row.Field(field.Index).Interface())))
		conditions = append(conditions, db.dialect.QuoteIdentifier(field.Column)+" = "+db.dialect.Placeholder(len(arguments)))
	}

	query = "SELECT " + strings.Join(columns, ", ") + " FROM " + db.dialect.QuoteIdentifier(statement.facts.entity.Table) + " WHERE " + strings.Join(conditions, " AND ")

	return query, arguments
}

// destinations are what the driver scans the columns of the entity into, in the order of its fields.
func (statement upsertStatement) destinations(db *DB, stored reflect.Value) []any {
	destinations := make([]any, len(statement.facts.entity.Fields))
	for index, field := range statement.facts.entity.Fields {
		destinations[index] = field.destination(destinationFor(db.dialect, stored.Field(field.Index).Addr().Interface()))
	}

	return destinations
}
