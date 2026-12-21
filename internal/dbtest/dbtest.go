// Package dbtest gives tests a database of their own. Packages run their tests
// at the same time, and the migration tests would meet each other's history
// table if they shared one.
package dbtest

import (
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	gomysql "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib" // registers the pgx driver
	_ "modernc.org/sqlite"             // registers the sqlite driver
)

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
