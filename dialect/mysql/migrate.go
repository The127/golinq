package mysql

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/The127/golinq/migrate"
)

var _ migrate.Dialect = Dialect{}

const (
	migrationLockName    = "golinq_migrations"
	migrationLockSeconds = 300
)

func (Dialect) sqlType(column migrate.Column) (string, error) {
	if column.SQLType != "" {
		return column.SQLType, nil
	}

	switch column.Type {
	case migrate.Bool:
		return "boolean", nil
	case migrate.SmallInt:
		return "smallint", nil
	case migrate.Int:
		return "int", nil
	case migrate.BigInt:
		return "bigint", nil
	case migrate.Float:
		return "float", nil
	case migrate.Double:
		return "double", nil
	case migrate.String:
		switch {
		case column.MaxLength > 16383:
			return "longtext", nil
		case column.MaxLength > 0:
			return fmt.Sprintf("varchar(%d)", column.MaxLength), nil
		}

		return "varchar(255)", nil
	case migrate.Bytes:
		return "longblob", nil
	case migrate.UUID:
		return "binary(16)", nil
	case migrate.JSON:
		return "json", nil
	case migrate.Time:
		return "datetime(6)", nil
	}

	return "", fmt.Errorf("the type %q is not known", column.Type)
}

// ColumnDefinition writes what follows the name of the column in CREATE TABLE and ADD COLUMN.
func (dialect Dialect) ColumnDefinition(column migrate.Column) (string, error) {
	definition, err := dialect.sqlType(column)
	if err != nil {
		return "", err
	}

	if column.Nullable {
		definition += " NULL"
	} else {
		definition += " NOT NULL"
	}

	if column.Identity {
		if column.Default != "" {
			return "", fmt.Errorf("an identity column can't have a default")
		}

		definition += " AUTO_INCREMENT"
	}

	if column.Default != "" {
		definition += " DEFAULT " + column.Default
	}

	return definition, nil
}

// AlterColumn is one statement, because MySQL changes a column by writing it again.
func (dialect Dialect) AlterColumn(table string, _, newColumn migrate.Column) ([]string, error) {
	definition, err := dialect.ColumnDefinition(newColumn)
	if err != nil {
		return nil, err
	}

	return []string{"ALTER TABLE " + dialect.QuoteIdentifier(table) + " MODIFY COLUMN " + dialect.QuoteIdentifier(newColumn.Name) + " " + definition}, nil
}

// DropCheck writes the statement that drops a CHECK constraint. MySQL has had them since 8.0.16.
func (dialect Dialect) DropCheck(table, name string) string {
	return "ALTER TABLE " + dialect.QuoteIdentifier(table) + " DROP CHECK " + dialect.QuoteIdentifier(name)
}

// DropForeignKey writes the statement that drops a foreign key.
func (dialect Dialect) DropForeignKey(table, name string) string {
	return "ALTER TABLE " + dialect.QuoteIdentifier(table) + " DROP FOREIGN KEY " + dialect.QuoteIdentifier(name)
}

// CreateIndex writes CREATE INDEX with what MySQL can do: FULLTEXT, SPATIAL, BTREE, HASH and DESC. It refuses
// operator classes, INCLUDE, NULLS NOT DISTINCT and a filter, because MySQL has none of them.
func (dialect Dialect) CreateIndex(table string, index migrate.Index) (string, error) {
	switch {
	case len(index.Operators) > 0:
		return "", fmt.Errorf("index %s: MySQL has no operator classes", index.Name)
	case len(index.Include) > 0:
		return "", fmt.Errorf("index %s: MySQL can't include columns in an index", index.Name)
	case index.Filter != "":
		return "", fmt.Errorf("index %s: MySQL has no partial indexes", index.Name)
	case index.NullsNotDistinct:
		return "", fmt.Errorf("index %s: MySQL has no NULLS NOT DISTINCT", index.Name)
	}

	kind, using := "", ""

	switch strings.ToLower(index.Method) {
	case "":
	case "fulltext":
		kind = "FULLTEXT "
	case "spatial":
		kind = "SPATIAL "
	case "btree", "hash":
		using = " USING " + strings.ToUpper(index.Method)
	default:
		return "", fmt.Errorf("index %s: MySQL has no index method %q. It has fulltext, spatial, btree and hash", index.Name, index.Method)
	}

	if index.Unique {
		if kind != "" {
			return "", fmt.Errorf("index %s: a %sindex can't be unique", index.Name, strings.ToLower(kind))
		}

		kind = "UNIQUE "
	}

	columns := make([]string, len(index.Columns))

	for position, column := range index.Columns {
		columns[position] = dialect.QuoteIdentifier(column)
		if slices.Contains(index.Descending, column) {
			columns[position] += " DESC"
		}
	}

	return "CREATE " + kind + "INDEX " + dialect.QuoteIdentifier(index.Name) + using + " ON " + dialect.QuoteIdentifier(table) + " (" + strings.Join(columns, ", ") + ")", nil
}

// DropIndex writes the statement that drops an index. MySQL needs the table too.
func (dialect Dialect) DropIndex(table, name string) string {
	return "DROP INDEX " + dialect.QuoteIdentifier(name) + " ON " + dialect.QuoteIdentifier(table)
}

// TransactionalDDL is false, because MySQL commits after every schema change.
func (Dialect) TransactionalDDL() bool { return false }

// Lock takes a named lock that keeps other migrators out. The function it returns releases the lock.
func (Dialect) Lock(ctx context.Context, conn *sql.Conn) (func(context.Context) error, error) {
	var got sql.NullInt64
	if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK(?, ?)", migrationLockName, migrationLockSeconds).Scan(&got); err != nil {
		return nil, err
	}

	if !got.Valid || got.Int64 != 1 {
		return nil, fmt.Errorf("another process held the lock for more than %d seconds", migrationLockSeconds)
	}

	return func(ctx context.Context) error {
		var released sql.NullInt64
		return conn.QueryRowContext(ctx, "SELECT RELEASE_LOCK(?)", migrationLockName).Scan(&released)
	}, nil
}
