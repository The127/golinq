package postgres_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/The127/golinq/dialect/postgres"
	"github.com/The127/golinq/linq"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lib/pq"

	"github.com/lib/pq/pqerror"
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
			drivers := map[string]error{
				"pgx": &pgconn.PgError{Code: test.code, TableName: "seats", ConstraintName: "ix_seats_label", ColumnName: "label"},
				"pq":  &pq.Error{Code: pqerror.Code(test.code), Table: "seats", Constraint: "ix_seats_label", Column: "label"},
			}

			for driver, driverError := range drivers {
				got, known := postgres.Dialect{}.ClassifyError(fmt.Errorf("wrapped: %w", driverError))

				want := linq.Failure{Kind: test.want, Table: "seats", Constraint: "ix_seats_label", Column: "label"}
				if !known || got != want {
					t.Errorf("%s: got %+v and %v, want %+v", driver, got, known, want)
				}
			}
		})
	}
}

func TestClassifyErrorIgnoresWhatItDoesNotKnow(t *testing.T) {
	for name, err := range map[string]error{
		"another code":          &pgconn.PgError{Code: "42P01"},
		"another code of pq":    &pq.Error{Code: "42P01"},
		"a lookalike":           &lookalikeError{Code: "23505"},
		"nothing":               nil,
		"an error of no driver": errors.New("boom"),
	} {
		t.Run(name, func(t *testing.T) {
			if _, known := (postgres.Dialect{}).ClassifyError(err); known {
				t.Error("got a known failure")
			}
		})
	}
}

// lookalikeError has the fields of a pq.Error, but comes from no database driver.
type lookalikeError struct{ Code string }

func (lookalike *lookalikeError) Error() string { return "lookalike " + lookalike.Code }

type seat struct {
	ID    int
	Label string
}

func TestAPqConnectionGetsTheSameErrors(t *testing.T) {
	address := os.Getenv("GOLINQ_PG")
	if address == "" {
		t.Skip("set GOLINQ_PG to run this test against postgres")
	}

	conn, err := sql.Open("postgres", address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	// A temporary table belongs to one connection, so the test uses only one.
	conn.SetMaxOpenConns(1)

	for _, statement := range []string{
		`CREATE TEMP TABLE seats (id serial PRIMARY KEY, label text NOT NULL, CONSTRAINT uq_pq_seats_label UNIQUE (label))`,
		`INSERT INTO seats (label) VALUES ('a')`,
	} {
		if _, err := conn.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}

	db := linq.Open(conn, postgres.Dialect{})
	db.Entity[seat]()

	session := db.NewSession()
	_ = session.Add(&seat{Label: "a"})

	saveError := session.SaveChanges(context.Background())

	var database *linq.DatabaseError

	if !errors.Is(saveError, linq.ErrUniqueViolation) || !errors.As(saveError, &database) || database.Constraint != "uq_pq_seats_label" {
		t.Errorf("got %v", saveError)
	}
}

func TestClassifyErrorFindsAPqErrorInAJoinedError(t *testing.T) {
	joined := errors.Join(errors.New("first"), fmt.Errorf("second: %w", &pq.Error{Code: "23505", Constraint: "uq_seats_label"}))

	got, known := postgres.Dialect{}.ClassifyError(joined)

	if !known || got.Kind != linq.UniqueViolation || got.Constraint != "uq_seats_label" {
		t.Errorf("got %+v and %v", got, known)
	}
}
