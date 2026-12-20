package migrate

// Builder collects the steps of one migration, in order:
//
//	m.CreateTable("authors", func(t *migrate.TableBuilder) {
//		t.Column("code", migrate.Int).Identity()
//		t.Column("name", migrate.String).MaxLength(100)
//		t.PrimaryKey("code")
//	})
//	m.CreateIndex("ix_authors_name", "authors", "name").Unique()
//	m.Sql("UPDATE authors SET name = upper(name)")
//
// Columns are NOT NULL until you call Null.
type Builder struct{ operations []Operation }

// Operations are the steps so far.
func (builder *Builder) Operations() []Operation { return builder.operations }

func (builder *Builder) add(operation Operation) {
	builder.operations = append(builder.operations, operation)
}

// CreateTable adds a table. The function describes its columns.
func (builder *Builder) CreateTable(name string, define func(*TableBuilder)) {
	operation := &CreateTable{Name: name}
	define(&TableBuilder{operation: operation})
	builder.add(operation)
}

// DropTable drops a table.
func (builder *Builder) DropTable(name string) { builder.add(&DropTable{Name: name}) }

// RenameTable renames a table.
func (builder *Builder) RenameTable(from, to string) { builder.add(&RenameTable{From: from, To: to}) }

// AddColumn adds a column. A column that is NOT NULL needs Default if the table has rows.
func (builder *Builder) AddColumn(table, name string, columnType Type) *ColumnBuilder {
	operation := &AddColumn{Table: table, Column: Column{Name: name, Type: columnType}}
	builder.add(operation)

	return &ColumnBuilder{column: &operation.Column}
}

// DropColumn drops a column.
func (builder *Builder) DropColumn(table, name string) {
	builder.add(&DropColumn{Table: table, Name: name})
}

// RenameColumn renames a column.
func (builder *Builder) RenameColumn(table, from, to string) {
	builder.add(&RenameColumn{Table: table, From: from, To: to})
}

// AlterColumn changes a column. Say what it was too, so the other direction of the migration can undo it.
func (builder *Builder) AlterColumn(table string, oldColumn, newColumn Column) {
	builder.add(&AlterColumn{Table: table, Old: oldColumn, New: newColumn})
}

// CreateIndex creates an index on the columns of a table.
func (builder *Builder) CreateIndex(name, table string, columns ...string) *IndexBuilder {
	operation := &CreateIndex{Table: table, Index: Index{Name: name, Columns: columns}}
	builder.add(operation)

	return &IndexBuilder{index: &operation.Index}
}

// DropIndex drops an index.
func (builder *Builder) DropIndex(name, table string) {
	builder.add(&DropIndex{Table: table, Name: name})
}

// AddForeignKey adds a foreign key to a table.
func (builder *Builder) AddForeignKey(name, table string, columns []string, refTable string, refColumns []string) {
	builder.add(&AddForeignKey{Table: table, ForeignKey: ForeignKey{Name: name, Columns: columns, RefTable: refTable, RefColumns: refColumns}})
}

// AddCheck adds a CHECK constraint to a table. The expression is SQL that every
// row has to satisfy. Write a column as {{name}}, so each database gets its own quotes.
func (builder *Builder) AddCheck(name, table, expression string) {
	builder.add(&AddCheck{Table: table, Check: Check{Name: name, Expression: expression}})
}

// DropCheck drops a CHECK constraint.
func (builder *Builder) DropCheck(name, table string) {
	builder.add(&DropCheck{Table: table, Name: name})
}

// DropForeignKey drops a foreign key.
func (builder *Builder) DropForeignKey(name, table string) {
	builder.add(&DropForeignKey{Table: table, Name: name})
}

// Sql runs a statement as it is. It is for what the builder can't say, like
// moving data. It only works on the databases that understand the statement.
func (builder *Builder) Sql(statement string) { builder.add(&Sql{Statement: statement}) } //nolint:revive // the migrations the tests and the generated code write call it Sql

// TableBuilder describes the columns of a new table.
type TableBuilder struct{ operation *CreateTable }

// Column adds a column to the table.
func (table *TableBuilder) Column(name string, columnType Type) *ColumnBuilder {
	table.operation.Columns = append(table.operation.Columns, Column{Name: name, Type: columnType})
	return &ColumnBuilder{column: &table.operation.Columns[len(table.operation.Columns)-1], table: table}
}

// PrimaryKey sets the columns of the primary key.
func (table *TableBuilder) PrimaryKey(columns ...string) { table.operation.PrimaryKey = columns }

// PrimaryKeyName names the primary key constraint. MySQL accepts the name and calls every primary key PRIMARY.
func (table *TableBuilder) PrimaryKeyName(name string) { table.operation.PrimaryKeyName = name }

// ColumnBuilder refines one column.
type ColumnBuilder struct {
	column *Column
	// table is set for the columns of a CreateTable. A later Column call can
	// move the slice, so the builder looks the column up again by name.
	table *TableBuilder
}

func (builder *ColumnBuilder) current() *Column {
	if builder.table != nil {
		for index := range builder.table.operation.Columns {
			if builder.table.operation.Columns[index].Name == builder.column.Name {
				return &builder.table.operation.Columns[index]
			}
		}
	}

	return builder.column
}

// Null lets the column hold NULL.
func (builder *ColumnBuilder) Null() *ColumnBuilder {
	builder.current().Nullable = true
	return builder
}

// Identity makes the database number the rows.
func (builder *ColumnBuilder) Identity() *ColumnBuilder {
	builder.current().Identity = true
	return builder
}

// MaxLength limits the length of a string column.
func (builder *ColumnBuilder) MaxLength(length int) *ColumnBuilder {
	builder.current().MaxLength = length
	return builder
}

// ColumnType replaces the SQL type of the dialect.
func (builder *ColumnBuilder) ColumnType(sqlType string) *ColumnBuilder {
	builder.current().SQLType = sqlType
	return builder
}

// Default sets a SQL expression, like "0" or "'new'" or "now()".
func (builder *ColumnBuilder) Default(expression string) *ColumnBuilder {
	builder.current().Default = expression
	return builder
}

// IndexBuilder refines an index.
type IndexBuilder struct{ index *Index }

// Unique makes the database refuse two rows with the same values in the index.
func (builder *IndexBuilder) Unique() *IndexBuilder {
	builder.index.Unique = true
	return builder
}

// Method says how the database stores the index, like "gin" in Postgres or "fulltext" in MySQL.
func (builder *IndexBuilder) Method(method string) *IndexBuilder {
	builder.index.Method = method
	return builder
}

// Descending sorts the named columns from the highest to the lowest.
func (builder *IndexBuilder) Descending(columns ...string) *IndexBuilder {
	builder.index.Descending = columns
	return builder
}

// Operator gives a column the operator class that Postgres uses, like "gin_trgm_ops".
func (builder *IndexBuilder) Operator(column, operatorClass string) *IndexBuilder {
	if builder.index.Operators == nil {
		builder.index.Operators = map[string]string{}
	}

	builder.index.Operators[column] = operatorClass

	return builder
}

// Include stores the named columns in the index without sorting by them. Postgres only.
func (builder *IndexBuilder) Include(columns ...string) *IndexBuilder {
	builder.index.Include = columns
	return builder
}

// Filter keeps the rows that match the SQL condition in the index. Postgres only.
func (builder *IndexBuilder) Filter(condition string) *IndexBuilder {
	builder.index.Filter = condition
	return builder
}

// NullsNotDistinct makes a unique index treat two NULLs as equal. Postgres 15 and later.
func (builder *IndexBuilder) NullsNotDistinct() *IndexBuilder {
	builder.index.NullsNotDistinct = true
	return builder
}
