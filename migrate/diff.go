package migrate

import (
	"fmt"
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

	var dropForeignKeys, dropIndexes, dropTables, createTables, changeColumns, createIndexes, addForeignKeys []Operation

	for _, oldTable := range oldSnapshot.Tables {
		newTable, kept := newSnapshot.table(oldTable.Name)
		if !kept {
			for _, foreignKey := range oldTable.ForeignKeys {
				dropForeignKeys = append(dropForeignKeys, &DropForeignKey{Table: oldTable.Name, Name: foreignKey.Name})
			}

			dropTables = append(dropTables, &DropTable{Name: oldTable.Name})
			warnings = append(warnings, fmt.Sprintf("the table %s is dropped, and its rows are lost", oldTable.Name))

			continue
		}

		if !slices.Equal(oldTable.PrimaryKey, newTable.PrimaryKey) {
			return nil, nil, fmt.Errorf("the primary key of %s changes from (%v) to (%v), which needs decisions about the data. Write that migration by hand", oldTable.Name, oldTable.PrimaryKey, newTable.PrimaryKey)
		}

		for _, oldKey := range oldTable.ForeignKeys {
			if newKey, found := foreignKeyNamed(newTable, oldKey.Name); !found || !foreignKeysEqual(oldKey, newKey) {
				dropForeignKeys = append(dropForeignKeys, &DropForeignKey{Table: oldTable.Name, Name: oldKey.Name})
			}
		}

		for _, oldIndex := range oldTable.Indexes {
			if newIndex, found := indexNamed(newTable, oldIndex.Name); !found || !indexesEqual(oldIndex, newIndex) {
				dropIndexes = append(dropIndexes, &DropIndex{Table: oldTable.Name, Name: oldIndex.Name})
			}
		}

		columnOperations, columnWarnings := diffColumns(oldTable, newTable)
		changeColumns = append(changeColumns, columnOperations...)
		warnings = append(warnings, columnWarnings...)

		for _, newIndex := range newTable.Indexes {
			if oldIndex, found := indexNamed(oldTable, newIndex.Name); !found || !indexesEqual(oldIndex, newIndex) {
				createIndexes = append(createIndexes, &CreateIndex{Table: newTable.Name, Index: newIndex})
			}
		}

		for _, newKey := range newTable.ForeignKeys {
			if oldKey, found := foreignKeyNamed(oldTable, newKey.Name); !found || !foreignKeysEqual(oldKey, newKey) {
				addForeignKeys = append(addForeignKeys, &AddForeignKey{Table: newTable.Name, ForeignKey: newKey})
			}
		}
	}

	for _, newTable := range newSnapshot.Tables {
		if _, existed := oldSnapshot.table(newTable.Name); existed {
			continue
		}

		createTables = append(createTables, &CreateTable{Name: newTable.Name, Columns: newTable.Columns, PrimaryKey: newTable.PrimaryKey})
		for _, index := range newTable.Indexes {
			createIndexes = append(createIndexes, &CreateIndex{Table: newTable.Name, Index: index})
		}

		for _, foreignKey := range newTable.ForeignKeys {
			addForeignKeys = append(addForeignKeys, &AddForeignKey{Table: newTable.Name, ForeignKey: foreignKey})
		}
	}

	if len(dropTables) > 0 && len(createTables) > 0 {
		warnings = append(warnings, "a table is dropped and another one is created. If it is a rename, use RenameTable to keep the rows")
	}

	// Constraints go first on the way out and last on the way in, so no
	// statement refers to something that doesn't exist.
	for _, step := range [][]Operation{dropForeignKeys, dropIndexes, dropTables, createTables, changeColumns, createIndexes, addForeignKeys} {
		operations = append(operations, step...)
	}

	return operations, warnings, nil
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

		if !newColumn.Nullable && newColumn.Default == "" {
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
	return a.Name == b.Name && slices.Equal(a.Columns, b.Columns) && a.Unique == b.Unique
}
