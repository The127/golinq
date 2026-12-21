package migrate

import (
	"fmt"
	"maps"
	"slices"
)

// Diff returns the steps that lead from one schema to another, and warnings
// about steps that lose data or that may be a rename. A rename looks like a
// dropped and an added column, because the schemas don't tell. If it is one,
// edit the migration and use RenameColumn or RenameTable.
//
// Diff does not change the primary key of a table, because that needs
// decisions about the data. It returns an error, and you write the migration
// by hand.
func Diff(oldSnapshot, newSnapshot Snapshot) (operations []Operation, warnings []string, err error) {
	oldSnapshot.Normalize()
	newSnapshot.Normalize()

	var steps diffSteps

	for _, oldTable := range oldSnapshot.Tables {
		newTable, kept := newSnapshot.table(oldTable.Name)
		if !kept {
			steps.dropTable(oldTable)

			continue
		}

		if err := steps.changeTable(oldTable, newTable); err != nil {
			return nil, nil, err
		}
	}

	for _, newTable := range newSnapshot.Tables {
		if _, existed := oldSnapshot.table(newTable.Name); !existed {
			steps.createTable(newTable)
		}
	}

	if len(steps.dropTables) > 0 && len(steps.createTables) > 0 {
		steps.warnings = append(steps.warnings, "a table is dropped and another one is created. If it is a rename, use RenameTable to keep the rows")
	}

	return steps.inOrder(), steps.warnings, nil
}

// diffSteps collects the operations of a diff by kind, because the kinds run in a fixed order.
type diffSteps struct {
	dropForeignKeys, dropIndexes, dropChecks, dropTables, createTables, changeColumns, createIndexes, addChecks, addForeignKeys []Operation

	warnings []string
}

// inOrder puts constraints first on the way out and last on the way in, so no
// statement refers to something that doesn't exist.
func (steps *diffSteps) inOrder() []Operation {
	var operations []Operation

	for _, step := range [][]Operation{steps.dropForeignKeys, steps.dropIndexes, steps.dropChecks, steps.dropTables, steps.createTables, steps.changeColumns, steps.createIndexes, steps.addChecks, steps.addForeignKeys} {
		operations = append(operations, step...)
	}

	return operations
}

func (steps *diffSteps) dropTable(table Table) {
	for _, foreignKey := range table.ForeignKeys {
		steps.dropForeignKeys = append(steps.dropForeignKeys, &DropForeignKey{Table: table.Name, Name: foreignKey.Name})
	}

	steps.dropTables = append(steps.dropTables, &DropTable{Name: table.Name})
	steps.warnings = append(steps.warnings, fmt.Sprintf("the table %s is dropped, and its rows are lost", table.Name))
}

func (steps *diffSteps) createTable(table Table) {
	steps.createTables = append(steps.createTables, &CreateTable{Name: table.Name, Columns: table.Columns, PrimaryKey: table.PrimaryKey, PrimaryKeyName: table.PrimaryKeyName})

	for _, index := range table.Indexes {
		steps.createIndexes = append(steps.createIndexes, &CreateIndex{Table: table.Name, Index: index})
	}

	for _, check := range table.Checks {
		steps.addChecks = append(steps.addChecks, &AddCheck{Table: table.Name, Check: check})
	}

	for _, foreignKey := range table.ForeignKeys {
		steps.addForeignKeys = append(steps.addForeignKeys, &AddForeignKey{Table: table.Name, ForeignKey: foreignKey})
	}
}

// changeTable adds what leads from a table to its new version.
func (steps *diffSteps) changeTable(oldTable, newTable Table) error {
	if !slices.Equal(oldTable.PrimaryKey, newTable.PrimaryKey) {
		return fmt.Errorf("the primary key of %s changes from (%v) to (%v), which needs decisions about the data. Write that migration by hand", oldTable.Name, oldTable.PrimaryKey, newTable.PrimaryKey)
	}

	if oldTable.PrimaryKeyName != newTable.PrimaryKeyName {
		return fmt.Errorf("the primary key of %s is named %q and would be named %q. Renaming a primary key is different in every database, so write that migration by hand", oldTable.Name, oldTable.PrimaryKeyName, newTable.PrimaryKeyName)
	}

	for _, oldKey := range oldTable.ForeignKeys {
		if newKey, found := foreignKeyNamed(newTable, oldKey.Name); !found || !foreignKeysEqual(oldKey, newKey) {
			steps.dropForeignKeys = append(steps.dropForeignKeys, &DropForeignKey{Table: oldTable.Name, Name: oldKey.Name})
		}
	}

	for _, oldCheck := range oldTable.Checks {
		if newCheck, found := checkNamed(newTable, oldCheck.Name); !found || newCheck != oldCheck {
			steps.dropChecks = append(steps.dropChecks, &DropCheck{Table: oldTable.Name, Name: oldCheck.Name})
		}
	}

	for _, oldIndex := range oldTable.Indexes {
		if newIndex, found := indexNamed(newTable, oldIndex.Name); !found || !indexesEqual(oldIndex, newIndex) {
			steps.dropIndexes = append(steps.dropIndexes, &DropIndex{Table: oldTable.Name, Name: oldIndex.Name})
		}
	}

	columnOperations, columnWarnings := diffColumns(oldTable, newTable)
	steps.changeColumns = append(steps.changeColumns, columnOperations...)
	steps.warnings = append(steps.warnings, columnWarnings...)

	for _, newIndex := range newTable.Indexes {
		if oldIndex, found := indexNamed(oldTable, newIndex.Name); !found || !indexesEqual(oldIndex, newIndex) {
			steps.createIndexes = append(steps.createIndexes, &CreateIndex{Table: newTable.Name, Index: newIndex})
		}
	}

	for _, newCheck := range newTable.Checks {
		if oldCheck, found := checkNamed(oldTable, newCheck.Name); !found || oldCheck != newCheck {
			steps.addChecks = append(steps.addChecks, &AddCheck{Table: newTable.Name, Check: newCheck})
		}
	}

	for _, newKey := range newTable.ForeignKeys {
		if oldKey, found := foreignKeyNamed(oldTable, newKey.Name); !found || !foreignKeysEqual(oldKey, newKey) {
			steps.addForeignKeys = append(steps.addForeignKeys, &AddForeignKey{Table: newTable.Name, ForeignKey: newKey})
		}
	}

	return nil
}

func diffColumns(oldTable, newTable Table) (operations []Operation, warnings []string) {
	var dropped, added []string

	for _, oldColumn := range oldTable.Columns {
		newColumn, kept := newTable.column(oldColumn.Name)
		switch {
		case !kept:
			operations = append(operations, &DropColumn{Table: oldTable.Name, Name: oldColumn.Name})
			dropped = append(dropped, oldColumn.Name)
			warnings = append(warnings, fmt.Sprintf("the column %s.%s is dropped, and its values are lost", oldTable.Name, oldColumn.Name))
		case oldColumn != newColumn:
			operations = append(operations, &AlterColumn{Table: oldTable.Name, Old: oldColumn, New: newColumn})
		}
	}

	for _, newColumn := range newTable.Columns {
		if _, existed := oldTable.column(newColumn.Name); existed {
			continue
		}

		// A UUID or a JSON document has no zero that both databases write the same way, so its default is up to you.
		if !newColumn.Nullable && newColumn.Default == "" && newColumn.Type != UUID && newColumn.Type != JSON {
			// Rows that exist have no value for the new column, so give them the one of the type.
			newColumn.Default = zeroDefault(newColumn)
		}

		operations = append(operations, &AddColumn{Table: oldTable.Name, Column: newColumn})
		added = append(added, newColumn.Name)
	}

	if len(dropped) > 0 && len(added) > 0 {
		warnings = append(warnings, fmt.Sprintf("%s drops %v and adds %v. If a column is renamed, use RenameColumn to keep its values", oldTable.Name, dropped, added))
	}

	return operations, warnings
}

// zeroDefault is the value that rows get when a column that is NOT NULL is added.
func zeroDefault(column Column) string {
	switch column.Type {
	case Bool:
		return "false"
	case SmallInt, Int, BigInt, Float, Double:
		return "0"
	case Time:
		return "'1970-01-01 00:00:00'"
	}

	return "''"
}

func foreignKeyNamed(table Table, name string) (ForeignKey, bool) {
	for _, foreignKey := range table.ForeignKeys {
		if foreignKey.Name == name {
			return foreignKey, true
		}
	}

	return ForeignKey{}, false
}

func checkNamed(table Table, name string) (Check, bool) {
	for _, check := range table.Checks {
		if check.Name == name {
			return check, true
		}
	}

	return Check{}, false
}

func indexNamed(table Table, name string) (Index, bool) {
	for _, index := range table.Indexes {
		if index.Name == name {
			return index, true
		}
	}

	return Index{}, false
}

func foreignKeysEqual(a, b ForeignKey) bool {
	return a.Name == b.Name && slices.Equal(a.Columns, b.Columns) && a.RefTable == b.RefTable && slices.Equal(a.RefColumns, b.RefColumns)
}

func indexesEqual(a, b Index) bool {
	return a.Name == b.Name && slices.Equal(a.Columns, b.Columns) && a.Unique == b.Unique &&
		a.Method == b.Method && slices.Equal(a.Descending, b.Descending) && maps.Equal(a.Operators, b.Operators) &&
		slices.Equal(a.Include, b.Include) && a.Filter == b.Filter && a.NullsNotDistinct == b.NullsNotDistinct
}
