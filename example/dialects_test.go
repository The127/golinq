package example

import (
	"database/sql"
	"os"
	"testing"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/The127/golinq/dialect/mysql"
	"github.com/The127/golinq/dialect/postgres"
	"github.com/The127/golinq/linq"
)

// dialectFixture is everything a test needs to run against one database.
type dialectFixture struct {
	name    string
	dialect linq.Dialect
	// connectionVariable names the environment variable that holds the
	// connection string. Without it, tests that need the database are skipped.
	connectionVariable string
	driver             string
	schema             []string
}

var fixtures = []dialectFixture{
	{
		name:               "postgres",
		dialect:            postgres.Dialect{},
		connectionVariable: "GOLINQ_PG",
		driver:             "pgx",
		schema: []string{
			`DROP TABLE IF EXISTS users`,
			`CREATE TABLE users (id serial PRIMARY KEY, name text NOT NULL, age int NOT NULL, email text, created_at timestamptz NOT NULL DEFAULT now())`,
			`INSERT INTO users (name, age, email) VALUES ('Ann', 30, 'ann@example.com'), ('Bob', 17, NULL), ('Cid', 45, NULL), ('Dee', 22, 'dee@example.com')`,
			`DROP TABLE IF EXISTS people`,
			`CREATE TABLE people (id serial PRIMARY KEY, full_name text NOT NULL)`,
			`INSERT INTO people (full_name) VALUES ('Ann Example'), ('Bob Builder'), ('Zed 100% sure'), ('Zed 100 sure')`,
			`DROP TABLE IF EXISTS orders`,
			`CREATE TABLE orders (id serial PRIMARY KEY, user_id int NOT NULL, total int NOT NULL)`,
			`INSERT INTO orders (user_id, total) VALUES (1, 50), (1, 70), (3, 10)`,
			`DROP TABLE IF EXISTS order_lines`,
			`CREATE TABLE order_lines (id serial PRIMARY KEY, order_id int NOT NULL, product text NOT NULL)`,
			`INSERT INTO order_lines (order_id, product) VALUES (1, 'pen'), (1, 'ink'), (2, 'pad'), (3, 'cap')`,
			`DROP TABLE IF EXISTS stocks`,
			`CREATE TABLE stocks (warehouse text NOT NULL, sku text NOT NULL, quantity int NOT NULL, PRIMARY KEY (warehouse, sku))`,
			`INSERT INTO stocks (warehouse, sku, quantity) VALUES ('A', 'x', 5), ('A', 'y', 7), ('B', 'x', 9)`,
			`DROP TABLE IF EXISTS authors`,
			`CREATE TABLE authors (code serial PRIMARY KEY, name text NOT NULL)`,
			`INSERT INTO authors (name) VALUES ('Lem'), ('Le Guin')`,
			`DROP TABLE IF EXISTS books`,
			`CREATE TABLE books (id serial PRIMARY KEY, written_by int NOT NULL, title text NOT NULL)`,
			`INSERT INTO books (written_by, title) VALUES (1, 'Solaris'), (1, 'Fiasco'), (2, 'The Dispossessed')`,
			`DROP TABLE IF EXISTS prices`,
			`CREATE TABLE prices (warehouse text NOT NULL, sku text NOT NULL, amount int NOT NULL, PRIMARY KEY (warehouse, sku))`,
			`INSERT INTO prices (warehouse, sku, amount) VALUES ('A', 'x', 100), ('B', 'x', 110), ('A', 'z', 300)`,
		},
	},
	{
		name:               "mysql",
		dialect:            mysql.Dialect{},
		connectionVariable: "GOLINQ_MYSQL",
		driver:             "mysql",
		schema: []string{
			`DROP TABLE IF EXISTS users`,
			`CREATE TABLE users (id int AUTO_INCREMENT PRIMARY KEY, name varchar(255) NOT NULL, age int NOT NULL, email varchar(255) NULL, created_at datetime(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6))`,
			`INSERT INTO users (name, age, email) VALUES ('Ann', 30, 'ann@example.com'), ('Bob', 17, NULL), ('Cid', 45, NULL), ('Dee', 22, 'dee@example.com')`,
			`DROP TABLE IF EXISTS people`,
			`CREATE TABLE people (id int AUTO_INCREMENT PRIMARY KEY, full_name varchar(255) NOT NULL)`,
			`INSERT INTO people (full_name) VALUES ('Ann Example'), ('Bob Builder'), ('Zed 100% sure'), ('Zed 100 sure')`,
			`DROP TABLE IF EXISTS orders`,
			`CREATE TABLE orders (id int AUTO_INCREMENT PRIMARY KEY, user_id int NOT NULL, total int NOT NULL)`,
			`INSERT INTO orders (user_id, total) VALUES (1, 50), (1, 70), (3, 10)`,
			`DROP TABLE IF EXISTS order_lines`,
			`CREATE TABLE order_lines (id int AUTO_INCREMENT PRIMARY KEY, order_id int NOT NULL, product varchar(255) NOT NULL)`,
			`INSERT INTO order_lines (order_id, product) VALUES (1, 'pen'), (1, 'ink'), (2, 'pad'), (3, 'cap')`,
			`DROP TABLE IF EXISTS stocks`,
			`CREATE TABLE stocks (warehouse varchar(50) NOT NULL, sku varchar(50) NOT NULL, quantity int NOT NULL, PRIMARY KEY (warehouse, sku))`,
			`INSERT INTO stocks (warehouse, sku, quantity) VALUES ('A', 'x', 5), ('A', 'y', 7), ('B', 'x', 9)`,
			`DROP TABLE IF EXISTS authors`,
			`CREATE TABLE authors (code int AUTO_INCREMENT PRIMARY KEY, name varchar(255) NOT NULL)`,
			`INSERT INTO authors (name) VALUES ('Lem'), ('Le Guin')`,
			`DROP TABLE IF EXISTS books`,
			`CREATE TABLE books (id int AUTO_INCREMENT PRIMARY KEY, written_by int NOT NULL, title varchar(255) NOT NULL)`,
			`INSERT INTO books (written_by, title) VALUES (1, 'Solaris'), (1, 'Fiasco'), (2, 'The Dispossessed')`,
			`DROP TABLE IF EXISTS prices`,
			`CREATE TABLE prices (warehouse varchar(50) NOT NULL, sku varchar(50) NOT NULL, amount int NOT NULL, PRIMARY KEY (warehouse, sku))`,
			`INSERT INTO prices (warehouse, sku, amount) VALUES ('A', 'x', 100), ('B', 'x', 110), ('A', 'z', 300)`,
		},
	},
}

// withoutConnection opens a linq.DB that can build SQL but not run it.
func (fixture dialectFixture) withoutConnection() *linq.DB {
	return linq.Open(nil, fixture.dialect)
}

// withDatabase opens the database of the fixture and resets its tables.
func (fixture dialectFixture) withDatabase(t *testing.T) *linq.DB {
	t.Helper()
	connectionString := os.Getenv(fixture.connectionVariable)
	if connectionString == "" {
		t.Skipf("set %s to run this test against %s", fixture.connectionVariable, fixture.name)
	}
	conn, err := sql.Open(fixture.driver, connectionString)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	for _, statement := range fixture.schema {
		if _, err := conn.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	return linq.Open(conn, fixture.dialect)
}
