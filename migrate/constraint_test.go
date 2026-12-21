package migrate_test

import (
	"context"
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/The127/golinq/dialect/mysql"
	"github.com/The127/golinq/dialect/postgres"
	"github.com/The127/golinq/migrate"
)

func namedKeySnapshot(name string) migrate.Snapshot {
	return migrate.Snapshot{Tables: []migrate.Table{{
		Name:           "posts",
		Columns:        []migrate.Column{{Name: "id", Type: migrate.Int}},
		PrimaryKey:     []string{"id"},
		PrimaryKeyName: name,
	}}}
}

func TestCreateTableNamesThePrimaryKey(t *testing.T) {
	operations, _, err := migrate.Diff(migrate.Snapshot{}, namedKeySnapshot("pk_posts"))
	if err != nil {
		t.Fatal(err)
	}

	tests := map[string]struct {
		dialect migrate.Dialect
		want    string
	}{
		"postgres": {postgres.Dialect{}, `CONSTRAINT "pk_posts" PRIMARY KEY ("id")`},
		"mysql":    {mysql.Dialect{}, "CONSTRAINT `pk_posts` PRIMARY KEY (`id`)"},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			statements, err := migrate.Statements(test.dialect, operations)

			if err != nil || len(statements) != 1 || !strings.Contains(statements[0], test.want) {
				t.Errorf("got %v and %v, want a statement with %s", statements, err, test.want)
			}
		})
	}
}

func TestGeneratedFileNamesThePrimaryKey(t *testing.T) {
	up, _, _ := migrate.Diff(migrate.Snapshot{}, namedKeySnapshot("pk_posts"))

	source, err := migrate.GenerateFile("migrations", "20261220101500_posts", up, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := parser.ParseFile(token.NewFileSet(), "migration.go", source, parser.AllErrors); err != nil {
		t.Fatalf("the generated file is not Go: %v\n%s", err, source)
	}

	if !strings.Contains(string(source), `t.PrimaryKeyName("pk_posts")`) {
		t.Errorf("the file lacks the name of the primary key:\n%s", source)
	}
}

func TestDiffRefusesToRenameAPrimaryKey(t *testing.T) {
	_, _, err := migrate.Diff(namedKeySnapshot(""), namedKeySnapshot("pk_posts"))

	if err == nil || !strings.Contains(err.Error(), "write that migration by hand") {
		t.Errorf("got %v", err)
	}
}

func TestTheDatabaseAcceptsANamedPrimaryKey(t *testing.T) {
	for _, fixture := range databases {
		t.Run(fixture.name, func(t *testing.T) {
			conn := fixture.open(t)
			table := "mig_authors"

			operations, _, err := migrate.Diff(migrate.Snapshot{}, migrate.Snapshot{Tables: []migrate.Table{{
				Name: table, Columns: []migrate.Column{{Name: "id", Type: migrate.Int}}, PrimaryKey: []string{"id"}, PrimaryKeyName: "pk_mig_authors",
			}}})
			if err != nil {
				t.Fatal(err)
			}

			statements, err := migrate.Statements(fixture.dialect, operations)
			if err != nil {
				t.Fatal(err)
			}

			for _, statement := range statements {
				if _, err := conn.ExecContext(context.Background(), statement); err != nil {
					t.Errorf("%s: %v", statement, err)
				}
			}
		})
	}
}
