package linq

import (
	"errors"
	"slices"
	"strings"
	"unicode"
)

// NamingStrategy chooses the name of a table and of a column when nothing
// names them: no TableName method, no `db` tag, no HasColumn. Pass one to Open
// with WithNamingStrategy. The names of the indexes and the foreign keys that
// migrations make follow from the table and column names.
//
// Queries and migrations use the same names, so change the strategy before
// the first query and before the first migration. A new strategy renames every
// table and column, and the next migration drops and creates them.
type NamingStrategy interface {
	// TableName is the table of a struct, from the name of its type, like "OrderLine".
	TableName(typeName string) string
	// ColumnName is the column of a field, from its name, like "CreatedAt".
	ColumnName(fieldName string) string
}

// ConstraintNamer is what a NamingStrategy can also implement, to choose the
// names of the constraints and indexes that migrations make when the model
// doesn't name them. Without it, golinq names them like Naming{} does.
type ConstraintNamer interface {
	// PrimaryKeyName is the name of the primary key of a table. Return "" to let the database name it.
	PrimaryKeyName(table string) string
	// ForeignKeyName is the name of a foreign key from columns of a table to a table.
	ForeignKeyName(table string, columns []string, referencedTable string) string
	// IndexName is the name of an index on columns of a table.
	IndexName(table string, columns []string) string
}

// AlternateKeyNamer is a ConstraintNamer that also names alternate keys. Without
// it, an alternate key is named like an index.
type AlternateKeyNamer interface {
	// AlternateKeyName is the name of the unique key on columns of a table.
	AlternateKeyName(table string, columns []string) string
}

// Case is how Naming writes the words of a name.
type Case int

// The cases. A name like "OrderLine" becomes:
const (
	// SnakeCase writes order_line.
	SnakeCase Case = iota
	// PascalCase writes OrderLine, also for a type that Go doesn't export.
	PascalCase
	// CamelCase writes orderLine.
	CamelCase
	// LowerCase writes orderline.
	LowerCase
	// UpperSnakeCase writes ORDER_LINE.
	UpperSnakeCase
)

// Naming is the NamingStrategy that fits most databases. The zero value is the
// default of golinq: snake_case, and a table is the plural of the type name,
// like order_lines. Every database quotes the names golinq writes, so a name
// that isn't lower case is a name you have to quote in your own SQL, too.
type Naming struct {
	// Case is how the words of a name are written.
	Case Case
	// Singular leaves out the "s" that makes a table name plural.
	Singular bool
	// TablePrefix goes in front of every table name, like "app_".
	TablePrefix string
	// NamePrimaryKeys gives primary keys a name, like pk_order_lines. The
	// database names them itself otherwise, like order_lines_pkey in Postgres.
	NamePrimaryKeys bool
}

// PrimaryKeyName implements ConstraintNamer.
func (naming Naming) PrimaryKeyName(table string) string {
	if !naming.NamePrimaryKeys {
		return ""
	}

	return constraintName(naming.prefix("pk"), table, nil)
}

// ForeignKeyName implements ConstraintNamer. It is fk_table_column_referenced, like fk_books_written_by_authors.
func (naming Naming) ForeignKeyName(table string, columns []string, referencedTable string) string {
	return constraintName(naming.prefix("fk"), table, append(slices.Clone(columns), referencedTable))
}

// IndexName implements ConstraintNamer. It is ix_table_columns, like ix_books_written_by.
func (naming Naming) IndexName(table string, columns []string) string {
	return constraintName(naming.prefix("ix"), table, columns)
}

// AlternateKeyName implements AlternateKeyNamer. It is ak_table_columns, like ak_users_email.
func (naming Naming) AlternateKeyName(table string, columns []string) string {
	return constraintName(naming.prefix("ak"), table, columns)
}

// prefix is in capitals if the names of the tables are, like PK_OrderLine.
func (naming Naming) prefix(prefix string) string {
	if naming.Case == PascalCase || naming.Case == UpperSnakeCase {
		return strings.ToUpper(prefix)
	}

	return prefix
}

// TableName implements NamingStrategy.
func (naming Naming) TableName(typeName string) string {
	if !naming.Singular {
		typeName += "s"
	}

	return naming.TablePrefix + naming.Case.write(typeName)
}

// ColumnName implements NamingStrategy.
func (naming Naming) ColumnName(fieldName string) string {
	return naming.Case.write(fieldName)
}

func (naming Case) write(name string) string {
	switch naming {
	case PascalCase:
		return strings.ToUpper(name[:1]) + name[1:]
	case CamelCase:
		runes := []rune(name)
		// A name that starts with an acronym, like "IDCode", keeps the words together: iDCode would be odd.
		upperRun := 0
		for upperRun < len(runes) && unicode.IsUpper(runes[upperRun]) {
			upperRun++
		}

		if upperRun > 1 && upperRun < len(runes) {
			upperRun--
		}

		return strings.ToLower(string(runes[:upperRun])) + string(runes[upperRun:])
	case LowerCase:
		return strings.ToLower(name)
	case UpperSnakeCase:
		return strings.ToUpper(snakeCase(name))
	default:
		return snakeCase(name)
	}
}

// Option changes how Open sets up a DB.
type Option func(*DB)

// WithFunction teaches the DB the SQL of a function of a package that has
// GolinqSQLFunctions, like a function of your own that wraps a function of
// your database:
//
//	linq.Open(conn, dialect, linq.WithFunction("myfuncs", "Soundex", func(arguments []string) string {
//		return "SOUNDEX(" + arguments[0] + ")"
//	}))
//
// The arguments are SQL that is rendered already, with the values as query
// arguments. A function that the DB knows wins over the one of the dialect.
func WithFunction(pkg, name string, render func(arguments []string) string) Option {
	return func(db *DB) {
		if db.functions == nil {
			db.functions = map[string]func(arguments []string) string{}
		}

		db.functions[pkg+"."+name] = render
	}
}

// WithNamingStrategy sets how tables and columns are named. The default is Naming{}.
func WithNamingStrategy(strategy NamingStrategy) Option {
	return func(db *DB) {
		// A new DB has mapped nothing yet, so this can't fail.
		_ = db.UseNamingStrategy(strategy)
	}
}

// UseNamingStrategy sets how tables and columns are named, like WithNamingStrategy.
// Use it where you can't pass an option to Open, like in ConfigureModel, which the
// golinq command calls on a DB of its own. Call it first, because it returns an
// error once a struct has been mapped.
func (db *DB) UseNamingStrategy(strategy NamingStrategy) error {
	db.mapping.mu.Lock()
	defer db.mapping.mu.Unlock()

	if len(db.mapping.entities) > 0 {
		return errors.New("linq: the naming strategy has to be set before the first struct is mapped. Call it before anything else")
	}

	db.mapping.naming = strategy

	return nil
}
