// Package migrate builds and applies database migrations.
//
// A migration is a Go function that describes a change of the schema with a
// Builder, like EF Core's MigrationBuilder. The golinq command writes them for
// you by comparing your model with the snapshot of the last migration, and you
// can edit them or write your own. They use logical column types, so one
// migration runs on every database that has a Dialect.
package migrate

import (
	"encoding/json"
	"slices"
)

// Type is a column type that every dialect can map to SQL.
type Type string

// The column types.
const (
	Bool     Type = "bool"
	SmallInt Type = "smallint"
	Int      Type = "int"
	BigInt   Type = "bigint"
	Float    Type = "float"
	Double   Type = "double"
	// String is text. It has no length limit in Postgres and 255 characters in
	// MySQL, unless the column sets MaxLength.
	String Type = "string"
	Bytes  Type = "bytes"
	// UUID is a 128-bit identifier. It is a uuid in Postgres and a binary(16) in MySQL.
	UUID Type = "uuid"
	// JSON is a JSON document. It is jsonb in Postgres and json in MySQL.
	JSON Type = "json"
	// Time is a moment, with a time zone where the database has one.
	Time Type = "time"
)

// Column describes one column of a table.
type Column struct {
	Name     string `json:"name"`
	Type     Type   `json:"type"`
	Nullable bool   `json:"nullable,omitempty"`
	// MaxLength limits a String. Zero means the default of the dialect.
	MaxLength int `json:"maxLength,omitempty"`
	// Identity makes the database give a new number to every row.
	Identity bool `json:"identity,omitempty"`
	// SQLType replaces the type of the dialect with the SQL you write. It ties
	// the migration to the databases that know the type.
	SQLType string `json:"sqlType,omitempty"`
	// Default is a SQL expression for the value of rows that don't set the column.
	Default string `json:"default,omitempty"`
}

// Index is an index of a table.
//
// The fields after Unique are for what only some databases can do. A dialect
// that can't write one of them refuses the index with an error.
type Index struct {
	Name    string   `json:"name"`
	Columns []string `json:"columns"`
	Unique  bool     `json:"unique,omitempty"`
	// Method is how the database stores the index, like "gin" or "hash" in
	// Postgres, and "fulltext", "spatial", "btree" or "hash" in MySQL.
	Method string `json:"method,omitempty"`
	// Descending names the columns that are sorted from the highest to the lowest.
	Descending []string `json:"descending,omitempty"`
	// Operators gives a column the operator class that Postgres should use, like "gin_trgm_ops".
	Operators map[string]string `json:"operators,omitempty"`
	// Include names columns that the index stores without sorting by them.
	Include []string `json:"include,omitempty"`
	// Filter is a SQL condition, so the index only has the rows that match it.
	Filter string `json:"filter,omitempty"`
	// NullsNotDistinct makes a unique index treat two NULLs as equal.
	NullsNotDistinct bool `json:"nullsNotDistinct,omitempty"`
}

// Check is a CHECK constraint of a table. Expression is SQL that every row has
// to satisfy. It writes a column as {{name}}, and the dialect puts in the
// quotes of its database, so the same migration runs on every database. A name
// without the braces works too, where it needs no quotes.
type Check struct {
	Name       string `json:"name"`
	Expression string `json:"expression"`
}

// ForeignKey is a foreign key constraint of a table.
type ForeignKey struct {
	Name       string   `json:"name"`
	Columns    []string `json:"columns"`
	RefTable   string   `json:"refTable"`
	RefColumns []string `json:"refColumns"`
}

// Table is a table with everything that belongs to it.
type Table struct {
	Name       string   `json:"name"`
	Columns    []Column `json:"columns"`
	PrimaryKey []string `json:"primaryKey,omitempty"`
	// PrimaryKeyName is the name of the primary key constraint. Without one, the database names it.
	PrimaryKeyName string       `json:"primaryKeyName,omitempty"`
	Indexes        []Index      `json:"indexes,omitempty"`
	ForeignKeys    []ForeignKey `json:"foreignKeys,omitempty"`
	Checks         []Check      `json:"checks,omitempty"`
}

// Snapshot is the schema that a model describes, or that migrations lead to.
type Snapshot struct {
	Tables []Table `json:"tables"`
}

// Normalize sorts the tables and what they hold by name, so equal schemas
// write equal files.
func (snapshot *Snapshot) Normalize() {
	slices.SortFunc(snapshot.Tables, func(a, b Table) int { return compareNames(a.Name, b.Name) })

	for tableIndex := range snapshot.Tables {
		table := &snapshot.Tables[tableIndex]
		slices.SortFunc(table.Indexes, func(a, b Index) int { return compareNames(a.Name, b.Name) })
		slices.SortFunc(table.ForeignKeys, func(a, b ForeignKey) int { return compareNames(a.Name, b.Name) })
		slices.SortFunc(table.Checks, func(a, b Check) int { return compareNames(a.Name, b.Name) })
	}
}

func compareNames(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}

	return 0
}

// Marshal writes the snapshot as indented JSON that ends with a line break.
func (snapshot Snapshot) Marshal() ([]byte, error) {
	snapshot.Normalize()
	encoded, err := json.MarshalIndent(snapshot, "", "  ")

	return append(encoded, '\n'), err
}

// ParseSnapshot reads what Marshal wrote.
func ParseSnapshot(encoded []byte) (Snapshot, error) {
	var snapshot Snapshot

	err := json.Unmarshal(encoded, &snapshot)

	return snapshot, err
}

func (snapshot Snapshot) table(name string) (Table, bool) {
	for _, table := range snapshot.Tables {
		if table.Name == name {
			return table, true
		}
	}

	return Table{}, false
}

func (table Table) column(name string) (Column, bool) {
	for _, column := range table.Columns {
		if column.Name == name {
			return column, true
		}
	}

	return Column{}, false
}
