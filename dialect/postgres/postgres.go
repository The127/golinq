// Package postgres is the linq dialect for PostgreSQL.
package postgres

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/The127/golinq/linq"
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

// LockClause writes FOR UPDATE or FOR SHARE, with NOWAIT or SKIP LOCKED.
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

// GroupsFrames says that a window can have a GROUPS frame.
func (Dialect) GroupsFrames() bool { return true }

// UpsertClause writes ON CONFLICT. Without assignments the row stays as it is.
func (Dialect) UpsertClause(conflict, assignments []string, _ string) string {
	return upsertClause(conflict, assignments)
}

// IncomingColumn reads a column of the row that was proposed for insertion.
func (Dialect) IncomingColumn(quotedColumn string) string { return "EXCLUDED." + quotedColumn }

func upsertClause(conflict, assignments []string) string {
	clause := " ON CONFLICT (" + strings.Join(conflict, ", ") + ")"
	if len(assignments) == 0 {
		return clause + " DO NOTHING"
	}

	return clause + " DO UPDATE SET " + strings.Join(assignments, ", ")
}

// CastToFloat converts to a double.
func (Dialect) CastToFloat(value string) string { return "CAST(" + value + " AS double precision)" }

// CastToInteger cuts the fraction off first, because PostgreSQL rounds when it converts.
func (Dialect) CastToInteger(value string) string { return "CAST(TRUNC(" + value + ") AS bigint)" }

// ByteLength counts the bytes of a text.
func (Dialect) ByteLength(text string) string { return "OCTET_LENGTH(" + text + ")" }

// CharLength counts the characters of a text.
func (Dialect) CharLength(text string) string { return "CHAR_LENGTH(" + text + ")" }

// TimePart reads a part of a time as an integer. EXTRACT gives a numeric, which is cast so it scans into an int.
func (Dialect) TimePart(part linq.TimePart, value string) string {
	return "CAST(EXTRACT(" + string(part) + " FROM " + value + ") AS integer)"
}

// UsesXmin says that every row has the system column xmin, which a Session can use as the version.
func (Dialect) UsesXmin() bool { return true }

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
	if pkg != "linqpq" {
		return "", false
	}

	switch name {
	case "ILike":
		return "(" + arguments[0] + " ILIKE " + arguments[1] + " ESCAPE '!')", true
	case "JSONHasKey":
		return "jsonb_exists(" + arguments[0] + ", " + arguments[1] + ")", true
	case "HstoreHasKey":
		return "exist(" + arguments[0] + ", " + arguments[1] + ")", true
	case "HstoreContains":
		return "(" + arguments[0] + " @> (" + arguments[1] + ")::hstore)", true
	case "HstoreGet":
		return "(" + arguments[0] + " -> " + arguments[1] + ")", true
	case "JSONPathExists":
		return "jsonb_path_exists(" + arguments[0] + ", (" + arguments[1] + ")::text::jsonpath)", true
	}

	return "", false
}

// JSONValue reads inside a jsonb column. The path is sent as text, so a key can be anything.
func (Dialect) JSONValue(column string, path []linq.JSONPathElement, leaf linq.JSONLeaf, bind func(value any) string) string {
	elements := make([]string, len(path))

	for index, element := range path {
		if element.IsIndex {
			elements[index] = bind(strconv.Itoa(element.Index))
		} else {
			elements[index] = bind(element.Key)
		}
	}

	arguments := column + ", " + strings.Join(elements, ", ")

	switch leaf {
	case linq.JSONLeafString:
		return "jsonb_extract_path_text(" + arguments + ")"
	case linq.JSONLeafInteger:
		return "(jsonb_extract_path_text(" + arguments + "))::bigint"
	case linq.JSONLeafFloat:
		return "(jsonb_extract_path_text(" + arguments + "))::double precision"
	case linq.JSONLeafBool:
		return "(jsonb_extract_path_text(" + arguments + "))::boolean"
	case linq.JSONLeafOther:
	}

	return "jsonb_extract_path(" + arguments + ")"
}

// JSONContains writes the @> operator.
func (Dialect) JSONContains(column, candidate string) string {
	return "(" + column + " @> (" + candidate + ")::text::jsonb)"
}

var _ linq.JSONDialect = Dialect{}

var _ linq.FunctionDialect = Dialect{}
