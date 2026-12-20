package linq

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// returningDialect is a dialect that gets the generated key of an INSERT with
// RETURNING. Without it, SaveChanges asks the driver for the last insert id.
type returningDialect interface {
	// Returning is the clause that makes an INSERT return the column.
	Returning(column string) string
}

// operation writes one change and returns what to do to the entity in memory
// once the transaction has been committed.
type operation func(ctx context.Context, tx *sql.Tx) (afterCommit func(), err error)

// SaveChanges writes what you added, changed and removed since the last call, in
// one transaction. It inserts the added entities in the order you added them,
// then updates the changed ones, then deletes the removed ones. An update writes
// only the columns that changed.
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
	operations, err := s.pendingOperations()
	if err != nil {
		return err
	}

	if len(operations) == 0 {
		return nil
	}

	tx, err := s.db.conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	afterCommits := make([]func(), 0, len(operations))

	for _, run := range operations {
		afterCommit, err := run(ctx, tx)
		if err != nil {
			return errors.Join(err, rollback(tx))
		}

		afterCommits = append(afterCommits, afterCommit)
	}

	if err := tx.Commit(); err != nil {
		return err
	}

	for _, afterCommit := range afterCommits {
		afterCommit()
	}

	return nil
}

func rollback(tx *sql.Tx) error {
	if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		return err
	}

	return nil
}

func (s *Session) pendingOperations() ([]operation, error) {
	var inserts, updates, deletes []operation

	for _, tracked := range s.entries {
		switch tracked.state {
		case stateAdded:
			inserts = append(inserts, s.insertOf(tracked))
		case stateDeleted:
			// Later entities may depend on earlier ones, so delete in reverse.
			deletes = append([]operation{s.deleteOf(tracked)}, deletes...)
		case stateUnchanged:
			update, err := s.updateOf(tracked)
			if err != nil {
				return nil, err
			}

			if update != nil {
				updates = append(updates, update)
			}
		}
	}

	return append(append(inserts, updates...), deletes...), nil
}

func (s *Session) insertOf(tracked *entry) operation {
	facts, row := tracked.facts, tracked.pointer.Elem()

	return func(ctx context.Context, tx *sql.Tx) (func(), error) {
		generatesKey := facts.generatesKey(row)

		var (
			columns, placeholders []string
			arguments             []any
		)

		for _, field := range facts.entity.Fields {
			if field.Name == facts.key.Name && generatesKey {
				continue
			}

			value := row.Field(field.Index).Interface()
			if facts.isVersion(field) {
				value = integerValue(row.Field(field.Index).Type(), 1).Interface()
			}

			columns = append(columns, s.db.dialect.QuoteIdentifier(field.Column))
			arguments = append(arguments, value)
			placeholders = append(placeholders, s.db.dialect.Placeholder(len(arguments)))
		}

		if len(columns) == 0 {
			return nil, fmt.Errorf("linq: %s has nothing to insert", facts.entityType.Name())
		}

		statement := "INSERT INTO " + s.db.dialect.QuoteIdentifier(facts.entity.Table) +
			" (" + strings.Join(columns, ", ") + ") VALUES (" + strings.Join(placeholders, ", ") + ")"

		generatedKey, err := s.runInsert(ctx, tx, facts, statement, arguments, generatesKey)
		if err != nil {
			return nil, err
		}

		return func() {
			if generatesKey {
				row.Field(facts.key.Index).Set(generatedKey)
			}

			if facts.version != nil {
				row.Field(facts.version.Index).Set(integerValue(row.Field(facts.version.Index).Type(), 1))
			}

			tracked.state = stateUnchanged
			tracked.original = facts.snapshot(tracked.pointer)
			s.byIdentity[identity{facts.entityType, facts.keyOf(tracked.pointer)}] = tracked
		}, nil
	}
}

// runInsert returns the key that the database generated, if it generated one.
func (s *Session) runInsert(ctx context.Context, tx *sql.Tx, facts entityFacts, statement string, arguments []any, generatesKey bool) (reflect.Value, error) {
	if !generatesKey {
		_, err := tx.ExecContext(ctx, statement, argumentsFor(s.db.dialect, arguments)...)

		return reflect.Value{}, err
	}

	keyType := facts.entityType.Field(facts.key.Index).Type

	if returning, canReturn := s.db.dialect.(returningDialect); canReturn {
		generated := reflect.New(keyType)
		err := tx.QueryRowContext(ctx, statement+returning.Returning(facts.key.Column), argumentsFor(s.db.dialect, arguments)...).Scan(generated.Interface())

		return generated.Elem(), err
	}

	result, err := tx.ExecContext(ctx, statement, argumentsFor(s.db.dialect, arguments)...)
	if err != nil {
		return reflect.Value{}, err
	}

	id, err := result.LastInsertId()
	if err != nil {
		return reflect.Value{}, err
	}

	return reflect.ValueOf(id).Convert(keyType), nil
}

// updateOf returns nil if nothing changed.
func (s *Session) updateOf(tracked *entry) (operation, error) {
	facts, row := tracked.facts, tracked.pointer.Elem()
	originalKey := tracked.original[facts.position(facts.key.Name)]

	if !reflect.DeepEqual(row.Field(facts.key.Index).Interface(), originalKey) {
		return nil, fmt.Errorf("linq: the key %s of %s changed, and a Session can't update a key. Remove the entity and add a new one", facts.key.Name, facts.entityType.Name())
	}

	var (
		assignments []string
		arguments   []any
	)

	for position, field := range facts.entity.Fields {
		if field.Name == facts.key.Name || facts.isVersion(field) || reflect.DeepEqual(row.Field(field.Index).Interface(), tracked.original[position]) {
			continue
		}

		arguments = append(arguments, row.Field(field.Index).Interface())
		assignments = append(assignments, s.db.dialect.QuoteIdentifier(field.Column)+" = "+s.db.dialect.Placeholder(len(arguments)))
	}

	if len(assignments) == 0 {
		return nil, nil //nolint:nilnil // nothing changed, so there is nothing to run
	}

	var newVersion reflect.Value

	if facts.version != nil {
		newVersion = integerValue(row.Field(facts.version.Index).Type(), integerOf(reflect.ValueOf(tracked.original[facts.position(facts.version.Name)]))+1)
		arguments = append(arguments, newVersion.Interface())
		assignments = append(assignments, s.db.dialect.QuoteIdentifier(facts.version.Column)+" = "+s.db.dialect.Placeholder(len(arguments)))
	}

	where, arguments := s.rowCondition(tracked, arguments)
	statement := "UPDATE " + s.db.dialect.QuoteIdentifier(facts.entity.Table) + " SET " + strings.Join(assignments, ", ") + " WHERE " + where

	return func(ctx context.Context, tx *sql.Tx) (func(), error) {
		if err := s.runChange(ctx, tx, tracked, statement, arguments); err != nil {
			return nil, err
		}

		return func() {
			if facts.version != nil {
				row.Field(facts.version.Index).Set(newVersion)
			}

			tracked.original = facts.snapshot(tracked.pointer)
		}, nil
	}, nil
}

func (s *Session) deleteOf(tracked *entry) operation {
	where, arguments := s.rowCondition(tracked, nil)
	statement := "DELETE FROM " + s.db.dialect.QuoteIdentifier(tracked.facts.entity.Table) + " WHERE " + where

	return func(ctx context.Context, tx *sql.Tx) (func(), error) {
		if err := s.runChange(ctx, tx, tracked, statement, arguments); err != nil {
			return nil, err
		}

		return func() { s.forget(tracked) }, nil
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

// runChange runs an UPDATE or DELETE that has to match exactly one row.
func (s *Session) runChange(ctx context.Context, tx *sql.Tx, tracked *entry, statement string, arguments []any) error {
	result, err := tx.ExecContext(ctx, statement, argumentsFor(s.db.dialect, arguments)...)
	if err != nil {
		return err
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

	return isIntegerKind(keyField.Kind()) && !facts.key.NoIdentity && keyField.IsZero()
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
