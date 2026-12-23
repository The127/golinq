package linq

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// returningDialect is a dialect that gets the values that the database gives a
// new row, like the generated key, with RETURNING. Without it, SaveChanges asks
// the driver for the last insert id and reads the rest of the row back by its key.
type returningDialect interface {
	// Returning is the clause that makes an INSERT return the columns.
	Returning(columns ...string) string
}

// xminDialect is a dialect that has xmin on every row, which a field marked as xmin reads as the
// version. The new version comes from RETURNING, so it is a returningDialect too.
type xminDialect interface {
	returningDialect
	UsesXmin() bool
}

// operation writes one change. It puts the values that the database gave, like
// a generated key, into the entity right away, so the interceptors that run
// before the commit can read them.
type operation func(ctx context.Context, tx *sql.Tx) (applied, error)

// applied says what to do with the entity in memory after its change was written.
type applied struct {
	// undo puts back what the operation changed in the entity, if the transaction fails later.
	undo func()
	// settle makes the Session see the entity as unchanged, once the transaction has been committed.
	settle func()
}

// pendingOperation is a change that SaveChanges is going to write.
type pendingOperation struct {
	kind  ChangeKind
	entry *entry
	run   operation
	// waitsForParents is an update that writes the key of a parent that is inserted in the same SaveChanges.
	waitsForParents bool
	// upsert is set instead of entry for an Upsert or InsertIgnore.
	upsert *queuedUpsert
}

// copyOfValue copies a field, so it can be put back later.
func copyOfValue(field reflect.Value) reflect.Value {
	copied := reflect.New(field.Type()).Elem()
	copied.Set(field)

	return copied
}

// SaveChanges writes what you added, changed and removed since the last call, in
// one transaction. An update writes only the columns that changed.
//
// It finds the order itself, from the foreign keys and the unique indexes of the
// model. A parent is inserted before its children and deleted after them, and a
// unique value is given up before another row takes it. A foreign key is part of
// the model if a navigation property or HasForeignKey declares it. If changes need
// each other in a circle, SaveChanges returns an error and writes nothing.
//
// If an update or a delete matches no row, because someone else deleted it, or
// changed it and the entity has a version, SaveChanges rolls everything back and
// returns an ErrConcurrencyConflict. The entities in memory stay as they are, so
// you can load the row again, apply your change and retry.
//
// An entity without a version is only protected against a deleted row. On MySQL
// an update that writes the values the row has matches no row either, unless the
// connection sets clientFoundRows=true.
func (s *Session) SaveChanges(ctx context.Context) error {
	interceptors := s.db.interceptorsSnapshot()

	if err := s.runSavingInterceptors(ctx, interceptors.saving); err != nil {
		return err
	}

	restoreSession := s.captureState()

	operations, err := s.pendingOperations()
	if err != nil {
		return err
	}

	if len(operations) == 0 {
		return nil
	}

	operations, err = s.inDependencyOrder(operations)
	if err != nil {
		return err
	}

	if batch, sendsBatch := s.db.dialect.(BatchDialect); sendsBatch {
		return s.saveInBatch(ctx, batch, interceptors, operations, restoreSession)
	}

	unit, err := s.db.begin(ctx, true)
	if err != nil {
		return err
	}

	tx := unit.tx

	changes := s.changesOf(operations)
	applications := make([]applied, 0, len(operations))
	undoAll := func() {
		for _, application := range slices.Backward(applications) {
			if application.undo != nil {
				application.undo()
			}
		}
	}

	for _, operation := range operations {
		application, err := operation.run(ctx, tx)
		if err != nil {
			undoAll()

			return joinRollback(err, unit.rollback())
		}

		applications = append(applications, application)
	}

	for _, interceptor := range interceptors.saved {
		if err := interceptor.Saved(ctx, &SaveContext{Session: s, Tx: tx, Changes: changes}); err != nil {
			undoAll()

			return joinRollback(err, unit.rollback())
		}
	}

	if err := unit.commit(); err != nil {
		undoAll()

		return err
	}

	s.settleSave(ctx, interceptors, changes, applications, undoAll, restoreSession)

	return nil
}

// settleSave makes the Session see the entities as saved, once the database has committed them.
func (s *Session) settleSave(ctx context.Context, interceptors *interceptors, changes []Change, applications []applied, undoAll, restoreSession func()) {
	for _, application := range applications {
		application.settle()
	}

	// If the transaction that this SaveChanges is in rolls back later, the session goes back to what it had.
	s.db.onRollback(func() {
		undoAll()
		restoreSession()
	})

	s.db.afterCommit(func() {
		for _, interceptor := range interceptors.committed {
			interceptor.Committed(ctx, &SaveContext{Session: s, Changes: changes})
		}
	})
}

func rollback(tx *sql.Tx) error {
	if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		return err
	}

	return nil
}

// pendingOperations lists the changes in an order that doesn't look at foreign keys, see inDependencyOrder.
func (s *Session) pendingOperations() ([]pendingOperation, error) {
	if err := s.detectNavigationChanges(); err != nil {
		return nil, err
	}

	var inserts, updates, deletes []pendingOperation

	for _, tracked := range s.entries {
		switch tracked.state {
		case stateAdded:
			inserts = append(inserts, pendingOperation{kind: ChangeInsert, entry: tracked, run: s.insertOf(tracked)})
		case stateDeleted:
			// The model may not know every foreign key. Later entities more often depend on earlier ones, so delete in reverse.
			deletes = append([]pendingOperation{{kind: ChangeDelete, entry: tracked, run: s.deleteOf(tracked)}}, deletes...)
		case stateUnchanged:
			update, err := s.updateOf(tracked)
			if err != nil {
				return nil, err
			}

			// The UPDATE from above lacks the key of a new parent, so it is built again once the parent has one.
			waits := tracked.waitsForParent()
			if waits {
				update = s.updateAfterParents(tracked)
			}

			if update != nil {
				updates = append(updates, pendingOperation{kind: ChangeUpdate, entry: tracked, run: update, waitsForParents: waits})
			}
		}
	}

	for _, queued := range s.upserts {
		inserts = append(inserts, pendingOperation{kind: queued.kind, run: queued.run, upsert: queued})
	}

	return append(append(inserts, updates...), deletes...), nil
}

func (s *Session) insertOf(tracked *entry) operation {
	facts, row := tracked.facts, tracked.pointer.Elem()

	return func(ctx context.Context, tx *sql.Tx) (applied, error) {
		// The parents of this entity are inserted already, so they have their keys.
		if err := tracked.applyLinks(); err != nil {
			return applied{}, err
		}

		generatesKey := facts.generatesKey(row)
		fromDatabase := facts.leftToDatabase(row, generatesKey)

		statement, arguments, err := s.db.insertStatement(facts, row, fromDatabase, nil)
		if err != nil {
			return applied{}, err
		}

		given, err := s.runInsert(ctx, tx, facts, row, statement, arguments, fromDatabase, generatesKey)
		if err != nil {
			return applied{}, s.db.translate(err, facts.entity.Table)
		}

		return s.insertedAs(tracked, fromDatabase, given), nil
	}
}

// insertedAs puts the values that the database gave into the entity, and starts its version at 1.
func (s *Session) insertedAs(tracked *entry, fromDatabase []FieldMap, given []reflect.Value) applied {
	facts, row := tracked.facts, tracked.pointer.Elem()

	previous := make([]reflect.Value, len(fromDatabase))
	for position, field := range fromDatabase {
		previous[position] = copyOfValue(row.Field(field.Index))
		row.Field(field.Index).Set(given[position])
	}

	var previousVersion reflect.Value

	if facts.version != nil && !facts.version.Xmin {
		previousVersion = copyOfValue(row.Field(facts.version.Index))
		row.Field(facts.version.Index).Set(integerValue(row.Field(facts.version.Index).Type(), 1))
	}

	return applied{
		undo: func() {
			for position, field := range fromDatabase {
				row.Field(field.Index).Set(previous[position])
			}

			if facts.version != nil && !facts.version.Xmin {
				row.Field(facts.version.Index).Set(previousVersion)
			}
		},
		settle: func() {
			tracked.links = nil
			tracked.state = stateUnchanged
			tracked.original = facts.snapshot(tracked.pointer)
			s.byIdentity[identity{facts.entityType, facts.keyOf(tracked.pointer)}] = tracked
		},
	}
}

// insertStatement writes the INSERT of a row, without the fields that the database gives a value.
// A version field starts at 1. A field in substitutions gets that SQL and no argument.
func (db *DB) insertStatement(facts entityFacts, row reflect.Value, fromDatabase []FieldMap, substitutions map[string]string) (string, []any, error) {
	var (
		columns, placeholders []string
		arguments             []any
	)

	for _, field := range facts.entity.Fields {
		if slices.ContainsFunc(fromDatabase, func(left FieldMap) bool { return left.Name == field.Name }) {
			continue
		}

		columns = append(columns, db.dialect.QuoteIdentifier(field.Column))

		if substitute, found := substitutions[field.Name]; found {
			placeholders = append(placeholders, substitute)

			continue
		}

		value := field.argument(row.Field(field.Index).Interface())
		if facts.isVersion(field) {
			value = integerValue(row.Field(field.Index).Type(), 1).Interface()
		}

		arguments = append(arguments, value)
		placeholders = append(placeholders, db.dialect.Placeholder(len(arguments)))
	}

	if len(columns) == 0 {
		return "", nil, fmt.Errorf("linq: %s has nothing to insert", facts.entityType.Name())
	}

	return "INSERT INTO " + db.dialect.QuoteIdentifier(facts.entity.Table) +
		" (" + strings.Join(columns, ", ") + ") VALUES (" + strings.Join(placeholders, ", ") + ")", arguments, nil
}

// leftToDatabase returns the fields that the INSERT leaves out, because the
// database gives them a value: a generated key, and each field with a default
// that the entity left empty. Like in EF Core, an empty field means "use the default".
func (facts entityFacts) leftToDatabase(row reflect.Value, generatesKey bool) []FieldMap {
	var left []FieldMap

	for _, field := range facts.entity.Fields {
		isGeneratedKey := field.Name == facts.key.Name && generatesKey
		hasEmptyDefault := field.DefaultSQL != "" && !facts.isVersion(field) && row.Field(field.Index).IsZero()

		if isGeneratedKey || hasEmptyDefault || field.Xmin {
			left = append(left, field)
		}
	}

	return left
}

// runInsert runs the INSERT and returns the values that the database gave to the fields in fromDatabase, in their order.
func (s *Session) runInsert(ctx context.Context, tx *sql.Tx, facts entityFacts, row reflect.Value, statement string, arguments []any, fromDatabase []FieldMap, generatesKey bool) ([]reflect.Value, error) {
	arguments = argumentsFor(s.db.dialect, arguments)

	if len(fromDatabase) == 0 {
		_, err := tx.ExecContext(ctx, statement, arguments...)

		return nil, err
	}

	given, destinations := s.givenValues(facts, fromDatabase)

	if returning, canReturn := s.db.dialect.(returningDialect); canReturn {
		columns := make([]string, len(fromDatabase))
		for position, field := range fromDatabase {
			columns[position] = field.Column
		}

		err := tx.QueryRowContext(ctx, statement+returning.Returning(columns...), arguments...).Scan(destinations...)

		return elementsOf(given), err
	}

	if err := s.runInsertAndReadBack(ctx, tx, facts, row, statement, arguments, fromDatabase, generatesKey, given); err != nil {
		return nil, err
	}

	return elementsOf(given), nil
}

// runInsertAndReadBack is for a database that can't return columns from an
// INSERT. It takes a generated key from the driver, and reads the other values
// back by the key.
func (s *Session) runInsertAndReadBack(ctx context.Context, tx *sql.Tx, facts entityFacts, row reflect.Value, statement string, arguments []any, fromDatabase []FieldMap, generatesKey bool, given []reflect.Value) error {
	keyType := facts.entityType.Field(facts.key.Index).Type

	if !generatesKey && slices.ContainsFunc(fromDatabase, func(left FieldMap) bool { return left.Name == facts.key.Name }) {
		return fmt.Errorf("linq: this database can't tell the key that it gives a %s, so set it before Add", facts.entityType.Name())
	}

	result, err := tx.ExecContext(ctx, statement, arguments...)
	if err != nil {
		return err
	}

	key := row.Field(facts.key.Index).Interface()

	if generatesKey {
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}

		generated := reflect.ValueOf(id).Convert(keyType)
		key = generated.Interface()

		for position, field := range fromDatabase {
			if field.Name == facts.key.Name {
				given[position].Elem().Set(generated)
			}
		}
	}

	var columns []string

	var destinations []any

	for position, field := range fromDatabase {
		if field.Name != facts.key.Name {
			columns = append(columns, s.db.dialect.QuoteIdentifier(field.Column))
			destinations = append(destinations, field.destination(destinationFor(s.db.dialect, given[position].Interface())))
		}
	}

	if len(columns) == 0 {
		return nil
	}

	query := "SELECT " + strings.Join(columns, ", ") + " FROM " + s.db.dialect.QuoteIdentifier(facts.entity.Table) +
		" WHERE " + s.db.dialect.QuoteIdentifier(facts.key.Column) + " = " + s.db.dialect.Placeholder(1)

	return tx.QueryRowContext(ctx, query, argumentFor(s.db.dialect, key)).Scan(destinations...)
}

// givenValues makes a value for each field that the database gives, and what to scan the answer into.
func (s *Session) givenValues(facts entityFacts, fromDatabase []FieldMap) (given []reflect.Value, destinations []any) {
	given = make([]reflect.Value, len(fromDatabase))
	destinations = make([]any, len(fromDatabase))

	for position, field := range fromDatabase {
		given[position] = reflect.New(facts.entityType.Field(field.Index).Type)
		destinations[position] = field.destination(destinationFor(s.db.dialect, given[position].Interface()))
	}

	return given, destinations
}

func elementsOf(pointers []reflect.Value) []reflect.Value {
	elements := make([]reflect.Value, len(pointers))
	for position, pointer := range pointers {
		elements[position] = pointer.Elem()
	}

	return elements
}

// updateOf returns nil if nothing changed.
func (s *Session) updateOf(tracked *entry) (operation, error) {
	facts := tracked.facts

	statement, arguments, newVersion, err := s.updateStatement(tracked, nil)
	if err != nil || statement == "" {
		return nil, err
	}

	return func(ctx context.Context, tx *sql.Tx) (applied, error) {
		if facts.version != nil && facts.version.Xmin {
			var err error
			if newVersion, err = s.runChangeReturningXmin(ctx, tx, tracked, statement, arguments); err != nil {
				return applied{}, err
			}
		} else if err := s.runChange(ctx, tx, tracked, statement, arguments); err != nil {
			return applied{}, err
		}

		return s.updatedAs(tracked, newVersion), nil
	}, nil
}

// updatedAs puts the new version into the entity.
func (s *Session) updatedAs(tracked *entry, newVersion reflect.Value) applied {
	facts, row := tracked.facts, tracked.pointer.Elem()

	var previousVersion reflect.Value

	if facts.version != nil {
		previousVersion = copyOfValue(row.Field(facts.version.Index))
		row.Field(facts.version.Index).Set(newVersion)
	}

	return applied{
		undo: func() {
			if facts.version != nil {
				row.Field(facts.version.Index).Set(previousVersion)
			}
		},
		settle: func() {
			tracked.original = facts.snapshot(tracked.pointer)
			tracked.raiseVersion = false
		},
	}
}

// updateStatement writes the UPDATE of what changed, and the version that the row has afterwards. The
// statement is empty if nothing changed. A field in substitutions is written with that SQL, changed or not.
func (s *Session) updateStatement(tracked *entry, substitutions map[string]string) (statement string, arguments []any, newVersion reflect.Value, err error) {
	facts, row := tracked.facts, tracked.pointer.Elem()
	originalKey := tracked.original[facts.position(facts.key.Name)]

	if !reflect.DeepEqual(row.Field(facts.key.Index).Interface(), originalKey) {
		return "", nil, reflect.Value{}, fmt.Errorf("linq: the key %s of %s changed, and a Session can't update a key. Remove the entity and add a new one", facts.key.Name, facts.entityType.Name())
	}

	var assignments []string

	for position, field := range facts.entity.Fields {
		if substitute, found := substitutions[field.Name]; found {
			assignments = append(assignments, s.db.dialect.QuoteIdentifier(field.Column)+" = "+substitute)

			continue
		}

		if field.Name == facts.key.Name || facts.isVersion(field) || !field.changed(row.Field(field.Index), tracked.original[position]) {
			continue
		}

		arguments = append(arguments, field.argument(row.Field(field.Index).Interface()))
		assignments = append(assignments, s.db.dialect.QuoteIdentifier(field.Column)+" = "+s.db.dialect.Placeholder(len(arguments)))
	}

	// Any write changes the xmin of a row, so a key set to itself is enough to raise it.
	if len(assignments) == 0 && tracked.raiseVersion && facts.version.Xmin {
		quotedKey := s.db.dialect.QuoteIdentifier(facts.key.Column)
		assignments = append(assignments, quotedKey+" = "+quotedKey)
	}

	if len(assignments) == 0 && !tracked.raiseVersion {
		return "", nil, reflect.Value{}, nil
	}

	if facts.version != nil && !facts.version.Xmin {
		newVersion = integerValue(row.Field(facts.version.Index).Type(), integerOf(reflect.ValueOf(tracked.original[facts.position(facts.version.Name)]))+1)
		arguments = append(arguments, newVersion.Interface())
		assignments = append(assignments, s.db.dialect.QuoteIdentifier(facts.version.Column)+" = "+s.db.dialect.Placeholder(len(arguments)))
	}

	where, arguments := s.rowCondition(tracked, arguments)

	return "UPDATE " + s.db.dialect.QuoteIdentifier(facts.entity.Table) + " SET " + strings.Join(assignments, ", ") + " WHERE " + where, arguments, newVersion, nil
}

func (s *Session) deleteOf(tracked *entry) operation {
	where, arguments := s.rowCondition(tracked, nil)
	statement := "DELETE FROM " + s.db.dialect.QuoteIdentifier(tracked.facts.entity.Table) + " WHERE " + where

	return func(ctx context.Context, tx *sql.Tx) (applied, error) {
		if err := s.runChange(ctx, tx, tracked, statement, arguments); err != nil {
			return applied{}, err
		}

		return applied{settle: func() { s.forget(tracked) }}, nil
	}
}

// rowCondition matches the row by its key, and by its version if the entity has
// one, as the Session read them. It continues the numbering of the arguments.
func (s *Session) rowCondition(tracked *entry, arguments []any) (string, []any) {
	facts := tracked.facts
	arguments = append(arguments, tracked.original[facts.position(facts.key.Name)])
	condition := s.db.dialect.QuoteIdentifier(facts.key.Column) + " = " + s.db.dialect.Placeholder(len(arguments))

	if facts.version != nil {
		arguments = append(arguments, tracked.original[facts.position(facts.version.Name)])
		condition += " AND " + s.db.dialect.QuoteIdentifier(facts.version.Column) + " = " + s.db.dialect.Placeholder(len(arguments))
	}

	return condition, arguments
}

// runChangeReturningXmin runs an UPDATE that has to match exactly one row, and returns the xmin
// that the row has now. It is the version, and only the database can tell it.
func (s *Session) runChangeReturningXmin(ctx context.Context, tx *sql.Tx, tracked *entry, statement string, arguments []any) (reflect.Value, error) {
	facts := tracked.facts
	returning, _ := s.db.dialect.(returningDialect)

	version := reflect.New(facts.entityType.Field(facts.version.Index).Type)

	err := tx.QueryRowContext(ctx, statement+returning.Returning(facts.version.Column), argumentsFor(s.db.dialect, arguments)...).Scan(version.Interface())
	if errors.Is(err, sql.ErrNoRows) {
		return reflect.Value{}, &ConcurrencyError{Entity: facts.entityType.Name(), Key: tracked.original[facts.position(facts.key.Name)]}
	}

	if err != nil {
		return reflect.Value{}, s.db.translate(err, facts.entity.Table)
	}

	return version.Elem(), nil
}

// runChange runs an UPDATE or DELETE that has to match exactly one row.
func (s *Session) runChange(ctx context.Context, tx *sql.Tx, tracked *entry, statement string, arguments []any) error {
	result, err := tx.ExecContext(ctx, statement, argumentsFor(s.db.dialect, arguments)...)
	if err != nil {
		return s.db.translate(err, tracked.facts.entity.Table)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}

	if affected == 0 {
		return &ConcurrencyError{Entity: tracked.facts.entityType.Name(), Key: tracked.original[tracked.facts.position(tracked.facts.key.Name)]}
	}

	return nil
}

// position is the index of the field in entity.Fields, which is also the index of its original value.
func (facts entityFacts) position(fieldName string) int {
	for position, field := range facts.entity.Fields {
		if field.Name == fieldName {
			return position
		}
	}

	panic("linq: " + fieldName + " is not a mapped field of " + facts.entityType.Name())
}

func (facts entityFacts) isVersion(field FieldMap) bool {
	return facts.version != nil && field.Name == facts.version.Name
}

// generatesKey tells whether the database numbers the new row: an integer key
// that the entity left empty.
func (facts entityFacts) generatesKey(row reflect.Value) bool {
	keyField := row.Field(facts.key.Index)

	return isIntegerKind(keyField.Kind()) && !facts.key.NoIdentity && facts.key.DefaultSQL == "" && keyField.IsZero()
}

func integerOf(value reflect.Value) int64 {
	if value.CanInt() {
		return value.Int()
	}

	return int64(value.Uint()) //nolint:gosec // a version that large is not realistic
}

func integerValue(integerType reflect.Type, number int64) reflect.Value {
	value := reflect.New(integerType).Elem()
	if value.CanInt() {
		value.SetInt(number)
	} else {
		value.SetUint(uint64(number)) //nolint:gosec // versions only count up from 1
	}

	return value
}

// waitsForParent tells whether a foreign key still waits for the key of a parent that is not inserted yet.
func (tracked *entry) waitsForParent() bool {
	return slices.ContainsFunc(tracked.links, func(waiting link) bool {
		return waiting.parent.state == stateAdded && waiting.parent.pointer.Elem().Field(waiting.parent.facts.key.Index).IsZero()
	})
}

// updateAfterParents writes the key that the parents get when they are inserted. It
// builds the UPDATE when it runs, because only then the keys are known.
func (s *Session) updateAfterParents(tracked *entry) operation {
	return func(ctx context.Context, tx *sql.Tx) (applied, error) {
		if err := tracked.applyLinks(); err != nil {
			return applied{}, err
		}

		update, err := s.updateOf(tracked)
		if err != nil || update == nil {
			return applied{}, err
		}

		written, err := update(ctx, tx)
		if err != nil {
			return applied{}, err
		}

		settle := written.settle
		written.settle = func() {
			tracked.links = nil

			settle()
		}

		return written, nil
	}
}
