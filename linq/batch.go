package linq

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
)

// BatchStatement is one statement of a batch.
type BatchStatement struct {
	SQL       string
	Arguments []any
}

// BatchResult is what the database answered to one statement of a batch.
type BatchResult struct {
	// Columns and Rows are the rows that the statement returned, like the ones of RETURNING.
	Columns []string
	Rows    [][]driver.Value
	// RowsAffected is how many rows an INSERT, UPDATE or DELETE changed.
	RowsAffected int64
}

// BatchRunner is a connection of a driver that runs statements as one transaction, all or none.
// SaveChanges uses it on a database whose dialect is a BatchDialect.
type BatchRunner interface {
	// RunBatch sends the statements together and returns one result for each. If a statement fails,
	// nothing is written, and the error is a *BatchError.
	RunBatch(ctx context.Context, statements []BatchStatement) ([]BatchResult, error)
}

// BatchError says which statement of a batch failed.
type BatchError struct {
	// Index is the position of the statement in the batch, from 0.
	Index int
	Err   error
}

func (failure *BatchError) Error() string { return failure.Err.Error() }
func (failure *BatchError) Unwrap() error { return failure.Err }

// BatchDialect is a dialect for a database that can't keep a transaction open between two
// statements, but runs a batch of them as one. SaveChanges then builds the whole batch and sends
// it at once, so the database can't tell it a generated key before the batch is over. A child that
// needs the key of a parent from the same batch looks the parent up in the batch, with the
// methods below. The methods write SQL, and the Index of a BatchError says which statement failed.
type BatchDialect interface {
	// FailWithoutChange is a statement that fails if the statement before it changed no row.
	FailWithoutChange() string
	// CreateKeyStore is a statement that makes a place for the rows that children look up. DropKeyStore removes it.
	CreateKeyStore() string
	DropKeyStore() string
	// StoreRow is a statement that remembers the row that the INSERT before it wrote, under the slot.
	StoreRow(slot int) string
	// StoredColumn is an expression that reads a column of the row that is stored under the slot.
	StoredColumn(slot int, quotedTable, quotedColumn string) string
}

// runBatch sends the statements on one connection of the pool, so the driver gets all of them.
func (db *DB) runBatch(ctx context.Context, statements []BatchStatement) ([]BatchResult, error) {
	conn, err := db.conn.Conn(ctx)
	if err != nil {
		return nil, err
	}

	defer func() { _ = conn.Close() }()

	var results []BatchResult

	err = conn.Raw(func(driverConn any) error {
		runner, canRun := driverConn.(BatchRunner)
		if !canRun {
			return errors.New("linq: the driver of this database can't run a batch of statements")
		}

		var runErr error

		results, runErr = runner.RunBatch(ctx, statements)

		return runErr
	})

	return results, err
}

// errReadInBatch is what a read returns while SaveChanges builds a batch.
var errReadInBatch = errors.New("linq: this database can't read while SaveChanges runs, because it sends its statements together after the interceptors are done")

// queuedExecutor is the Tx that a SavedInterceptor gets on a BatchDialect. A statement that it
// runs joins the batch of SaveChanges. It can't read, because nothing has run yet.
type queuedExecutor struct {
	plan *batchPlan
}

var _ Executor = queuedExecutor{}

func (queue queuedExecutor) ExecContext(_ context.Context, query string, args ...any) (sql.Result, error) {
	queue.plan.add(query, argumentsFor(queue.plan.session.db.dialect, args))

	return queuedResult{}, nil
}

func (queuedExecutor) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	return nil, errReadInBatch
}

// QueryRowContext has to return a *sql.Row, which only database/sql can make, so a database that
// always fails makes the one that carries the error.
func (queuedExecutor) QueryRowContext(ctx context.Context, _ string, _ ...any) *sql.Row {
	database := sql.OpenDB(rowsOf(nil, errReadInBatch))
	defer func() { _ = database.Close() }()

	return database.QueryRowContext(ctx, "")
}

// queuedResult doesn't know its numbers, because the statement hasn't run.
type queuedResult struct{}

func (queuedResult) LastInsertId() (int64, error) {
	return 0, errors.New("linq: the statement runs when SaveChanges sends its batch")
}

func (queuedResult) RowsAffected() (int64, error) {
	return 0, errors.New("linq: the statement runs when SaveChanges sends its batch")
}

// scanBatchRow reads the first row of a result into destinations like Row.Scan does, so the
// destinations of a Session read the answer of a batch the way they read the answer of a driver.
func scanBatchRow(result BatchResult, destinations ...any) error {
	var rows [][]driver.Value
	if len(result.Rows) > 0 {
		rows = result.Rows[:1]
	}

	database := sql.OpenDB(rowsOf(result.Columns, nil, rows...))
	defer func() { _ = database.Close() }()

	return database.QueryRow("").Scan(destinations...)
}

// rowsOf is a database/sql connector whose only answer is these rows, or the error. It lets Scan do the converting.
func rowsOf(columns []string, err error, rows ...[]driver.Value) driver.Connector {
	return cannedConnector{columns: columns, rows: rows, err: err}
}

// cannedConnector has no statements. database/sql needs only Connect, and a connection that answers a
// query and closes, so the rest of the connection stays nil.
type cannedConnector struct {
	columns []string
	rows    [][]driver.Value
	err     error
}

func (canned cannedConnector) Connect(context.Context) (driver.Conn, error) {
	return cannedConn{cannedConnector: canned}, nil
}

// Driver is nil, because no driver opens these connections.
func (cannedConnector) Driver() driver.Driver { return nil }

type cannedConn struct {
	driver.Conn
	cannedConnector
}

func (cannedConn) Close() error { return nil }

func (canned cannedConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	if canned.err != nil {
		return nil, canned.err
	}

	return &cannedRows{columns: canned.columns, rows: canned.rows}, nil
}

type cannedRows struct {
	columns []string
	rows    [][]driver.Value
	next    int
}

func (canned *cannedRows) Columns() []string { return canned.columns }
func (*cannedRows) Close() error             { return nil }

func (canned *cannedRows) Next(dest []driver.Value) error {
	if canned.next >= len(canned.rows) {
		return io.EOF
	}

	copy(dest, canned.rows[canned.next])
	canned.next++

	return nil
}
