package postgres

import (
	"errors"
	"golinq/linq"

	"github.com/jackc/pgx/v5/pgconn"
)

var _ linq.ErrorClassifier = Dialect{}

// ClassifyError reads the SQLSTATE code that pgx returns in a *pgconn.PgError.
func (Dialect) ClassifyError(err error) (linq.Failure, bool) {
	var database *pgconn.PgError
	if !errors.As(err, &database) {
		return linq.Failure{}, false
	}

	kinds := map[string]linq.ErrorKind{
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

	kind, known := kinds[database.Code]
	if !known {
		return linq.Failure{}, false
	}

	return linq.Failure{Kind: kind, Table: database.TableName, Constraint: database.ConstraintName, Column: database.ColumnName}, true
}
