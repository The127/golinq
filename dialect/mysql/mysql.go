// Package mysql is the linq dialect for MySQL and MariaDB.
package mysql

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/The127/golinq/linq"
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

// CastToFloat converts to a double.
func (Dialect) CastToFloat(value string) string { return "CAST(" + value + " AS DOUBLE)" }

// CastToInteger cuts the fraction off first, because MySQL rounds when it converts.
func (Dialect) CastToInteger(value string) string {
	return "CAST(TRUNCATE(" + value + ", 0) AS SIGNED)"
}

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

// UpsertClause writes ON DUPLICATE KEY UPDATE. MySQL has no conflict target, so any unique key of
// the table that the row clashes with counts. Without assignments the row stays as it is, which
// MySQL writes as a column that is set to itself, because INSERT IGNORE would also hide other errors.
func (Dialect) UpsertClause(_, assignments []string, keyColumn string) string {
	if len(assignments) == 0 {
		return " ON DUPLICATE KEY UPDATE " + keyColumn + " = " + keyColumn
	}

	return " ON DUPLICATE KEY UPDATE " + strings.Join(assignments, ", ")
}

// IncomingColumn reads a column of the row that was proposed for insertion.
func (Dialect) IncomingColumn(quotedColumn string) string { return "VALUES(" + quotedColumn + ")" }

// Average writes AVG of a double, because the AVG of a whole number is a DECIMAL that MySQL cuts to four digits.
func (Dialect) Average(value string) string { return "AVG(CAST(" + value + " AS DOUBLE))" }

// ByteLength counts the bytes of a text, which LENGTH does in MySQL.
func (Dialect) ByteLength(text string) string { return "LENGTH(" + text + ")" }

// CharLength counts the characters of a text.
func (Dialect) CharLength(text string) string { return "CHAR_LENGTH(" + text + ")" }

// TimePart reads a part of a time as an integer.
func (Dialect) TimePart(part linq.TimePart, value string) string {
	return strings.ToUpper(string(part)) + "(" + value + ")"
}

// LockClause writes FOR UPDATE or FOR SHARE, with NOWAIT or SKIP LOCKED. MySQL has them from version 8.0.1.
func (Dialect) LockClause(mode linq.LockMode, wait linq.LockWait) string {
	clause := " FOR UPDATE"
	if mode == linq.LockForShare {
		clause = " FOR SHARE"
	}

	switch wait {
	case linq.LockNoWait:
		clause += " NOWAIT"
	case linq.LockSkipLocked:
		clause += " SKIP LOCKED"
	case linq.LockWaitForever:
	}

	return clause
}

// BinaryUUIDs makes linq send and read a UUID as the 16 bytes of a binary(16) column.
func (Dialect) BinaryUUIDs() bool { return true }

// JSONValue reads inside a json column. The path is sent as one text, like $.Sizes."font"[0].
func (Dialect) JSONValue(column string, path []linq.JSONPathElement, leaf linq.JSONLeaf, bind func(value any) string) string {
	var jsonPath strings.Builder

	jsonPath.WriteString("$")

	for _, element := range path {
		switch {
		case element.IsIndex:
			fmt.Fprintf(&jsonPath, "[%d]", element.Index)
		case isPlainKey(element.Key):
			jsonPath.WriteString("." + element.Key)
		default:
			jsonPath.WriteString("." + strconv.Quote(element.Key))
		}
	}

	extracted := "JSON_UNQUOTE(JSON_EXTRACT(" + column + ", " + bind(jsonPath.String()) + "))"

	switch leaf {
	case linq.JSONLeafInteger:
		return "CAST(" + extracted + " AS SIGNED)"
	case linq.JSONLeafFloat:
		return "CAST(" + extracted + " AS DOUBLE)"
	case linq.JSONLeafBool:
		return "(" + extracted + " = 'true')"
	case linq.JSONLeafString:
		return extracted
	case linq.JSONLeafOther:
	}

	return "JSON_EXTRACT(" + column + ", " + bind(jsonPath.String()) + ")"
}

// isPlainKey tells whether a key can follow a dot in a path without quotes.
func isPlainKey(key string) bool {
	for index, character := range key {
		isLetter := character == '_' || (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z')
		if !isLetter && (index == 0 || character < '0' || character > '9') {
			return false
		}
	}

	return key != ""
}

// JSONContains writes JSON_CONTAINS.
func (Dialect) JSONContains(column, candidate string) string {
	return "JSON_CONTAINS(" + column + ", " + candidate + ")"
}

var _ linq.JSONDialect = Dialect{}
