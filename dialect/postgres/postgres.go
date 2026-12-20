// Package postgres is the linq dialect for PostgreSQL.
package postgres

import (
	"fmt"
	"strings"

	"golinq/linq"
)

type Dialect struct{}

var _ linq.Dialect = Dialect{}

func (Dialect) QuoteIdentifier(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func (Dialect) Placeholder(position int) string { return fmt.Sprintf("$%d", position) }

// IntegerDivide uses "/", which truncates when both sides are integers.
func (Dialect) IntegerDivide(left, right string) string { return "(" + left + " / " + right + ")" }

func (Dialect) Concat(left, right string) string { return "(" + left + " || " + right + ")" }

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
