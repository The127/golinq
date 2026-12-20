package migrate

import (
	"fmt"
	"regexp"
	"strings"
)

// Statements turns the steps of a migration into SQL.
func Statements(dialect Dialect, operations []Operation) ([]string, error) {
	var statements []string

	for _, operation := range operations {
		next, err := statementsOf(dialect, operation)
		if err != nil {
			return nil, err
		}

		statements = append(statements, next...)
	}

	return statements, nil
}

func statementsOf(dialect Dialect, operation Operation) ([]string, error) {
	quote := dialect.QuoteIdentifier

	switch operation := operation.(type) {
	case *CreateTable:
		return createTableStatement(dialect, operation, false)
	case *DropTable:
		return []string{"DROP TABLE " + quote(operation.Name)}, nil
	case *RenameTable:
		return []string{"ALTER TABLE " + quote(operation.From) + " RENAME TO " + quote(operation.To)}, nil
	case *AddColumn:
		definition, err := dialect.ColumnDefinition(operation.Column)
		return []string{"ALTER TABLE " + quote(operation.Table) + " ADD COLUMN " + quote(operation.Column.Name) + " " + definition}, err
	case *DropColumn:
		return []string{"ALTER TABLE " + quote(operation.Table) + " DROP COLUMN " + quote(operation.Name)}, nil
	case *RenameColumn:
		return []string{"ALTER TABLE " + quote(operation.Table) + " RENAME COLUMN " + quote(operation.From) + " TO " + quote(operation.To)}, nil
	case *AlterColumn:
		return dialect.AlterColumn(operation.Table, operation.Old, operation.New)
	case *CreateIndex:
		statement, err := dialect.CreateIndex(operation.Table, operation.Index)

		return []string{statement}, err
	case *DropIndex:
		return []string{dialect.DropIndex(operation.Table, operation.Name)}, nil
	case *AddForeignKey:
		key := operation.ForeignKey

		return []string{"ALTER TABLE " + quote(operation.Table) + " ADD CONSTRAINT " + quote(key.Name) + " FOREIGN KEY (" + quoteAll(dialect, key.Columns) +
			") REFERENCES " + quote(key.RefTable) + " (" + quoteAll(dialect, key.RefColumns) + ")"}, nil
	case *AddCheck:
		return []string{"ALTER TABLE " + quote(operation.Table) + " ADD CONSTRAINT " + quote(operation.Check.Name) + " CHECK (" + expandColumns(dialect, operation.Check.Expression) + ")"}, nil
	case *DropCheck:
		return []string{dialect.DropCheck(operation.Table, operation.Name)}, nil
	case *DropForeignKey:
		return []string{dialect.DropForeignKey(operation.Table, operation.Name)}, nil
	case *Sql:
		return []string{operation.Statement}, nil
	}

	return nil, fmt.Errorf("migrate: unknown step %T", operation)
}

func createTableStatement(dialect Dialect, operation *CreateTable, ifNotExists bool) ([]string, error) {
	definitions := make([]string, 0, len(operation.Columns)+1)
	for _, column := range operation.Columns {
		definition, err := dialect.ColumnDefinition(column)
		if err != nil {
			return nil, fmt.Errorf("%s.%s: %w", operation.Name, column.Name, err)
		}

		definitions = append(definitions, dialect.QuoteIdentifier(column.Name)+" "+definition)
	}

	if len(operation.PrimaryKey) > 0 {
		name := ""
		if operation.PrimaryKeyName != "" {
			name = "CONSTRAINT " + dialect.QuoteIdentifier(operation.PrimaryKeyName) + " "
		}

		definitions = append(definitions, name+"PRIMARY KEY ("+quoteAll(dialect, operation.PrimaryKey)+")")
	}

	exists := ""
	if ifNotExists {
		exists = "IF NOT EXISTS "
	}

	return []string{"CREATE TABLE " + exists + dialect.QuoteIdentifier(operation.Name) + " (\n  " + strings.Join(definitions, ",\n  ") + "\n)"}, nil
}

func quoteAll(dialect Dialect, names []string) string {
	quoted := make([]string, len(names))
	for index, name := range names {
		quoted[index] = dialect.QuoteIdentifier(name)
	}

	return strings.Join(quoted, ", ")
}

// columnMarker finds the {{column}} in the expression of a check.
var columnMarker = regexp.MustCompile(`\{\{([^{}]+)\}\}`)

// expandColumns puts the quotes of the dialect around each {{column}}.
func expandColumns(dialect Dialect, expression string) string {
	return columnMarker.ReplaceAllStringFunc(expression, func(marker string) string {
		return dialect.QuoteIdentifier(marker[2 : len(marker)-2])
	})
}
