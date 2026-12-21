package sqlite

import (
	"regexp"
	"strings"

	"github.com/The127/golinq/linq"
)

var _ linq.ErrorClassifier = Dialect{}

var (
	// "UNIQUE constraint failed: seats.label, seats.row". A PRIMARY KEY fails the same way.
	uniqueColumns = regexp.MustCompile(`(?:UNIQUE|PRIMARY KEY|NOT NULL) constraint failed: (.+?)(?: \(\d+\))?$`)
	// "CHECK constraint failed: ck_tickets_price".
	checkName = regexp.MustCompile(`CHECK constraint failed: (.+?)(?: \(\d+\))?$`)
)

// ClassifyError reads the message of the error, because SQLite names a failed
// constraint in its message and the drivers differ in how they carry the code. Any
// driver works. SQLite doesn't say which unique constraint or foreign key
// failed, only the columns of a unique one, so Failure has the columns and no
// constraint name for those.
func (Dialect) ClassifyError(err error) (linq.Failure, bool) {
	if err == nil {
		return linq.Failure{}, false
	}

	message := err.Error()

	switch {
	case strings.Contains(message, "UNIQUE constraint failed"), strings.Contains(message, "PRIMARY KEY constraint failed"):
		table, columns := tableAndColumns(message)

		return linq.Failure{Kind: linq.UniqueViolation, Table: table, Column: columns}, true
	case strings.Contains(message, "FOREIGN KEY constraint failed"):
		return linq.Failure{Kind: linq.ForeignKeyViolation}, true
	case strings.Contains(message, "NOT NULL constraint failed"):
		table, column := tableAndColumns(message)

		return linq.Failure{Kind: linq.NotNullViolation, Table: table, Column: column}, true
	case strings.Contains(message, "CHECK constraint failed"):
		match := checkName.FindStringSubmatch(message)
		if match == nil {
			return linq.Failure{Kind: linq.CheckViolation}, true
		}

		return linq.Failure{Kind: linq.CheckViolation, Constraint: match[1]}, true
	case strings.Contains(message, "database is locked"), strings.Contains(message, "database table is locked"):
		return linq.Failure{Kind: linq.LockTimeout}, true
	}

	return linq.Failure{}, false
}

// tableAndColumns reads "seats.label, seats.row" as the table seats and the columns "label, row".
func tableAndColumns(message string) (table, columns string) {
	match := uniqueColumns.FindStringSubmatch(message)
	if match == nil {
		return "", ""
	}

	var names []string

	for _, qualified := range strings.Split(match[1], ", ") {
		owner, column, found := strings.Cut(qualified, ".")
		if !found {
			return "", ""
		}

		table = owner

		names = append(names, column)
	}

	return table, strings.Join(names, ", ")
}
