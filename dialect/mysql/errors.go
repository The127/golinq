package mysql

import (
	"errors"
	"regexp"

	"github.com/The127/golinq/linq"

	gomysql "github.com/go-sql-driver/mysql"
)

var _ linq.ErrorClassifier = Dialect{}

var (
	// "Duplicate entry 'x' for key 'orders.ix_orders_code'", and without the table before MySQL 8.0.19.
	duplicateKey = regexp.MustCompile(`for key '(?:([^'.]+)\.)?([^']+)'`)
	// "... CONSTRAINT `fk_orders_users` FOREIGN KEY (`user_id`) REFERENCES ..."
	foreignKeyName = regexp.MustCompile("CONSTRAINT `([^`]+)` FOREIGN KEY")
	notNullColumn  = regexp.MustCompile("Column '([^']+)' cannot be null")
	checkName      = regexp.MustCompile("Check constraint '([^']+)' is violated")
)

// ClassifyError reads the error number of a *mysql.MySQLError, and the name of the constraint from its message.
func (Dialect) ClassifyError(err error) (linq.Failure, bool) {
	var database *gomysql.MySQLError
	if !errors.As(err, &database) {
		return linq.Failure{}, false
	}

	switch database.Number {
	case 1062:
		match := duplicateKey.FindStringSubmatch(database.Message)
		if match == nil {
			return linq.Failure{Kind: linq.UniqueViolation}, true
		}

		return linq.Failure{Kind: linq.UniqueViolation, Table: match[1], Constraint: match[2]}, true
	case 1451, 1452:
		return linq.Failure{Kind: linq.ForeignKeyViolation, Constraint: firstGroup(foreignKeyName, database.Message)}, true
	case 1048:
		return linq.Failure{Kind: linq.NotNullViolation, Column: firstGroup(notNullColumn, database.Message)}, true
	case 3819:
		return linq.Failure{Kind: linq.CheckViolation, Constraint: firstGroup(checkName, database.Message)}, true
	case 1213:
		return linq.Failure{Kind: linq.Deadlock}, true
	case 1205, 3572:
		return linq.Failure{Kind: linq.LockTimeout}, true
	case 1406, 1264:
		return linq.Failure{Kind: linq.ValueTooLong}, true
	}

	return linq.Failure{}, false
}

func firstGroup(pattern *regexp.Regexp, text string) string {
	if match := pattern.FindStringSubmatch(text); match != nil {
		return match[1]
	}

	return ""
}
