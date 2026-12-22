package rqlite_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/The127/golinq/dialect/rqlite"
	"github.com/The127/golinq/linq"
)

// node is a fake rqlite node that answers every request with the same body and remembers the last request.
type node struct {
	status  int
	answer  string
	request *http.Request
	body    []any
}

func startNode(t *testing.T, answer string) (*node, *sql.DB) {
	t.Helper()

	fake := &node{status: http.StatusOK, answer: answer}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.request = r

		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &fake.body)

		w.WriteHeader(fake.status)
		_, _ = io.WriteString(w, fake.answer)
	}))
	t.Cleanup(server.Close)

	conn, err := sql.Open(rqlite.DriverName, server.URL)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = conn.Close() })

	return fake, conn
}

func TestQueryReadsEveryTypeOfValue(t *testing.T) {
	// arrange
	_, conn := startNode(t, `{"results":[{
		"columns":["id","big","price","name","active","at","day","data","other","missing"],
		"types":["integer","integer","real","text","boolean","DATETIME","date","blob","","text"],
		"values":[[1, 9007199254740993, 1.5, "ann", true, "2024-03-15T13:45:30Z", "2024-03-15", "aGk=", 7, null]]}]}`)

	var (
		id, big        int64
		price          float64
		name           string
		active         bool
		at, day        time.Time
		data           []byte
		other, missing any
	)

	// act
	err := conn.QueryRow(`SELECT 1`).Scan(&id, &big, &price, &name, &active, &at, &day, &data, &other, &missing)

	// assert
	if err != nil {
		t.Fatal(err)
	}

	wantTime := time.Date(2024, 3, 15, 13, 45, 30, 0, time.UTC)

	if id != 1 || big != 9007199254740993 || price != 1.5 || name != "ann" || !active || !at.Equal(wantTime) || !day.Equal(wantTime.Truncate(24*time.Hour)) ||
		string(data) != "hi" || other != int64(7) || missing != nil {
		t.Errorf("got %d %d %v %q %v %v %v %q %v %v", id, big, price, name, active, at, day, data, other, missing)
	}
}

func TestQueryReadsTheTextsOfATime(t *testing.T) {
	texts := map[string]time.Time{
		"2024-03-15 13:45:30.5-07:00":              time.Date(2024, 3, 15, 20, 45, 30, 500000000, time.UTC),
		"2024-03-15 13:45:30 +0000 UTC":            time.Date(2024, 3, 15, 13, 45, 30, 0, time.UTC),
		"2024-03-15 13:45:30.123456789":            time.Date(2024, 3, 15, 13, 45, 30, 123456789, time.UTC),
		"2024-03-15T13:45:30.123456789+01:00":      time.Date(2024, 3, 15, 12, 45, 30, 123456789, time.UTC),
		"2024-03-15 13:45:30.123456789 +0100 CEST": time.Date(2024, 3, 15, 12, 45, 30, 123456789, time.UTC),
	}

	for text, want := range texts {
		t.Run(text, func(t *testing.T) {
			// arrange
			_, conn := startNode(t, `{"results":[{"columns":["at"],"types":["datetime"],"values":[["`+text+`"]]}]}`)

			// act
			var got time.Time

			err := conn.QueryRow(`SELECT at`).Scan(&got)

			// assert
			if err != nil || !got.Equal(want) {
				t.Errorf("got %v and %v, want %v", got, err, want)
			}
		})
	}
}

func TestQueryKeepsATimeThatItCantReadAsText(t *testing.T) {
	// arrange
	_, conn := startNode(t, `{"results":[{"columns":["at"],"types":["datetime"],"values":[["soon"]]}]}`)

	// act
	var got string

	err := conn.QueryRow(`SELECT at`).Scan(&got)

	// assert
	if err != nil || got != "soon" {
		t.Errorf("got %q and %v, want soon", got, err)
	}
}

func TestQueryReadsAFractionAsFloat(t *testing.T) {
	// arrange
	_, conn := startNode(t, `{"results":[{"columns":["x"],"values":[[1.25]]}]}`)

	// act
	var got any

	err := conn.QueryRow(`SELECT 1.25`).Scan(&got)

	// assert
	if err != nil || got != 1.25 {
		t.Errorf("got %v and %v, want 1.25", got, err)
	}
}

func TestQueryReturnsNoRowsForAnEmptyResult(t *testing.T) {
	// arrange
	_, conn := startNode(t, `{"results":[{"columns":["id"],"types":["integer"]}]}`)

	// act
	err := conn.QueryRow(`SELECT id FROM t`).Scan(new(int))

	// assert
	if !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("got %v, want sql.ErrNoRows", err)
	}
}

func TestQueryFailsOnAValueThatItCantRead(t *testing.T) {
	tests := map[string]string{
		"not base64": `{"results":[{"columns":["data"],"types":["blob"],"values":[["***"]]}]}`,
		"not json":   `{"results":[{"columns":["data"],"types":["text"],"values":[[nope]]}]}`,
	}

	for name, answer := range tests {
		t.Run(name, func(t *testing.T) {
			// arrange
			fake, conn := startNode(t, "")
			fake.answer = answer

			// act
			rows, err := conn.Query(`SELECT data`)
			if err == nil {
				defer rows.Close()

				for rows.Next() {
				}

				err = rows.Err()
			}

			// assert
			if err == nil {
				t.Error("want an error")
			}
		})
	}
}

func TestExecReturnsTheCounts(t *testing.T) {
	// arrange
	fake, conn := startNode(t, `{"results":[{"last_insert_id":7,"rows_affected":2}]}`)

	// act
	result, err := conn.Exec(`UPDATE t SET a = ?`, 1)

	// assert
	if err != nil {
		t.Fatal(err)
	}

	lastID, _ := result.LastInsertId()
	affected, _ := result.RowsAffected()

	if lastID != 7 || affected != 2 {
		t.Errorf("got %d and %d, want 7 and 2", lastID, affected)
	}

	if fake.request.URL.Path != "/db/request" || fake.request.URL.Query().Get("level") != "strong" || fake.request.Header.Get("Content-Type") != "application/json" {
		t.Errorf("got %s?%s, want /db/request?level=strong", fake.request.URL.Path, fake.request.URL.RawQuery)
	}
}

func TestParametersAreSentInOrderAndATimeInUTC(t *testing.T) {
	// arrange
	fake, conn := startNode(t, `{"results":[{}]}`)
	zone := time.FixedZone("plus two", 2*60*60)

	// act
	_, err := conn.Exec(`INSERT INTO t VALUES (?, ?, ?, ?, ?)`, 1, "a", true, nil, time.Date(2024, 3, 15, 13, 45, 30, 0, zone))

	// assert
	if err != nil {
		t.Fatal(err)
	}

	want := `[["INSERT INTO t VALUES (?, ?, ?, ?, ?)",1,"a",true,null,"2024-03-15T11:45:30.000000000Z"]]`

	got, _ := json.Marshal(fake.body)
	if string(got) != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestAPreparedStatementRunsOnTheNode(t *testing.T) {
	// arrange
	fake, conn := startNode(t, `{"results":[{"columns":["id"],"types":["integer"],"values":[[3]]}]}`)

	prepared, err := conn.Prepare(`SELECT id FROM t WHERE a = ?`)
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.Close()

	// act
	var id int

	queryErr := prepared.QueryRow(5).Scan(&id)
	_, execErr := prepared.Exec(5)

	// assert
	if queryErr != nil || execErr != nil || id != 3 {
		t.Errorf("got %d, %v and %v, want 3", id, queryErr, execErr)
	}

	if got, _ := json.Marshal(fake.body); string(got) != `[["SELECT id FROM t WHERE a = ?",5]]` {
		t.Errorf("got %s", got)
	}
}

func TestRefusesWhatItCantSend(t *testing.T) {
	tests := map[string]struct {
		query string
		arg   any
	}{
		"blob":            {`INSERT INTO t VALUES (?)`, []byte("hi")},
		"named parameter": {`INSERT INTO t VALUES (@a)`, sql.Named("a", 1)},
		"unknown type":    {`INSERT INTO t VALUES (?)`, struct{}{}},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			// arrange
			fake, conn := startNode(t, `{"results":[{}]}`)

			// act
			_, err := conn.Exec(test.query, test.arg)

			// assert
			if err == nil || fake.request != nil {
				t.Errorf("got %v and a request %v, want an error and no request", err, fake.request)
			}
		})
	}
}

func TestAnErrorOfTheNodeKeepsTheMessageOfSQLite(t *testing.T) {
	// arrange
	_, conn := startNode(t, `{"results":[{"error":"UNIQUE constraint failed: t.v"}]}`)

	// act
	_, execErr := conn.Exec(`INSERT INTO t VALUES (1)`)
	_, queryErr := conn.Query(`INSERT INTO t VALUES (1) RETURNING id`)

	// assert
	for _, err := range []error{execErr, queryErr} {
		var failure *rqlite.Error
		if !errors.As(err, &failure) || failure.Message != "UNIQUE constraint failed: t.v" || err.Error() != failure.Message {
			t.Errorf("got %v, want the message of the node", err)
		}
	}
}

func TestAnAnswerThatIsNotUsableIsAnError(t *testing.T) {
	tests := map[string]struct {
		status int
		answer string
	}{
		"status":         {http.StatusServiceUnavailable, "no leader"},
		"not json":       {http.StatusOK, "<html>"},
		"two results":    {http.StatusOK, `{"results":[{},{}]}`},
		"missing result": {http.StatusOK, `{"results":[]}`},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			// arrange
			fake, conn := startNode(t, test.answer)
			fake.status = test.status

			// act
			_, err := conn.Exec(`SELECT 1`)

			// assert
			if err == nil {
				t.Error("want an error")
			}
		})
	}
}

func TestStatusErrorSaysWhatTheNodeAnswered(t *testing.T) {
	// arrange
	fake, conn := startNode(t, "no leader\n")
	fake.status = http.StatusServiceUnavailable

	// act
	_, err := conn.Exec(`SELECT 1`)

	// assert
	if err == nil || !strings.Contains(err.Error(), "503") || !strings.Contains(err.Error(), "no leader") {
		t.Errorf("got %v, want the status and the answer", err)
	}
}

func TestAPathAndALoginInTheAddressAreUsed(t *testing.T) {
	// arrange
	fake, _ := startNode(t, `{"results":[{}]}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.request = r
		_, _ = io.WriteString(w, `{"results":[{}]}`)
	}))
	t.Cleanup(server.Close)

	connector, err := rqlite.NewConnector(strings.Replace(server.URL, "http://", "http://ann:secret@", 1) + "/proxy/")
	if err != nil {
		t.Fatal(err)
	}

	conn := sql.OpenDB(connector)
	t.Cleanup(func() { _ = conn.Close() })

	// act
	_, err = conn.Exec(`SELECT 1`)

	// assert
	user, password, _ := fake.request.BasicAuth()
	if err != nil || fake.request.URL.Path != "/proxy/db/request" || user != "ann" || password != "secret" {
		t.Errorf("got %v, %s, %q and %q", err, fake.request.URL.Path, user, password)
	}
}

func TestAnAddressWithoutAPasswordSendsOnlyTheUser(t *testing.T) {
	// arrange
	var gotUser, gotPassword string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPassword, _ = r.BasicAuth()
		_, _ = io.WriteString(w, `{"results":[{}]}`)
	}))
	t.Cleanup(server.Close)

	connector, err := rqlite.NewConnector(strings.Replace(server.URL, "http://", "http://ann@", 1))
	if err != nil {
		t.Fatal(err)
	}

	conn := sql.OpenDB(connector)
	t.Cleanup(func() { _ = conn.Close() })

	// act
	_, err = conn.Exec(`SELECT 1`)

	// assert
	if err != nil || gotUser != "ann" || gotPassword != "" {
		t.Errorf("got %v, %q and %q", err, gotUser, gotPassword)
	}
}

func TestNewConnectorRefusesAnAddressThatIsNotHTTP(t *testing.T) {
	for _, address := range []string{"localhost:4001", "ftp://localhost", "http://", "://", "http://[::1"} {
		if _, err := rqlite.NewConnector(address); err == nil {
			t.Errorf("%q should be refused", address)
		}
	}
}

func TestOpenRefusesAnAddressThatIsNotHTTP(t *testing.T) {
	// arrange
	conn, err := sql.Open(rqlite.DriverName, "localhost:4001")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	// act
	err = conn.Ping()

	// assert
	if err == nil {
		t.Error("want an error")
	}
}

func TestWithClientUsesThatClient(t *testing.T) {
	// arrange
	fake, _ := startNode(t, `{"results":[{}]}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.request = r
		_, _ = io.WriteString(w, `{"results":[{}]}`)
	}))
	t.Cleanup(server.Close)

	connector, err := rqlite.NewConnector(server.URL)
	if err != nil {
		t.Fatal(err)
	}

	used := false
	client := &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		used = true

		return http.DefaultTransport.RoundTrip(r)
	})}

	conn := sql.OpenDB(connector.WithClient(client))
	t.Cleanup(func() { _ = conn.Close() })

	// act
	_, err = conn.Exec(`SELECT 1`)

	// assert
	if err != nil || !used {
		t.Errorf("got %v and used %v, want the client to be used", err, used)
	}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (fn roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestAConnectionThatCantReachTheNodeFails(t *testing.T) {
	// arrange
	server := httptest.NewServer(http.NotFoundHandler())
	address := server.URL
	server.Close()

	conn, err := sql.Open(rqlite.DriverName, address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	// act
	err = conn.Ping()

	// assert
	if err == nil {
		t.Error("want an error")
	}
}

func TestPingAsksTheNode(t *testing.T) {
	// arrange
	fake, conn := startNode(t, `{"results":[{"columns":["1"],"types":["integer"],"values":[[1]]}]}`)

	// act
	err := conn.PingContext(context.Background())

	// assert
	if got, _ := json.Marshal(fake.body); err != nil || string(got) != `[["SELECT 1"]]` {
		t.Errorf("got %v and %s", err, got)
	}
}

func TestATransactionIsRefused(t *testing.T) {
	// arrange
	fake, conn := startNode(t, `{"results":[{}]}`)

	// act
	_, err := conn.Begin()

	// assert
	if !errors.Is(err, rqlite.ErrTransactionsNotSupported) || fake.request != nil {
		t.Errorf("got %v and a request %v, want ErrTransactionsNotSupported and no request", err, fake.request)
	}
}

func TestAParameterThatJSONCantWriteIsRefused(t *testing.T) {
	// arrange
	fake, conn := startNode(t, `{"results":[{}]}`)

	// act
	_, err := conn.Exec(`INSERT INTO t VALUES (?)`, math.NaN())

	// assert
	if err == nil || fake.request != nil {
		t.Errorf("got %v and a request %v, want an error and no request", err, fake.request)
	}
}

func TestANumberThatIsTooBigIsAnError(t *testing.T) {
	// arrange
	_, conn := startNode(t, `{"results":[{"columns":["x"],"values":[[1e999]]}]}`)

	// act
	err := conn.QueryRow(`SELECT 1e999`).Scan(new(any))

	// assert
	if err == nil {
		t.Error("want an error")
	}
}

func TestAnAnswerThatStopsEarlyIsAnError(t *testing.T) {
	// arrange
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, `{"results"`)
	}))
	t.Cleanup(server.Close)

	conn, err := sql.Open(rqlite.DriverName, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	// act
	_, err = conn.Exec(`SELECT 1`)

	// assert
	if err == nil {
		t.Error("want an error")
	}
}

func runBatch(t *testing.T, conn *sql.DB, statements ...linq.BatchStatement) ([]linq.BatchResult, error) {
	t.Helper()

	raw, err := conn.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()

	var results []linq.BatchResult

	err = raw.Raw(func(driverConn any) error {
		var runErr error

		results, runErr = driverConn.(linq.BatchRunner).RunBatch(context.Background(), statements)

		return runErr
	})

	return results, err
}

func TestRunBatchSendsEveryStatementInOneTransaction(t *testing.T) {
	// arrange
	fake, conn := startNode(t, `{"results":[{"rows_affected":1},{"columns":["id","at"],"types":["integer","datetime"],"values":[[7,"2024-03-15T13:45:30Z"]]}]}`)

	// act
	results, err := runBatch(t, conn,
		linq.BatchStatement{SQL: "INSERT INTO t VALUES (?)", Arguments: []any{int32(3)}},
		linq.BatchStatement{SQL: "SELECT id, at FROM t"},
	)

	// assert
	if err != nil {
		t.Fatal(err)
	}

	if fake.request.URL.Path != "/db/request" || !fake.request.URL.Query().Has("transaction") || fake.request.URL.Query().Get("level") != "strong" {
		t.Errorf("got %s, want /db/request?level=strong&transaction", fake.request.URL)
	}

	if got, _ := json.Marshal(fake.body); string(got) != `[["INSERT INTO t VALUES (?)",3],["SELECT id, at FROM t"]]` {
		t.Errorf("got %s", got)
	}

	if len(results) != 2 || results[0].RowsAffected != 1 || results[1].Columns[1] != "at" || results[1].Rows[0][0] != int64(7) {
		t.Errorf("got %+v", results)
	}
}

func TestRunBatchNamesTheStatementThatFailed(t *testing.T) {
	// arrange
	_, conn := startNode(t, `{"results":[{"rows_affected":1},{"error":"UNIQUE constraint failed: t.v"}]}`)

	// act
	_, err := runBatch(t, conn, linq.BatchStatement{SQL: "a"}, linq.BatchStatement{SQL: "b"}, linq.BatchStatement{SQL: "c"})

	// assert
	var failed *linq.BatchError
	if !errors.As(err, &failed) || failed.Index != 1 || err.Error() != "UNIQUE constraint failed: t.v" || !errors.Is(err, failed.Err) {
		t.Errorf("got %v, want a BatchError at 1", err)
	}
}

func TestRunBatchRefusesAParameterItCantSend(t *testing.T) {
	// arrange
	fake, conn := startNode(t, `{"results":[{},{}]}`)

	// act
	_, err := runBatch(t, conn, linq.BatchStatement{SQL: "a"}, linq.BatchStatement{SQL: "b", Arguments: []any{[]byte("x")}})

	// assert
	var failed *linq.BatchError
	if !errors.As(err, &failed) || failed.Index != 1 || fake.request != nil {
		t.Errorf("got %v and a request %v, want a BatchError at 1 and no request", err, fake.request)
	}
}

func TestRunBatchFailsOnAnAnswerThatDoesNotMatch(t *testing.T) {
	tests := map[string]struct {
		status int
		answer string
	}{
		"fewer results": {http.StatusOK, `{"results":[{}]}`},
		"bad value":     {http.StatusOK, `{"results":[{"columns":["d"],"types":["blob"],"values":[["***"]]},{}]}`},
		"status":        {http.StatusInternalServerError, "boom"},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			// arrange
			fake, conn := startNode(t, test.answer)
			fake.status = test.status

			// act
			_, err := runBatch(t, conn, linq.BatchStatement{SQL: "a"}, linq.BatchStatement{SQL: "b"})

			// assert
			if err == nil {
				t.Error("want an error")
			}
		})
	}
}
