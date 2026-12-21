package linq

import (
	"fmt"
	"strings"

	"github.com/The127/golinq/migrate"
)

// checkDialect writes the SQL of a CHECK so that every database can read it: a
// column is {{name}}, and the migration puts in the quotes of its database.
type checkDialect struct{}

func (checkDialect) QuoteIdentifier(name string) string { return "{{" + name + "}}" }

// Placeholder is a marker for the nth value, which renderCheck replaces with the value itself.
func (checkDialect) Placeholder(position int) string { return fmt.Sprintf("{{$%d}}", position) }

func (checkDialect) Concat(left, right string) string { return "CONCAT(" + left + ", " + right + ")" }

func (checkDialect) IntegerDivide(left, right string) string { return "(" + left + " / " + right + ")" }

func (checkDialect) Paging(_, _ *int) string { return "" }

// checkOf describes a check for migrations.
func (mapping *Mapping) checkOf(entity *EntityMap, check CheckMap) (migrate.Check, error) {
	if check.Condition == nil {
		return migrate.Check{Name: check.Name, Expression: check.SQL}, nil
	}

	r := newRenderer(checkDialect{}, mapping, entity)
	r.unqualified = true

	condition, err := r.renderBody(*check.Condition)
	if err != nil {
		return migrate.Check{}, fmt.Errorf("the check %s: %w", check.Name, err)
	}

	// A CHECK can't have parameters, so the values go into the SQL.
	for position, value := range r.args {
		literal, err := sqlLiteral(value)
		if err != nil {
			return migrate.Check{}, fmt.Errorf("the check %s: %w", check.Name, err)
		}

		condition = strings.ReplaceAll(condition, fmt.Sprintf("{{$%d}}", position+1), literal)
	}

	return migrate.Check{Name: check.Name, Expression: condition}, nil
}
