package mysql_test

import (
	"errors"
	"fmt"
	"testing"

	gomysql "github.com/go-sql-driver/mysql"

	"github.com/The127/golinq/dialect/mysql"
	"github.com/The127/golinq/linq"
)

func TestClassifyErrorReadsTheNumberAndTheMessage(t *testing.T) {
	tests := map[string]struct {
		number  uint16
		message string
		want    linq.Failure
	}{
		"unique with the table":      {1062, "Duplicate entry 'a1' for key 'seats.ix_seats_label'", linq.Failure{Kind: linq.UniqueViolation, Table: "seats", Constraint: "ix_seats_label"}},
		"unique without the table":   {1062, "Duplicate entry 'a1' for key 'ix_seats_label'", linq.Failure{Kind: linq.UniqueViolation, Constraint: "ix_seats_label"}},
		"unique primary key":         {1062, "Duplicate entry '7' for key 'seats.PRIMARY'", linq.Failure{Kind: linq.UniqueViolation, Table: "seats", Constraint: "PRIMARY"}},
		"foreign key of a child":     {1452, "Cannot add or update a child row: a foreign key constraint fails (`db`.`seats`, CONSTRAINT `fk_seats_room` FOREIGN KEY (`room_id`) REFERENCES `rooms` (`id`))", linq.Failure{Kind: linq.ForeignKeyViolation, Constraint: "fk_seats_room"}},
		"foreign key of a parent":    {1451, "Cannot delete or update a parent row: a foreign key constraint fails (`db`.`seats`, CONSTRAINT `fk_seats_room` FOREIGN KEY (`room_id`) REFERENCES `rooms` (`id`))", linq.Failure{Kind: linq.ForeignKeyViolation, Constraint: "fk_seats_room"}},
		"not null":                   {1048, "Column 'note' cannot be null", linq.Failure{Kind: linq.NotNullViolation, Column: "note"}},
		"check":                      {3819, "Check constraint 'ck_seats_label' is violated.", linq.Failure{Kind: linq.CheckViolation, Constraint: "ck_seats_label"}},
		"deadlock":                   {1213, "Deadlock found when trying to get lock", linq.Failure{Kind: linq.Deadlock}},
		"lock timeout":               {1205, "Lock wait timeout exceeded", linq.Failure{Kind: linq.LockTimeout}},
		"too long":                   {1406, "Data too long for column 'label' at row 1", linq.Failure{Kind: linq.ValueTooLong}},
		"out of range":               {1264, "Out of range value for column 'n' at row 1", linq.Failure{Kind: linq.ValueTooLong}},
		"unique with another layout": {1062, "something else", linq.Failure{Kind: linq.UniqueViolation}},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			driverError := &gomysql.MySQLError{Number: test.number, Message: test.message}

			got, known := mysql.Dialect{}.ClassifyError(fmt.Errorf("wrapped: %w", driverError))

			if !known || got != test.want {
				t.Errorf("got %+v and %v, want %+v", got, known, test.want)
			}
		})
	}
}

func TestClassifyErrorIgnoresWhatItDoesNotKnow(t *testing.T) {
	for name, err := range map[string]error{
		"another number":        &gomysql.MySQLError{Number: 1146},
		"an error of no driver": errors.New("boom"),
	} {
		t.Run(name, func(t *testing.T) {
			if _, known := (mysql.Dialect{}).ClassifyError(err); known {
				t.Error("got a known failure")
			}
		})
	}
}
