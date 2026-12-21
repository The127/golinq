package migrate

import (
	"context"
	"database/sql"
)

// ConstraintInliner is a Dialect that can't add a foreign key or a check to a
// table that exists, like SQLite. Statements writes the constraints of a table that the
// same migration creates inside its CREATE TABLE, and returns an error for any other.
type ConstraintInliner interface {
	InlineConstraints() bool
}

// OperationChecker is a Dialect that can't do some steps. Statements asks it
// before it writes a step, so the error says what the database can't do.
type OperationChecker interface {
	CheckOperation(operation Operation) error
}

// Dialect holds everything that differs between databases. The dialect
// packages of golinq, like dialect/postgres, implement it next to linq.Dialect.
type Dialect interface {
	QuoteIdentifier(name string) string
	// Placeholder returns the marker for the nth argument, counting from 1.
	Placeholder(position int) string
	// ColumnDefinition is what follows the name of the column in CREATE TABLE
	// and ADD COLUMN: the type, NULL or NOT NULL, the identity and the default.
	ColumnDefinition(column Column) (string, error)
	// AlterColumn changes a column from old to new.
	AlterColumn(table string, oldColumn, newColumn Column) ([]string, error)
	DropForeignKey(table, name string) string
	// DropCheck writes the statement that drops a CHECK constraint.
	DropCheck(table, name string) string
	// CreateIndex writes the statement that creates an index. It returns an
	// error for an option that the database can't do.
	CreateIndex(table string, index Index) (string, error)
	DropIndex(table, name string) string
	// TransactionalDDL tells whether the database can undo schema changes. If
	// it can't, a migration that fails halfway stays half applied.
	TransactionalDDL() bool
	// Lock waits until no other process is migrating, and returns the function
	// that lets the next one go. The lock lives on the connection.
	Lock(ctx context.Context, conn *sql.Conn) (release func(context.Context) error, err error)
}
