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

// Returning is the clause that makes an INSERT return the columns.
func (dialect Dialect) Returning(columns ...string) string {
	quoted := make([]string, len(columns))
	for index, column := range columns {
		quoted[index] = dialect.QuoteIdentifier(column)
	}

	return " RETURNING " + strings.Join(quoted, ", ")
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

// RenderFunction writes the functions of package linqpq.
func (Dialect) RenderFunction(pkg, name string, arguments []string) (string, bool) {
	if pkg == "linqpq" && name == "ILike" {
		return "(" + arguments[0] + " ILIKE " + arguments[1] + " ESCAPE '!')", true
	}

	return "", false
}

var _ linq.FunctionDialect = Dialect{}
