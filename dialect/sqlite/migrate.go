package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/The127/golinq/migrate"
)

var (
	_ migrate.Dialect           = Dialect{}
	_ migrate.ConstraintInliner = Dialect{}
	_ migrate.OperationChecker  = Dialect{}
)

// InlineConstraints is true, because SQLite can't add a foreign key or a check to a table later.
func (Dialect) InlineConstraints() bool { return true }

// CheckOperation refuses what SQLite can't do: change a column, and drop a constraint.
func (Dialect) CheckOperation(operation migrate.Operation) error {
	switch operation := operation.(type) {
	case *migrate.AlterColumn:
		if sameDefinition(Dialect{}, operation.Old, operation.New) {
			return nil
		}

		return fmt.Errorf("SQLite can't change the column %s.%s. Make a new column, copy the values and drop the old one, with Sql", operation.Table, operation.New.Name)
	case *migrate.DropForeignKey:
		return fmt.Errorf("SQLite can't drop the foreign key %s. Make the table again, with Sql", operation.Name)
	case *migrate.DropCheck:
		return fmt.Errorf("SQLite can't drop the check %s. Make the table again, with Sql", operation.Name)
	}

	return nil
}

func (Dialect) sqlType(column migrate.Column) (string, error) {
	if column.SQLType != "" {
		return column.SQLType, nil
	}

	switch column.Type {
	case migrate.Bool:
		return "boolean", nil
	case migrate.SmallInt, migrate.Int, migrate.BigInt:
		return "integer", nil
	case migrate.Float, migrate.Double:
		return "real", nil
	case migrate.String, migrate.UUID, migrate.JSON:
		// A UUID is its text, and JSON is text that json_extract reads. The
		// type name json would give the column the NUMERIC affinity, which turns
		// the text 12 into a number.
		return "text", nil
	case migrate.Bytes:
		return "blob", nil
	case migrate.Time:
		// The name makes the driver read the text back as a time.Time.
		return "datetime", nil
	}

	return "", fmt.Errorf("the type %q is not known", column.Type)
}

// ColumnDefinition writes what follows the name of the column in CREATE TABLE and ADD COLUMN.
// An identity column is an integer that is the primary key, which SQLite numbers on its own.
func (dialect Dialect) ColumnDefinition(column migrate.Column) (string, error) {
	sqlType, err := dialect.sqlType(column)
	if err != nil {
		return "", err
	}

	definition := sqlType
	if column.Nullable {
		definition += " NULL"
	} else {
		definition += " NOT NULL"
	}

	if column.Identity {
		if column.Default != "" {
			return "", fmt.Errorf("an identity column can't have a default")
		}

		return "integer NOT NULL", nil
	}

	if column.Default != "" {
		definition += " DEFAULT (" + column.Default + ")"
	}

	return definition, nil
}

// sameDefinition is true if SQLite stores both columns alike. It doesn't keep the
// length of a text, so making a column longer changes nothing.
func sameDefinition(dialect Dialect, oldColumn, newColumn migrate.Column) bool {
	oldDefinition, oldErr := dialect.ColumnDefinition(oldColumn)
	newDefinition, newErr := dialect.ColumnDefinition(newColumn)

	return oldErr == nil && newErr == nil && oldDefinition == newDefinition
}

// AlterColumn writes nothing if SQLite stores both columns alike, and is an error
// otherwise, because SQLite has no ALTER COLUMN. CheckOperation says so first.
func (dialect Dialect) AlterColumn(table string, oldColumn, newColumn migrate.Column) ([]string, error) {
	if sameDefinition(dialect, oldColumn, newColumn) {
		return nil, nil
	}

	return nil, fmt.Errorf("SQLite can't change the column %s.%s", table, newColumn.Name)
}

// DropForeignKey can't be done in SQLite, and CheckOperation refuses it before this.
func (Dialect) DropForeignKey(string, string) string { return "" }

// DropCheck can't be done in SQLite, and CheckOperation refuses it before this.
func (Dialect) DropCheck(string, string) string { return "" }

// CreateIndex writes CREATE INDEX with what SQLite can do: UNIQUE, DESC and a filter.
func (dialect Dialect) CreateIndex(table string, index migrate.Index) (string, error) {
	switch {
	case index.Method != "":
		return "", fmt.Errorf("index %s: SQLite has no index methods", index.Name)
	case len(index.Operators) > 0:
		return "", fmt.Errorf("index %s: SQLite has no operator classes", index.Name)
	case len(index.Include) > 0:
		return "", fmt.Errorf("index %s: SQLite can't include columns in an index", index.Name)
	case index.NullsNotDistinct:
		return "", fmt.Errorf("index %s: SQLite has no NULLS NOT DISTINCT", index.Name)
	}

	columns := make([]string, len(index.Columns))

	for position, column := range index.Columns {
		columns[position] = dialect.QuoteIdentifier(column)
		if slices.Contains(index.Descending, column) {
			columns[position] += " DESC"
		}
	}

	kind := ""
	if index.Unique {
		kind = "UNIQUE "
	}

	statement := "CREATE " + kind + "INDEX " + dialect.QuoteIdentifier(index.Name) + " ON " + dialect.QuoteIdentifier(table) + " (" + strings.Join(columns, ", ") + ")"
	if index.Filter != "" {
		statement += " WHERE " + index.Filter
	}

	return statement, nil
}

// DropIndex writes the statement that drops an index.
func (dialect Dialect) DropIndex(_, name string) string {
	return "DROP INDEX " + dialect.QuoteIdentifier(name)
}

// TransactionalDDL is true, because SQLite can undo schema changes.
func (Dialect) TransactionalDDL() bool { return true }

// Lock does nothing. SQLite lets one process write at a time, and a second migrator waits
// for the first at its first write.
func (Dialect) Lock(context.Context, *sql.Conn) (func(context.Context) error, error) {
	return func(context.Context) error { return nil }, nil
}
