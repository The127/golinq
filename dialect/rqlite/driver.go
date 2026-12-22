package rqlite

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/The127/golinq/linq"
)

// DriverName is the name that the driver registers under. The connection string is the address
// of a node, like "http://localhost:4001". A user and password in the address are sent as basic authentication.
const DriverName = "rqlite"

// ErrTransactionsNotSupported is what Begin returns. rqlite can't hold a transaction open
// between two requests. It only runs a batch of statements as one transaction.
var ErrTransactionsNotSupported = errors.New("rqlite doesn't support a transaction that stays open between statements")

func init() {
	sql.Register(DriverName, sqlDriver{})
}

// Error is an error that rqlite reported for a statement. Its message is the one of SQLite, so
// the dialect reads it like the errors of SQLite.
type Error struct {
	Message string
}

func (failure *Error) Error() string { return failure.Message }

type sqlDriver struct{}

func (sqlDriver) Open(address string) (driver.Conn, error) {
	connector, err := NewConnector(address)
	if err != nil {
		return nil, err
	}

	return connector.Connect(context.Background())
}

// Connector connects to one rqlite node over HTTP. Use it with sql.OpenDB if you want to
// choose the http.Client.
type Connector struct {
	endpoint url.URL
	user     *url.Userinfo
	client   *http.Client
}

var _ driver.Connector = (*Connector)(nil)

// NewConnector reads the address of a node, like "http://localhost:4001".
func NewConnector(address string) (*Connector, error) {
	parsed, err := url.Parse(address)
	if err != nil {
		return nil, fmt.Errorf("rqlite: reading the address: %w", err)
	}

	if parsed.Scheme != "http" && parsed.Scheme != "https" || parsed.Host == "" {
		return nil, fmt.Errorf("rqlite: the address %q must look like http://localhost:4001", address)
	}

	user := parsed.User
	parsed.User = nil

	return &Connector{endpoint: *parsed, user: user, client: http.DefaultClient}, nil
}

// WithClient makes the connector use client for its requests.
func (connector *Connector) WithClient(client *http.Client) *Connector {
	copied := *connector
	copied.client = client

	return &copied
}

// Connect returns a connection. It doesn't reach the node yet, because the connection is only an address.
func (connector *Connector) Connect(context.Context) (driver.Conn, error) {
	return &connection{connector: connector}, nil
}

// Driver returns the driver that the connector belongs to.
func (*Connector) Driver() driver.Driver { return sqlDriver{} }

type connection struct {
	connector *Connector
}

var (
	_ driver.ExecerContext      = (*connection)(nil)
	_ driver.QueryerContext     = (*connection)(nil)
	_ driver.ConnBeginTx        = (*connection)(nil)
	_ driver.Pinger             = (*connection)(nil)
	_ driver.NamedValueChecker  = (*connection)(nil)
	_ driver.ConnPrepareContext = (*connection)(nil)
	_ linq.BatchRunner          = (*connection)(nil)
)

func (*connection) Close() error { return nil }

func (conn *connection) Prepare(query string) (driver.Stmt, error) {
	return &statement{conn: conn, query: query}, nil
}

func (conn *connection) PrepareContext(_ context.Context, query string) (driver.Stmt, error) {
	return conn.Prepare(query)
}

func (*connection) Begin() (driver.Tx, error) { return nil, ErrTransactionsNotSupported }

func (*connection) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return nil, ErrTransactionsNotSupported
}

func (conn *connection) Ping(ctx context.Context) error {
	_, err := conn.send(ctx, "SELECT 1")

	return err
}

// CheckNamedValue refuses a blob, because the HTTP interface has no way to send one as a parameter.
// A blob that goes in as JSON would be stored as text.
func (*connection) CheckNamedValue(named *driver.NamedValue) error {
	if _, isBlob := named.Value.([]byte); isBlob {
		return errors.New("rqlite: a []byte can't be sent as a parameter, because the HTTP interface has no blobs")
	}

	value, err := driver.DefaultParameterConverter.ConvertValue(named.Value)
	if err != nil {
		return err
	}

	named.Value = value

	return nil
}

func (conn *connection) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	result, err := conn.send(ctx, query, args...)
	if err != nil {
		return nil, err
	}

	return execResult{lastInsertID: result.LastInsertID, rowsAffected: result.RowsAffected}, nil
}

func (conn *connection) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	result, err := conn.send(ctx, query, args...)
	if err != nil {
		return nil, err
	}

	return &rows{columns: result.Columns, types: result.Types, values: result.Values}, nil
}

// statementResult is one entry of "results" in the answer of rqlite.
type statementResult struct {
	Columns      []string            `json:"columns"`
	Types        []string            `json:"types"`
	Values       [][]json.RawMessage `json:"values"`
	LastInsertID int64               `json:"last_insert_id"`
	RowsAffected int64               `json:"rows_affected"`
	Error        string              `json:"error"`
}

// send runs one statement with the unified endpoint, which answers writes and reads, and RETURNING too.
func (conn *connection) send(ctx context.Context, query string, args ...driver.NamedValue) (statementResult, error) {
	statement, err := statementOf(query, args)
	if err != nil {
		return statementResult{}, err
	}

	results, err := conn.post(ctx, "level=strong", []any{statement})
	if err != nil {
		return statementResult{}, err
	}

	if len(results) != 1 {
		return statementResult{}, fmt.Errorf("rqlite: the node answered %d results for one statement", len(results))
	}

	if results[0].Error != "" {
		return statementResult{}, &Error{Message: results[0].Error}
	}

	return results[0], nil
}

// statementOf is the JSON of a statement with parameters: a list of the text and the values.
func statementOf(query string, args []driver.NamedValue) ([]any, error) {
	statement := make([]any, 0, len(args)+1)
	statement = append(statement, query)

	for _, arg := range args {
		if arg.Name != "" {
			return nil, errors.New("rqlite: named parameters are not supported, use ?")
		}

		statement = append(statement, parameter(arg.Value))
	}

	return statement, nil
}

// RunBatch sends the statements in one request that the node runs as one transaction. If one fails, the
// node undoes the others, and the error says which one it was.
func (conn *connection) RunBatch(ctx context.Context, statements []linq.BatchStatement) ([]linq.BatchResult, error) {
	body := make([]any, len(statements))

	for index, statement := range statements {
		args := make([]driver.NamedValue, len(statement.Arguments))

		for position, argument := range statement.Arguments {
			args[position] = driver.NamedValue{Ordinal: position + 1, Value: argument}

			if err := conn.CheckNamedValue(&args[position]); err != nil {
				return nil, &linq.BatchError{Index: index, Err: err}
			}
		}

		// statementOf only fails for a named parameter, and these arguments have only an ordinal.
		body[index], _ = statementOf(statement.SQL, args)
	}

	results, err := conn.post(ctx, "level=strong&transaction", body)
	if err != nil {
		return nil, err
	}

	for index, result := range results {
		if result.Error != "" {
			return nil, &linq.BatchError{Index: index, Err: &Error{Message: result.Error}}
		}
	}

	if len(results) != len(statements) {
		return nil, fmt.Errorf("rqlite: the node answered %d results for %d statements", len(results), len(statements))
	}

	answers := make([]linq.BatchResult, len(results))

	for index, result := range results {
		answers[index] = linq.BatchResult{Columns: result.Columns, RowsAffected: result.RowsAffected}

		for _, raw := range result.Values {
			row, err := readRow(raw, result.Columns, result.Types)
			if err != nil {
				return nil, err
			}

			answers[index].Rows = append(answers[index].Rows, row)
		}
	}

	return answers, nil
}

// post sends the statements to the unified endpoint and returns the result of each.
func (conn *connection) post(ctx context.Context, rawQuery string, statements []any) ([]statementResult, error) {
	body, err := json.Marshal(statements)
	if err != nil {
		return nil, fmt.Errorf("rqlite: writing the request: %w", err)
	}

	endpoint := conn.connector.endpoint
	endpoint.Path = strings.TrimSuffix(endpoint.Path, "/") + "/db/request"
	endpoint.RawQuery = rawQuery

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("rqlite: making the request: %w", err)
	}

	request.Header.Set("Content-Type", "application/json")

	if user := conn.connector.user; user != nil {
		password, _ := user.Password()
		request.SetBasicAuth(user.Username(), password)
	}

	response, err := conn.connector.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("rqlite: %w", err)
	}

	defer func() { _ = response.Body.Close() }()

	answer, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, fmt.Errorf("rqlite: reading the answer: %w", err)
	}

	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("rqlite: the node answered %s: %s", response.Status, strings.TrimSpace(string(answer)))
	}

	var decoded struct {
		Results []statementResult `json:"results"`
	}

	if err := json.Unmarshal(answer, &decoded); err != nil {
		return nil, fmt.Errorf("rqlite: reading the answer: %w", err)
	}

	return decoded.Results, nil
}

// timeParameterLayout is RFC 3339 in UTC with nine digits of fraction. SQLite compares a time as
// text, and RFC3339Nano drops trailing zeros, so 10:00:00Z would sort after 10:00:00.5Z.
const timeParameterLayout = "2006-01-02T15:04:05.000000000Z"

// parameter writes a time as the text that SQLite functions can read, in UTC.
func parameter(value driver.Value) any {
	if moment, isTime := value.(time.Time); isTime {
		return moment.UTC().Format(timeParameterLayout)
	}

	return value
}

type execResult struct {
	lastInsertID, rowsAffected int64
}

func (result execResult) LastInsertId() (int64, error) { return result.lastInsertID, nil }
func (result execResult) RowsAffected() (int64, error) { return result.rowsAffected, nil }

type statement struct {
	conn  *connection
	query string
}

func (*statement) Close() error  { return nil }
func (*statement) NumInput() int { return -1 }

func (stmt *statement) Exec(args []driver.Value) (driver.Result, error) {
	return stmt.conn.ExecContext(context.Background(), stmt.query, named(args))
}

func (stmt *statement) Query(args []driver.Value) (driver.Rows, error) {
	return stmt.conn.QueryContext(context.Background(), stmt.query, named(args))
}

func named(args []driver.Value) []driver.NamedValue {
	values := make([]driver.NamedValue, len(args))
	for index, arg := range args {
		values[index] = driver.NamedValue{Ordinal: index + 1, Value: arg}
	}

	return values
}

type rows struct {
	columns []string
	types   []string
	values  [][]json.RawMessage
	next    int
}

func (found *rows) Columns() []string { return found.columns }
func (*rows) Close() error            { return nil }

func (found *rows) Next(dest []driver.Value) error {
	if found.next >= len(found.values) {
		return io.EOF
	}

	row, err := readRow(found.values[found.next], found.columns, found.types)
	if err != nil {
		return err
	}

	found.next++

	copy(dest, row)

	return nil
}

// readRow reads the values of a row, with the declared type of each column.
func readRow(raw []json.RawMessage, columns, types []string) ([]driver.Value, error) {
	row := make([]driver.Value, len(raw))

	for index := range raw {
		declared := ""
		if index < len(types) {
			declared = types[index]
		}

		value, err := readValue(raw[index], declared)
		if err != nil {
			// A node that sends more values than columns must not panic here.
			name := strconv.Itoa(index + 1)
			if index < len(columns) {
				name = columns[index]
			}

			return nil, fmt.Errorf("rqlite: reading column %s: %w", name, err)
		}

		row[index] = value
	}

	return row, nil
}

// timeLayouts are the texts that a time column can hold, from what this driver writes to what other tools wrote.
var timeLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02 15:04:05.999999999-07:00",
	"2006-01-02 15:04:05.999999999 -0700 MST",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02",
}

// readValue turns JSON into what database/sql scans. A number without a fraction is an int64, so a
// big integer keeps its digits. The declared type of the column says which text is a time or a blob.
func readValue(raw json.RawMessage, declared string) (driver.Value, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()

	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}

	switch typed := value.(type) {
	case json.Number:
		if integer, err := typed.Int64(); err == nil {
			return integer, nil
		}

		return typed.Float64()
	case string:
		switch strings.ToLower(declared) {
		case "blob":
			return base64.StdEncoding.DecodeString(typed)
		case "datetime", "timestamp", "date":
			for _, layout := range timeLayouts {
				if moment, err := time.Parse(layout, typed); err == nil {
					return moment, nil
				}
			}
		}

		return typed, nil
	default:
		return typed, nil
	}
}
