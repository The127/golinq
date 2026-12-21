package shop_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/The127/golinq/dialect/mysql"
	"github.com/The127/golinq/dialect/postgres"
	"github.com/The127/golinq/dialect/sqlite"
	"github.com/The127/golinq/example/shop"
	_ "github.com/The127/golinq/example/shop/migrations"
	"github.com/The127/golinq/internal/dbtest"
	"github.com/The127/golinq/linq"
)

// A program can bring its own database up to date. Importing the package of
// the migrations registers them, and Migrate applies the ones that are missing.
func TestMigrateAppliesTheRegisteredMigrations(t *testing.T) {
	dialects := map[string]linq.Dialect{"postgres": postgres.Dialect{}, "mysql": mysql.Dialect{}, "sqlite": sqlite.Dialect{}}
	for _, provider := range dbtest.Providers {
		t.Run(provider, func(t *testing.T) {
			database := dbtest.Isolated(t, provider, "golinq_app")
			conn := database.Open(t)
			db := linq.Open(conn, dialects[provider])
			ctx := context.Background()

			if err := db.Migrate(ctx); err != nil {
				t.Fatal(err)
			}
			if err := db.Migrate(ctx); err != nil {
				t.Fatalf("a second call should find nothing to do: %v", err)
			}

			if _, err := conn.Exec("INSERT INTO customers (email, name, joined, phone) VALUES ('a@example.com', 'Ann', '2026-01-01 00:00:00', NULL)"); err != nil {
				t.Fatal(err)
			}
			if _, err := conn.Exec("INSERT INTO customers (email, name, joined) VALUES ('a@example.com', 'Ann again', '2026-01-01 00:00:00')"); err == nil {
				t.Error("the unique index on the email should refuse a second address")
			}
			var count int
			if err := conn.QueryRow("SELECT COUNT(*) FROM customers").Scan(&count); err != nil || count != 1 {
				t.Errorf("got %d, %v", count, err)
			}
		})
	}
}

// The model and the migrations have to agree. If this fails, run `golinq migrations add`.
func TestTheModelMatchesTheLastMigration(t *testing.T) {
	db := linq.Open(nil, postgres.Dialect{})
	if err := shop.ConfigureModel(db); err != nil {
		t.Fatal(err)
	}
	snapshot, err := db.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	model, err := snapshot.Marshal()
	if err != nil {
		t.Fatal(err)
	}

	files, err := filepath.Glob("migrations/*.snapshot.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("found no snapshots: %v", err)
	}
	slices.Sort(files)
	last, err := os.ReadFile(files[len(files)-1])
	if err != nil {
		t.Fatal(err)
	}

	if string(model) != string(last) {
		t.Errorf("the model differs from %s. Run `golinq migrations add`.\nmodel:\n%s\nmigration:\n%s", files[len(files)-1], model, last)
	}
}
