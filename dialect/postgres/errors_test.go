package postgres_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"golinq/dialect/postgres"
	"golinq/linq"
)

func TestClassifyErrorReadsTheCodeAndWhereItHappened(t *testing.T) {
	tests := map[string]struct {
		code string
		want linq.ErrorKind
	}{
		"unique":        {"23505", linq.UniqueViolation},
		"foreign key":   {"23503", linq.ForeignKeyViolation},
		"not null":      {"23502", linq.NotNullViolation},
		"check":         {"23514", linq.CheckViolation},
		"deadlock":      {"40P01", linq.Deadlock},
		"serialization": {"40001", linq.SerializationFailure},
		"lock timeout":  {"55P03", linq.LockTimeout},
		"too long":      {"22001", linq.ValueTooLong},
		"out of range":  {"22003", linq.ValueTooLong},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			driverError := &pgconn.PgError{Code: test.code, TableName: "seats", ConstraintName: "ix_seats_label", ColumnName: "label"}

			got, known := postgres.Dialect{}.ClassifyError(fmt.Errorf("wrapped: %w", driverError))

			want := linq.Failure{Kind: test.want, Table: "seats", Constraint: "ix_seats_label", Column: "label"}
			if !known || got != want {
				t.Errorf("got %+v and %v, want %+v", got, known, want)
			}
		})
	}
}

func TestClassifyErrorIgnoresWhatItDoesNotKnow(t *testing.T) {
	for name, err := range map[string]error{
		"another code":          &pgconn.PgError{Code: "42P01"},
		"an error of no driver": errors.New("boom"),
	} {
		t.Run(name, func(t *testing.T) {
			if _, known := (postgres.Dialect{}).ClassifyError(err); known {
				t.Error("got a known failure")
			}
		})
	}
}
