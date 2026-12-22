// Package dbtest gives tests a database of their own. Packages run their tests
// at the same time, and the migration tests would meet each other's history
// table if they shared one.
package dbtest

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	gomysql "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib" // registers the pgx driver
	_ "modernc.org/sqlite"             // registers the sqlite driver
)

// rqliteDriver is the name that the driver of golinq registers under. dbtest can't import the dialect package.
const rqliteDriver = "rqlite"

// Database is a connection string and the driver that reads it.
type Database struct {
	Provider   string
	Driver     string
	Connection string
}

// Providers are the databases that the tests run against.
var Providers = []string{"postgres", "mysql", "sqlite"}

// Isolated makes an empty schema (Postgres) or database (MySQL) of the given
// name on the server that GOLINQ_PG or GOLINQ_MYSQL names, and returns how to
// reach it. The test is skipped if the variable is not set.
func Isolated(t *testing.T, provider, name string) Database {
	t.Helper()

	switch provider {
	case "postgres":
		original := os.Getenv("GOLINQ_PG")
		if original == "" {
			t.Skip("set GOLINQ_PG to run this test against postgres")
		}

		execute(t, "pgx", original, "DROP SCHEMA IF EXISTS "+name+" CASCADE", "CREATE SCHEMA "+name)

		address, err := url.Parse(original)
		if err != nil {
			t.Fatal(err)
		}

		query := address.Query()
		query.Set("search_path", name)
		address.RawQuery = query.Encode()

		return Database{provider, "pgx", address.String()}
	case "sqlite":
		// A file in the directory of the test, in WAL mode, so a reader doesn't wait for a writer
		// like it would in memory. It needs no server, so these tests always run.
		path := filepath.Join(t.TempDir(), name+".db")

		return Database{provider, "sqlite", "file:" + path + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"}
	case "rqlite":
		// rqlite has no schemas or databases, so the test gets the node with no tables left, and
		// the tests of all packages take turns with it.
		address := os.Getenv("GOLINQ_RQLITE")
		if address == "" {
			t.Skip("set GOLINQ_RQLITE to run this test against rqlite")
		}

		lockNode(t)
		dropAllTables(t, address)

		return Database{provider, rqliteDriver, address}
	case "mysql":
		original := os.Getenv("GOLINQ_MYSQL")
		if original == "" {
			t.Skip("set GOLINQ_MYSQL to run this test against mysql")
		}

		execute(t, "mysql", original, "DROP DATABASE IF EXISTS "+name, "CREATE DATABASE "+name)

		config, err := gomysql.ParseDSN(original)
		if err != nil {
			t.Fatal(err)
		}

		config.DBName = name

		return Database{provider, "mysql", config.FormatDSN()}
	}

	t.Fatalf("the provider %q is not known", provider)

	return Database{}
}

// Open connects and closes the connection when the test ends.
func (database Database) Open(t *testing.T) *sql.DB {
	t.Helper()

	conn, err := sql.Open(database.Driver, database.Connection)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = conn.Close() })

	return conn
}

func execute(t *testing.T, driver, connection string, statements ...string) {
	t.Helper()

	conn, err := sql.Open(driver, connection)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	for _, statement := range statements {
		if _, err := conn.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

// dropAllTables empties the node over its HTTP API, because the driver of golinq is a package that dbtest
// doesn't depend on. The tests need foreign keys, which a node checks only if it started with -fk.
func dropAllTables(t *testing.T, address string) {
	t.Helper()

	post := func(path, body string) []byte {
		//nolint:gosec // the address is the one that the developer put in GOLINQ_RQLITE
		response, err := http.Post(address+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}

		defer func() { _ = response.Body.Close() }()

		answer, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != http.StatusOK {
			t.Fatalf("rqlite answered %s: %s %v", response.Status, answer, err)
		}

		return answer
	}

	var foreignKeys struct {
		Results []struct{ Values [][]int }
	}

	if err := json.Unmarshal(post("/db/query", `["PRAGMA foreign_keys"]`), &foreignKeys); err != nil {
		t.Fatal(err)
	}

	if foreignKeys.Results[0].Values[0][0] != 1 {
		t.Fatal("the node of GOLINQ_RQLITE checks no foreign keys. Start it with rqlited -fk")
	}

	// A table that others refer to can't be dropped first, so each round drops what it can.
	for round := 0; round < 10; round++ {
		var tables struct {
			Results []struct{ Values [][]string }
		}

		if err := json.Unmarshal(post("/db/query", `["SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'"]`), &tables); err != nil {
			t.Fatal(err)
		}

		if len(tables.Results[0].Values) == 0 {
			return
		}

		var statements []string

		for _, row := range tables.Results[0].Values {
			statements = append(statements, strconv.Quote(`DROP TABLE "`+strings.ReplaceAll(row[0], `"`, `""`)+`"`))
		}

		post("/db/execute", "["+strings.Join(statements, ",")+"]")
	}

	t.Fatal("the node of GOLINQ_RQLITE still has tables after ten rounds of dropping them")
}
