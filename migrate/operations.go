package migrate

// Operation is one step of a migration. The Builder makes them, and a Dialect
// turns them into SQL.
type Operation interface{ operation() }

// CreateTable creates a table.
type CreateTable struct {
	Name       string
	Columns    []Column
	PrimaryKey []string
	// PrimaryKeyName names the constraint. MySQL accepts the name and calls every primary key PRIMARY.
	PrimaryKeyName string
	// ForeignKeys and Checks are written inside CREATE TABLE. A dialect that
	// can't add a constraint to a table later, like SQLite, gets the ones of
	// the same migration here, see ConstraintInliner.
	ForeignKeys []ForeignKey
	Checks      []Check
}

// DropTable drops a table.
type DropTable struct{ Name string }

// RenameTable renames a table.
type RenameTable struct{ From, To string }

// AddColumn adds a column to a table.
type AddColumn struct {
	Table  string
	Column Column
}

// DropColumn drops a column from a table.
type DropColumn struct{ Table, Name string }

// RenameColumn renames a column of a table.
type RenameColumn struct{ Table, From, To string }

// AlterColumn changes a column from Old to New. Both have the same name.
type AlterColumn struct {
	Table    string
	Old, New Column
}

// CreateIndex creates an index.
type CreateIndex struct {
	Table string
	Index Index
}

// DropIndex drops an index.
type DropIndex struct{ Table, Name string }

// AddForeignKey adds a foreign key to a table.
type AddForeignKey struct {
	Table      string
	ForeignKey ForeignKey
}

// DropForeignKey drops a foreign key from a table.
type DropForeignKey struct{ Table, Name string }

// AddCheck adds a CHECK constraint to a table.
type AddCheck struct {
	Table string
	Check Check
}

// DropCheck drops a CHECK constraint from a table.
type DropCheck struct{ Table, Name string }

// Sql runs a statement as it is.
type Sql struct{ Statement string } //nolint:revive // the generated migrations name it Sql

func (*CreateTable) operation()    {}
func (*DropTable) operation()      {}
func (*RenameTable) operation()    {}
func (*AddColumn) operation()      {}
func (*DropColumn) operation()     {}
func (*RenameColumn) operation()   {}
func (*AlterColumn) operation()    {}
func (*CreateIndex) operation()    {}
func (*DropIndex) operation()      {}
func (*AddForeignKey) operation()  {}
func (*DropForeignKey) operation() {}
func (*AddCheck) operation()       {}
func (*DropCheck) operation()      {}
func (*Sql) operation()            {}
