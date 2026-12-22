// Package sqlite is the linq dialect for SQLite.
//
// It writes SQL for SQLite 3.35 or newer, which has RETURNING. It doesn't import
// a driver. Use one that you like, like modernc.org/sqlite or mattn/go-sqlite3,
// and turn foreign keys on, because SQLite checks them only if you ask:
//
//	conn, err := sql.Open("sqlite", "file:app.db?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
package sqlite

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/The127/golinq/linq"
)

// Dialect writes the SQL of SQLite.
type Dialect struct{}

var (
	_ linq.Dialect     = Dialect{}
	_ linq.JSONDialect = Dialect{}
)

// QuoteIdentifier wraps name in double quotes and doubles the quotes inside it.
func (Dialect) QuoteIdentifier(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// Placeholder is a question mark, whatever the position of the argument.
func (Dialect) Placeholder(int) string { return "?" }

// IntegerDivide is "/", which drops the fraction of two integers in SQLite.
func (Dialect) IntegerDivide(left, right string) string { return "(" + left + " / " + right + ")" }

// Concat uses "||".
func (Dialect) Concat(left, right string) string { return "(" + left + " || " + right + ")" }

// GroupsFrames says that a window can have a GROUPS frame, which SQLite has from version 3.28.
func (Dialect) GroupsFrames() bool { return true }

// UpsertClause writes ON CONFLICT, which SQLite has from version 3.24. Without assignments the row stays as it is.
func (Dialect) UpsertClause(conflict, assignments []string, _ string) string {
	clause := " ON CONFLICT (" + strings.Join(conflict, ", ") + ")"
	if len(assignments) == 0 {
		return clause + " DO NOTHING"
	}

	return clause + " DO UPDATE SET " + strings.Join(assignments, ", ")
}

// IncomingColumn reads a column of the row that was proposed for insertion.
func (Dialect) IncomingColumn(quotedColumn string) string { return "excluded." + quotedColumn }

// CastToFloat converts to a real number.
func (Dialect) CastToFloat(value string) string { return "CAST(" + value + " AS REAL)" }

// CastToInteger drops the fraction, which SQLite does when it converts.
func (Dialect) CastToInteger(value string) string { return "CAST(" + value + " AS INTEGER)" }

// ByteLength counts the bytes of a text. LENGTH counts characters, but it counts bytes of a blob.
func (Dialect) ByteLength(text string) string { return "LENGTH(CAST(" + text + " AS BLOB))" }

// CharLength counts the characters of a text.
func (Dialect) CharLength(text string) string { return "LENGTH(" + text + ")" }

// TimePart reads a part of a time as an integer. The driver stores a time as text like
// "2024-03-15 13:45:30 +0000 UTC", which strftime can't read, so the part is cut out of the text.
// It is the part in the zone that the time was stored with.
func (Dialect) TimePart(part linq.TimePart, value string) string {
	positions := map[linq.TimePart]string{
		linq.PartYear: "1, 4", linq.PartMonth: "6, 2", linq.PartDay: "9, 2", linq.PartHour: "12, 2", linq.PartMinute: "15, 2", linq.PartSecond: "18, 2",
	}[part]

	return "CAST(SUBSTR(" + value + ", " + positions + ") AS INTEGER)"
}

// Paging adds LIMIT -1 when only skip is set, because SQLite has no OFFSET without LIMIT.
func (Dialect) Paging(take, skip *int) string {
	if take == nil && skip == nil {
		return ""
	}

	limit := "-1"
	if take != nil {
		limit = strconv.Itoa(*take)
	}

	clause := " LIMIT " + limit
	if skip != nil {
		clause += " OFFSET " + strconv.Itoa(*skip)
	}

	return clause
}

// Returning is the clause that makes an INSERT return the columns.
func (dialect Dialect) Returning(columns ...string) string {
	quoted := make([]string, len(columns))
	for index, column := range columns {
		quoted[index] = dialect.QuoteIdentifier(column)
	}

	return " RETURNING " + strings.Join(quoted, ", ")
}

// JSONValue reads inside a JSON column with json_extract. The path is sent as one text, like $.Sizes."font"[0].
func (Dialect) JSONValue(column string, path []linq.JSONPathElement, leaf linq.JSONLeaf, bind func(value any) string) string {
	var jsonPath strings.Builder

	jsonPath.WriteString("$")

	for _, element := range path {
		switch {
		case element.IsIndex:
			fmt.Fprintf(&jsonPath, "[%d]", element.Index)
		default:
			jsonPath.WriteString("." + strconv.Quote(element.Key))
		}
	}

	extracted := "json_extract(" + column + ", " + bind(jsonPath.String()) + ")"

	switch leaf {
	case linq.JSONLeafInteger:
		return "CAST(" + extracted + " AS INTEGER)"
	case linq.JSONLeafFloat:
		return "CAST(" + extracted + " AS REAL)"
	case linq.JSONLeafBool, linq.JSONLeafString, linq.JSONLeafOther:
	}

	return extracted
}
