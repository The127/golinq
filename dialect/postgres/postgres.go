// Package postgres is the linq dialect for PostgreSQL.
package postgres

import (
	"fmt"
	"golinq/linq"
	"strings"
)

// Dialect writes the SQL of PostgreSQL.
type Dialect struct{}

var _ linq.Dialect = Dialect{}

// QuoteIdentifier wraps name in double quotes and doubles the quotes inside it.
func (Dialect) QuoteIdentifier(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// Placeholder is a dollar sign and the position of the argument.
func (Dialect) Placeholder(position int) string { return fmt.Sprintf("$%d", position) }

// IntegerDivide uses "/", which truncates when both sides are integers.
func (Dialect) IntegerDivide(left, right string) string { return "(" + left + " / " + right + ")" }

// Concat joins two texts with ||.
func (Dialect) Concat(left, right string) string { return "(" + left + " || " + right + ")" }

// Returning is the clause that makes an INSERT return the generated key.
func (dialect Dialect) Returning(column string) string {
	return " RETURNING " + dialect.QuoteIdentifier(column)
}

// Paging writes LIMIT and OFFSET.
func (Dialect) Paging(take, skip *int) string {
	var clause string
	if take != nil {
		clause += fmt.Sprintf(" LIMIT %d", *take)
	}

	if skip != nil {
		clause += fmt.Sprintf(" OFFSET %d", *skip)
	}

	return clause
}
