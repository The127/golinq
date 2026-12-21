package postgres

import (
	"errors"
	"reflect"

	"github.com/The127/golinq/linq"

	"github.com/jackc/pgx/v5/pgconn"
)

var _ linq.ErrorClassifier = Dialect{}

var kinds = map[string]linq.ErrorKind{
	"23505": linq.UniqueViolation,
	"23503": linq.ForeignKeyViolation,
	"23502": linq.NotNullViolation,
	"23514": linq.CheckViolation,
	"40P01": linq.Deadlock,
	"40001": linq.SerializationFailure,
	"55P03": linq.LockTimeout,
	"22001": linq.ValueTooLong,
	"22003": linq.ValueTooLong,
}

// ClassifyError reads the SQLSTATE code of an error from pgx, a *pgconn.PgError,
// or from lib/pq, a *pq.Error.
func (Dialect) ClassifyError(err error) (linq.Failure, bool) {
	var code string

	var failure linq.Failure

	var pgxError *pgconn.PgError

	if errors.As(err, &pgxError) {
		code = pgxError.Code
		failure = linq.Failure{Table: pgxError.TableName, Constraint: pgxError.ConstraintName, Column: pgxError.ColumnName}
	} else if code, failure = pqFailure(err); code == "" {
		return linq.Failure{}, false
	}

	kind, known := kinds[code]
	if !known {
		return linq.Failure{}, false
	}

	failure.Kind = kind

	return failure, true
}

// pqPackage is where lib/pq has its Error.
const pqPackage = "github.com/lib/pq"

// pqFailure reads a *pq.Error in the chain of an error. It reads the struct
// with reflect, and doesn't import lib/pq, because importing it registers the
// database/sql driver "postgres", which another package of the program may
// register as well. The program that uses pq has imported it already.
func pqFailure(err error) (code string, failure linq.Failure) {
	fields, found := pqError(err)
	if !found {
		return "", linq.Failure{}
	}

	return stringField(fields, "Code"), linq.Failure{Table: stringField(fields, "Table"), Constraint: stringField(fields, "Constraint"), Column: stringField(fields, "Column")}
}

// pqError finds the struct of a *pq.Error in an error and the errors it wraps.
func pqError(err error) (reflect.Value, bool) {
	if err == nil {
		return reflect.Value{}, false
	}

	if value := reflect.ValueOf(err); value.Kind() == reflect.Pointer && !value.IsNil() && value.Elem().Kind() == reflect.Struct && value.Elem().Type().PkgPath() == pqPackage {
		return value.Elem(), true
	}

	switch wrapper := err.(type) { //nolint:errorlint // this walks the chain itself, to look at each error
	case interface{ Unwrap() error }:
		return pqError(wrapper.Unwrap())
	case interface{ Unwrap() []error }:
		for _, inner := range wrapper.Unwrap() {
			if fields, found := pqError(inner); found {
				return fields, true
			}
		}
	}

	return reflect.Value{}, false
}

// stringField reads a field of a struct that has to be text, or says it is empty. A
// version of lib/pq without the field then gives no failure, and no panic.
func stringField(fields reflect.Value, name string) string {
	field := fields.FieldByName(name)
	if !field.IsValid() || field.Kind() != reflect.String {
		return ""
	}

	return field.String()
}
