package migrate

import (
	"fmt"
	"regexp"
	"strings"
)

// Statements turns the steps of a migration into SQL.
func Statements(dialect Dialect, operations []Operation) ([]string, error) {
	var statements []string

	if inliner, canInline := dialect.(ConstraintInliner); canInline && inliner.InlineConstraints() {
		operations = withoutConstraintDropsBeforeDropTable(operations)
	}

	if checker, canCheck := dialect.(OperationChecker); canCheck {
		for _, operation := range operations {
			if err := checker.CheckOperation(operation); err != nil {
				return nil, err
			}
		}
	}

	if inliner, canInline := dialect.(ConstraintInliner); canInline && inliner.InlineConstraints() {
		var err error
		if operations, err = inlineConstraints(operations); err != nil {
			return nil, err
		}
	}

	for _, operation := range operations {
		next, err := statementsOf(dialect, operation)
		if err != nil {
			return nil, err
		}

		statements = append(statements, next...)
	}

	return statements, nil
}

// withoutConstraintDropsBeforeDropTable removes the drop of a foreign key or a check of a table
// that the list drops later. The table takes its constraints along, and the drop is what the
// undo of a CREATE TABLE writes first.
func withoutConstraintDropsBeforeDropTable(operations []Operation) []Operation {
	dropped := map[string]bool{}

	for _, operation := range operations {
		if drop, isDrop := operation.(*DropTable); isDrop {
			dropped[drop.Name] = true
		}
	}

	result := make([]Operation, 0, len(operations))

	for _, operation := range operations {
		switch operation := operation.(type) {
		case *DropForeignKey:
			if dropped[operation.Table] {
				continue
			}
		case *DropCheck:
			if dropped[operation.Table] {
				continue
			}
		}

		result = append(result, operation)
	}

	return result
}

// inlineConstraints moves the foreign keys and checks of a table that the list creates into its CreateTable.
func inlineConstraints(operations []Operation) ([]Operation, error) {
	created := map[string]*CreateTable{}
	result := make([]Operation, 0, len(operations))

	for _, operation := range operations {
		switch operation := operation.(type) {
		case *CreateTable:
			copied := *operation
			created[operation.Name] = &copied
			result = append(result, &copied)
		case *AddForeignKey:
			table, found := created[operation.Table]
			if !found {
				return nil, fmt.Errorf("migrate: this database can't add the foreign key %s to the table %s, which exists already. Create the table again, with Sql", operation.ForeignKey.Name, operation.Table)
			}

			table.ForeignKeys = append(table.ForeignKeys, operation.ForeignKey)
		case *AddCheck:
			table, found := created[operation.Table]
			if !found {
				return nil, fmt.Errorf("migrate: this database can't add the check %s to the table %s, which exists already. Create the table again, with Sql", operation.Check.Name, operation.Table)
			}

			table.Checks = append(table.Checks, operation.Check)
		default:
			result = append(result, operation)
		}
	}

	return result, nil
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

	for _, key := range operation.ForeignKeys {
		definitions = append(definitions, "CONSTRAINT "+dialect.QuoteIdentifier(key.Name)+" FOREIGN KEY ("+quoteAll(dialect, key.Columns)+
			") REFERENCES "+dialect.QuoteIdentifier(key.RefTable)+" ("+quoteAll(dialect, key.RefColumns)+")")
	}

	for _, check := range operation.Checks {
		definitions = append(definitions, "CONSTRAINT "+dialect.QuoteIdentifier(check.Name)+" CHECK ("+expandColumns(dialect, check.Expression)+")")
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
