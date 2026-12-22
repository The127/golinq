// Package rqlite is the linq dialect for rqlite, the distributed database that is SQLite behind an HTTP API.
//
// It writes the SQL of SQLite, so it embeds the dialect of SQLite. Importing the package registers
// a driver, so a connection looks like this:
//
//	conn, err := sql.Open("rqlite", "http://localhost:4001")
//	db := linq.Open(conn, rqlite.Dialect{})
//
// rqlite can't keep a transaction open between two statements, so Begin returns
// ErrTransactionsNotSupported. SaveChanges sends its statements as one batch instead, which rqlite
// runs as one transaction. See linq.BatchDialect.
package rqlite

import (
	"strconv"

	"github.com/The127/golinq/dialect/sqlite"
	"github.com/The127/golinq/linq"
)

// Dialect writes the SQL of rqlite, which is the SQL of SQLite.
type Dialect struct {
	sqlite.Dialect
}

var (
	_ linq.Dialect      = Dialect{}
	_ linq.BatchDialect = Dialect{}
)

// FailWithoutChange makes the batch fail if the statement before changed no row. json() fails on text
// that isn't JSON, and that is a way to make a statement fail on purpose.
func (Dialect) FailWithoutChange() string {
	return "SELECT CASE WHEN changes() = 0 THEN json('no row changed') END"
}

// CreateKeyStore makes a temporary table. It lives in the transaction of the batch, so a failed batch leaves nothing.
func (Dialect) CreateKeyStore() string {
	return "CREATE TEMP TABLE linq_rows (slot INTEGER PRIMARY KEY, row_id INTEGER NOT NULL)"
}

// DropKeyStore drops the temporary table, because it lasts as long as the connection of the node.
func (Dialect) DropKeyStore() string { return "DROP TABLE linq_rows" }

// StoreRow remembers the row id of the INSERT before. The table must have one, so it can't be WITHOUT ROWID.
func (Dialect) StoreRow(slot int) string {
	return "INSERT INTO linq_rows (slot, row_id) VALUES (" + strconv.Itoa(slot) + ", last_insert_rowid())"
}

// StoredColumn reads the column of the row that StoreRow remembered.
func (Dialect) StoredColumn(slot int, quotedTable, quotedColumn string) string {
	return "(SELECT " + quotedColumn + " FROM " + quotedTable + " WHERE rowid = (SELECT row_id FROM linq_rows WHERE slot = " + strconv.Itoa(slot) + "))"
}
