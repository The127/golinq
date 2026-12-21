package migrate_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/The127/golinq/dialect/mysql"
	"github.com/The127/golinq/dialect/postgres"
	"github.com/The127/golinq/migrate"
)

type databaseFixture struct {
	name               string
	dialect            migrate.Dialect
	driver             string
	connectionVariable string
	// currentSchema is the SQL that names the schema that tables are created in.
	currentSchema string
}

var databases = []databaseFixture{
	{"postgres", postgres.Dialect{}, "pgx", "GOLINQ_PG", "current_schema()"},
	{"mysql", mysql.Dialect{}, "mysql", "GOLINQ_MYSQL", "DATABASE()"},
}

// open connects and removes what earlier tests left behind.
func (fixture databaseFixture) open(t *testing.T) *sql.DB {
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
	quote := fixture.dialect.QuoteIdentifier
	for _, table := range []string{"mig_books", "mig_authors", "mig_log", "mig_half", migrate.HistoryTable} {
		if _, err := conn.Exec("DROP TABLE IF EXISTS " + quote(table)); err != nil {
			t.Fatal(err)
		}
	}
	return conn
}

func (fixture databaseFixture) tableExists(t *testing.T, conn *sql.DB, name string) bool {
	t.Helper()
	var count int
	query := "SELECT COUNT(*) FROM information_schema.tables WHERE table_name = " + fixture.dialect.Placeholder(1) + " AND table_schema = " + fixture.currentSchema
	if err := conn.QueryRow(query, name).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count > 0
}

func libraryMigrations() []migrate.Migration {
	return []migrate.Migration{
		{
			ID: "20261220100000_authors",
			Up: func(m *migrate.Builder) {
				m.CreateTable("mig_authors", func(t *migrate.TableBuilder) {
					t.Column("code", migrate.Int).Identity()
					t.Column("name", migrate.String).MaxLength(100)
					t.PrimaryKey("code")
				})
				m.CreateIndex("ix_mig_authors_name", "mig_authors", "name").Unique()
			},
			Down: func(m *migrate.Builder) { m.DropTable("mig_authors") },
		},
		{
			ID: "20261220110000_books",
			Up: func(m *migrate.Builder) {
				m.CreateTable("mig_books", func(t *migrate.TableBuilder) {
					t.Column("id", migrate.Int).Identity()
					t.Column("written_by", migrate.Int)
					t.Column("title", migrate.String).MaxLength(200)
					t.PrimaryKey("id")
				})
				m.AddForeignKey("fk_mig_books_authors", "mig_books", []string{"written_by"}, "mig_authors", []string{"code"})
			},
			Down: func(m *migrate.Builder) { m.DropTable("mig_books") },
		},
		{
			ID: "20261220120000_pages",
			Up: func(m *migrate.Builder) {
				m.AddColumn("mig_books", "pages", migrate.Int).Default("0")
				m.AddColumn("mig_books", "subtitle", migrate.String).MaxLength(100).Null()
			},
			Down: func(m *migrate.Builder) {
				m.DropColumn("mig_books", "subtitle")
				m.DropColumn("mig_books", "pages")
			},
		},
	}
}

func TestMigratorAppliesAndRevertsMigrations(t *testing.T) {
	for _, fixture := range databases {
		t.Run(fixture.name, func(t *testing.T) {
			conn := fixture.open(t)
			ctx := context.Background()
			migrator := migrate.NewMigrator(conn, fixture.dialect, libraryMigrations())

			if err := migrator.Update(ctx, ""); err != nil {
				t.Fatal(err)
			}

			t.Run("the tables work: identity, the unique index, the foreign key and the default", func(t *testing.T) {
				if _, err := conn.Exec("INSERT INTO mig_authors (name) VALUES ('Lem')"); err != nil {
					t.Fatal(err)
				}
				if _, err := conn.Exec("INSERT INTO mig_authors (name) VALUES ('Lem')"); err == nil {
					t.Error("the unique index should refuse a second Lem")
				}
				if _, err := conn.Exec("INSERT INTO mig_books (written_by, title) VALUES (1, 'Solaris')"); err != nil {
					t.Fatal(err)
				}
				if _, err := conn.Exec("INSERT INTO mig_books (written_by, title) VALUES (99, 'Nobody')"); err == nil {
					t.Error("the foreign key should refuse an author that doesn't exist")
				}
				var pages int
				var subtitle sql.NullString
				if err := conn.QueryRow("SELECT pages, subtitle FROM mig_books").Scan(&pages, &subtitle); err != nil || pages != 0 || subtitle.Valid {
					t.Errorf("got %d, %v, %v", pages, subtitle, err)
				}
			})

			t.Run("the history has the three migrations", func(t *testing.T) {
				applied, err := migrator.Applied(ctx)
				if err != nil || len(applied) != 3 {
					t.Errorf("got %v, %v", applied, err)
				}
				pending, err := migrator.Pending(ctx)
				if err != nil || len(pending) != 0 {
					t.Errorf("got %v, %v", pending, err)
				}
			})

			t.Run("updating again does nothing", func(t *testing.T) {
				if err := migrator.Update(ctx, ""); err != nil {
					t.Error(err)
				}
			})

			t.Run("a target by name reverts what came after it", func(t *testing.T) {
				if err := migrator.Update(ctx, "authors"); err != nil {
					t.Fatal(err)
				}
				if fixture.tableExists(t, conn, "mig_books") || !fixture.tableExists(t, conn, "mig_authors") {
					t.Error("the books should be gone and the authors still there")
				}
				applied, _ := migrator.Applied(ctx)
				if !slices.Equal(applied, []string{"20261220100000_authors"}) {
					t.Errorf("got %v", applied)
				}
			})

			t.Run("0 reverts everything, and the migrations apply again", func(t *testing.T) {
				if err := migrator.Update(ctx, "0"); err != nil {
					t.Fatal(err)
				}
				if fixture.tableExists(t, conn, "mig_authors") {
					t.Error("the authors should be gone")
				}
				if err := migrator.Update(ctx, ""); err != nil {
					t.Fatal(err)
				}
				if !fixture.tableExists(t, conn, "mig_books") {
					t.Error("the books should be back")
				}
			})
		})
	}
}

func TestMigratorRefusesWhatItCannotPlace(t *testing.T) {
	for _, fixture := range databases {
		t.Run(fixture.name, func(t *testing.T) {
			conn := fixture.open(t)
			ctx := context.Background()
			if err := migrate.NewMigrator(conn, fixture.dialect, libraryMigrations()).Update(ctx, ""); err != nil {
				t.Fatal(err)
			}

			t.Run("a database that is ahead of the program", func(t *testing.T) {
				older := migrate.NewMigrator(conn, fixture.dialect, libraryMigrations()[:2])

				err := older.Update(ctx, "")

				if err == nil || !strings.Contains(err.Error(), "20261220120000_pages, which this program doesn't know") {
					t.Errorf("got %v", err)
				}
			})

			t.Run("a target that does not exist", func(t *testing.T) {
				err := migrate.NewMigrator(conn, fixture.dialect, libraryMigrations()).Update(ctx, "nothing")

				if err == nil || !strings.Contains(err.Error(), `there is no migration "nothing"`) {
					t.Errorf("got %v", err)
				}
			})
		})
	}
}

func TestMigratorKeepsAFailedMigrationOutOfTheHistory(t *testing.T) {
	for _, fixture := range databases {
		t.Run(fixture.name, func(t *testing.T) {
			conn := fixture.open(t)
			ctx := context.Background()
			failing := []migrate.Migration{{
				ID: "20261220100000_half",
				Up: func(m *migrate.Builder) {
					m.CreateTable("mig_half", func(t *migrate.TableBuilder) { t.Column("id", migrate.Int) })
					m.Sql("THIS IS NOT SQL")
				},
				Down: func(m *migrate.Builder) { m.DropTable("mig_half") },
			}}

			err := migrate.NewMigrator(conn, fixture.dialect, failing).Update(ctx, "")

			if err == nil || !strings.Contains(err.Error(), "THIS IS NOT SQL") {
				t.Fatalf("got %v", err)
			}
			applied, _ := migrate.NewMigrator(conn, fixture.dialect, failing).Applied(ctx)
			if len(applied) != 0 {
				t.Errorf("a failed migration is in the history: %v", applied)
			}
			// Postgres undoes the table with the transaction. MySQL can't, which is what TransactionalDDL says.
			if left := fixture.tableExists(t, conn, "mig_half"); left == fixture.dialect.TransactionalDDL() {
				t.Errorf("the table is there: %v, but TransactionalDDL is %v", left, fixture.dialect.TransactionalDDL())
			}
		})
	}
}

// Two processes that start together must run every migration once.
func TestMigratorsThatRunTogetherApplyEachMigrationOnce(t *testing.T) {
	for _, fixture := range databases {
		t.Run(fixture.name, func(t *testing.T) {
			conn := fixture.open(t)
			ctx := context.Background()
			// A migration that runs twice would fail on CREATE TABLE, or add a second log row.
			migrations := []migrate.Migration{{
				ID: "20261220100000_log",
				Up: func(m *migrate.Builder) {
					m.CreateTable("mig_log", func(t *migrate.TableBuilder) { t.Column("note", migrate.String).MaxLength(50) })
				},
				Down: func(m *migrate.Builder) { m.DropTable("mig_log") },
			}}
			for number := range 4 {
				migrations = append(migrations, migrate.Migration{
					ID:   fmt.Sprintf("2026122011000%d_note", number),
					Up:   func(m *migrate.Builder) { m.Sql(fmt.Sprintf("INSERT INTO mig_log (note) VALUES ('note %d')", number)) },
					Down: func(m *migrate.Builder) {},
				})
			}

			const processes = 4
			errs := make([]error, processes)
			var group sync.WaitGroup
			start := make(chan struct{})
			for process := range processes {
				group.Add(1)
				go func() {
					defer group.Done()
					<-start
					// Each process has its own connection pool, like a second instance of the program.
					own, err := sql.Open(fixture.driver, os.Getenv(fixture.connectionVariable))
					if err != nil {
						errs[process] = err
						return
					}
					defer own.Close()
					errs[process] = migrate.NewMigrator(own, fixture.dialect, migrations).Update(ctx, "")
				}()
			}
			close(start)
			group.Wait()

			for process, err := range errs {
				if err != nil {
					t.Errorf("process %d: %v", process, err)
				}
			}
			var notes int
			if err := conn.QueryRow("SELECT COUNT(*) FROM mig_log").Scan(&notes); err != nil || notes != 4 {
				t.Errorf("got %d notes, %v, want 4", notes, err)
			}
			applied, err := migrate.NewMigrator(conn, fixture.dialect, migrations).Applied(ctx)
			if err != nil || len(applied) != 5 {
				t.Errorf("got %v, %v", applied, err)
			}
		})
	}
}
