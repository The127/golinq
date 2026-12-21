package linq

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// ErrorKind says what a database refused or failed at.
type ErrorKind int

// The kinds that dialects know. A dialect only reports the ones its database has.
const (
	// UniqueViolation is a duplicate value in a primary key or a unique index.
	UniqueViolation ErrorKind = iota + 1
	// ForeignKeyViolation is a row that refers to a row that doesn't exist, or a row that others still refer to.
	ForeignKeyViolation
	// NotNullViolation is a NULL in a column that doesn't take it.
	NotNullViolation
	// CheckViolation is a row that a CHECK constraint refuses.
	CheckViolation
	// Deadlock is a transaction that the database ended to break a deadlock. Run it again.
	Deadlock
	// SerializationFailure is a transaction that conflicts with another one at its isolation level. Run it again.
	SerializationFailure
	// LockTimeout is a transaction that waited too long for a lock.
	LockTimeout
	// ValueTooLong is a text or a number that doesn't fit its column.
	ValueTooLong
)

// The errors to test with errors.Is, one for each kind.
var (
	ErrUniqueViolation      = errors.New("linq: a unique constraint is violated")
	ErrForeignKeyViolation  = errors.New("linq: a foreign key constraint is violated")
	ErrNotNullViolation     = errors.New("linq: a column that is not nullable got NULL")
	ErrCheckViolation       = errors.New("linq: a check constraint is violated")
	ErrDeadlock             = errors.New("linq: the database ended the transaction to break a deadlock")
	ErrSerializationFailure = errors.New("linq: the transaction conflicts with another one")
	ErrLockTimeout          = errors.New("linq: the transaction waited too long for a lock")
	ErrValueTooLong         = errors.New("linq: a value doesn't fit its column")
)

var sentinelOfKind = map[ErrorKind]error{
	UniqueViolation: ErrUniqueViolation, ForeignKeyViolation: ErrForeignKeyViolation, NotNullViolation: ErrNotNullViolation,
	CheckViolation: ErrCheckViolation, Deadlock: ErrDeadlock, SerializationFailure: ErrSerializationFailure,
	LockTimeout: ErrLockTimeout, ValueTooLong: ErrValueTooLong,
}

// Failure is what a dialect understands of an error that its driver returned.
// A field is empty if the database doesn't say.
type Failure struct {
	Kind ErrorKind
	// Table is the table of the row, Constraint the name of the constraint or the index, and Column the column.
	Table, Constraint, Column string
}

// ErrorClassifier is what a Dialect can also implement, to tell what an error
// of its driver means. Without it, DB.TranslateError returns errors as they are.
type ErrorClassifier interface {
	// ClassifyError returns false for an error that it doesn't know.
	ClassifyError(err error) (Failure, bool)
}

// DatabaseError is an error of the database that golinq knows the kind of. Test
// for its kind with errors.Is and one of the sentinels, like ErrUniqueViolation. Use errors.As to
// read the table and the constraint. Unwrap returns the error of the driver.
type DatabaseError struct {
	Kind ErrorKind
	// Table, Constraint and Column are where the database says the error is. They can be empty.
	Table, Constraint, Column string
	Err                       error
}

func (failure *DatabaseError) Error() string {
	where := ""

	switch {
	case failure.Constraint != "" && failure.Table != "":
		where = fmt.Sprintf(" (%s on %s)", failure.Constraint, failure.Table)
	case failure.Constraint != "":
		where = fmt.Sprintf(" (%s)", failure.Constraint)
	case failure.Column != "" && failure.Table != "":
		where = fmt.Sprintf(" (%s.%s)", failure.Table, failure.Column)
	}

	return sentinelOfKind[failure.Kind].Error() + where + ": " + failure.Err.Error()
}

// Unwrap returns the error of the driver.
func (failure *DatabaseError) Unwrap() error { return failure.Err }

// Is makes errors.Is(err, ErrUniqueViolation) and the like true.
func (failure *DatabaseError) Is(target error) bool { return target == sentinelOfKind[failure.Kind] }

// mappedError is an error that the model chose for a constraint. It is that
// error, and it is still the DatabaseError, so both can be tested for.
type mappedError struct {
	chosen   error
	database *DatabaseError
}

func (mapped *mappedError) Error() string { return mapped.chosen.Error() }

func (mapped *mappedError) Unwrap() []error { return []error{mapped.chosen, mapped.database} }

// TranslateError turns an error of the driver into a *DatabaseError, if the
// dialect knows what it means. If the model gave the constraint an error with
// WithError, you get that error, and it matches the sentinel and the
// *DatabaseError too. Other errors are returned as they are. SaveChanges does
// this for you. Use TranslateError on the errors of your own statements.
func (db *DB) TranslateError(err error) error { return db.translate(err, "") }

// translate is TranslateError for a statement that is known to write the table.
func (db *DB) translate(err error, table string) error {
	if err == nil {
		return nil
	}

	classifier, canClassify := db.dialect.(ErrorClassifier)
	if !canClassify {
		return err
	}

	failure, known := classifier.ClassifyError(err)
	if !known {
		return err
	}

	if failure.Table == "" {
		failure.Table = table
	}

	if failure.Kind == UniqueViolation && failure.Constraint == "" && failure.Column != "" {
		// SQLite names the columns of a unique constraint and not the constraint.
		failure.Constraint = db.uniqueConstraintOf(failure.Table, failure.Column)
	}

	database := &DatabaseError{Kind: failure.Kind, Table: failure.Table, Constraint: failure.Constraint, Column: failure.Column, Err: err}

	if chosen := db.chosenError(failure); chosen != nil {
		return &mappedError{chosen: chosen, database: database}
	}

	return database
}

// uniqueConstraintOf finds the name of the unique index of the model, or the primary key,
// that has exactly these columns, like "label, row". It returns "" if there is none.
func (db *DB) uniqueConstraintOf(table, columns string) string {
	entityTypes, err := db.mapping.reachableEntityTypes()
	if err != nil {
		return ""
	}

	namer := db.mapping.constraintNamer()

	for _, entityType := range entityTypes {
		entity := db.mapping.forType(entityType)
		if entity.Table != table {
			continue
		}

		for _, index := range entity.Indexes {
			described, err := indexOf(entity, index, namer)
			if err == nil && index.Unique && strings.Join(described.Columns, ", ") == columns {
				return described.Name
			}
		}

		if keyColumn, _ := entity.column(entity.Key); keyColumn == columns {
			if name := entity.PrimaryKeyName; name != "" {
				return name
			}

			return namer.PrimaryKeyName(table)
		}
	}

	return ""
}

// chosenError finds the error that the model gave to the constraint that failed.
func (db *DB) chosenError(failure Failure) error {
	entityTypes, err := db.mapping.reachableEntityTypes()
	if err != nil {
		return nil
	}

	namer := db.mapping.constraintNamer()

	for _, entityType := range entityTypes {
		entity := db.mapping.forType(entityType)

		switch failure.Kind {
		case UniqueViolation:
			if chosen := db.chosenUniqueError(entity, failure, namer); chosen != nil {
				return chosen
			}
		case NotNullViolation:
			for _, field := range entity.Fields {
				if field.NotNullError != nil && entity.Table == failure.Table && field.Column == failure.Column {
					return field.NotNullError
				}
			}
		case CheckViolation:
			for _, check := range entity.Checks {
				if check.Err != nil && entity.Table == failure.Table && check.Name == failure.Constraint {
					return check.Err
				}
			}
		case ForeignKeyViolation:
			if chosen := db.chosenForeignKeyError(entityType, failure); chosen != nil {
				return chosen
			}
		default:
		}
	}

	return nil
}

func (db *DB) chosenUniqueError(entity *EntityMap, failure Failure, namer ConstraintNamer) error {
	if failure.Table != "" && entity.Table != failure.Table {
		return nil
	}

	for _, index := range entity.Indexes {
		if index.Err == nil || !index.Unique {
			continue
		}

		described, err := indexOf(entity, index, namer)
		if err != nil {
			continue
		}

		// SQLite doesn't name the constraint, only the columns.
		sameColumns := failure.Constraint == "" && failure.Column != "" && strings.Join(described.Columns, ", ") == failure.Column
		if described.Name == failure.Constraint || sameColumns {
			return index.Err
		}
	}

	primaryKeyName := entity.PrimaryKeyName
	if primaryKeyName == "" {
		primaryKeyName = namer.PrimaryKeyName(entity.Table)
	}

	keyColumn, _ := entity.column(entity.Key)

	isPrimaryKey := (failure.Constraint == "" && failure.Column != "" && failure.Column == keyColumn) || failure.Constraint == "PRIMARY" || failure.Constraint == entity.Table+"_pkey" || (primaryKeyName != "" && failure.Constraint == primaryKeyName)
	if isPrimaryKey && entity.PrimaryKeyError != nil {
		return entity.PrimaryKeyError
	}

	return nil
}

func (db *DB) chosenForeignKeyError(ownerType reflect.Type, failure Failure) error {
	owner := db.mapping.forType(ownerType)
	if len(owner.ForeignKeyErrors) == 0 {
		return nil
	}

	snapshot, err := db.Snapshot()
	if err != nil {
		return nil
	}

	for index := range ownerType.NumField() {
		field := ownerType.Field(index)
		if !field.IsExported() || owner.ForeignKeyErrors[field.Name] == nil {
			continue
		}

		target, err := db.mapping.navigationTarget(ownerType, field.Name)
		if err != nil {
			continue
		}

		foreignColumn, err := db.mapping.foreignKeyColumn(ownerType, field.Name)
		if err != nil {
			continue
		}

		// A ManyToOne holds the foreign key itself, a OneToMany finds it on the other struct.
		holder, principal := owner, db.mapping.forType(target)
		if _, isMany := collectionTarget(field.Type); isMany {
			holder, principal = principal, owner
		}

		for _, table := range snapshot.Tables {
			for _, key := range table.ForeignKeys {
				if table.Name == holder.Table && key.RefTable == principal.Table && slices.Equal(key.Columns, []string{foreignColumn}) && key.Name == failure.Constraint {
					return owner.ForeignKeyErrors[field.Name]
				}
			}
		}
	}

	return nil
}
