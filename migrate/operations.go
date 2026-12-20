package migrate

// Operation is one step of a migration. The Builder makes them, and a Dialect
// turns them into SQL.
type Operation interface{ operation() }

type CreateTable struct {
	Name       string
	Columns    []Column
	PrimaryKey []string
}

type DropTable struct{ Name string }

type RenameTable struct{ From, To string }

type AddColumn struct {
	Table  string
	Column Column
}

type DropColumn struct{ Table, Name string }

type RenameColumn struct{ Table, From, To string }

// AlterColumn changes a column from Old to New. Both have the same name.
type AlterColumn struct {
	Table    string
	Old, New Column
}

type CreateIndex struct {
	Table string
	Index Index
}

type DropIndex struct{ Table, Name string }

type AddForeignKey struct {
	Table      string
	ForeignKey ForeignKey
}

type DropForeignKey struct{ Table, Name string }

// Sql runs a statement as it is.
type Sql struct{ Statement string }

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
func (*Sql) operation()            {}
