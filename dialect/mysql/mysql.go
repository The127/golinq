// Package mysql is the linq dialect for MySQL and MariaDB.
package mysql

import (
	"fmt"
	"golinq/linq"
	"strings"
)

// Dialect writes the SQL of MySQL.
type Dialect struct{}

var _ linq.Dialect = Dialect{}

// QuoteIdentifier wraps name in backticks and doubles the backticks inside it.
func (Dialect) QuoteIdentifier(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}

// Placeholder is a question mark, whatever the position of the argument.
func (Dialect) Placeholder(int) string { return "?" }

// IntegerDivide uses DIV, because "/" gives a decimal in MySQL.
func (Dialect) IntegerDivide(left, right string) string { return "(" + left + " DIV " + right + ")" }

// Concat uses CONCAT because "||" means OR in MySQL.
func (Dialect) Concat(left, right string) string { return "CONCAT(" + left + ", " + right + ")" }

// Paging adds a huge LIMIT when only skip is set, because MySQL has no
// OFFSET without LIMIT. The number is the largest value MySQL accepts.
func (Dialect) Paging(take, skip *int) string {
	if take == nil && skip == nil {
		return ""
	}

	limit := "18446744073709551615"
	if take != nil {
		limit = fmt.Sprint(*take)
	}

	clause := " LIMIT " + limit
	if skip != nil {
		clause += fmt.Sprintf(" OFFSET %d", *skip)
	}

	return clause
}

// BinaryUUIDs makes linq send and read a UUID as the 16 bytes of a binary(16) column.
func (Dialect) BinaryUUIDs() bool { return true }
