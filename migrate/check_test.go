package migrate_test

import (
	"context"
	"fmt"
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/The127/golinq/dialect/mysql"
	"github.com/The127/golinq/dialect/postgres"
	"github.com/The127/golinq/migrate"
)

func checkedSnapshot(checks ...migrate.Check) migrate.Snapshot {
	return migrate.Snapshot{Tables: []migrate.Table{{
		Name:       "posts",
		Columns:    []migrate.Column{{Name: "id", Type: migrate.Int}, {Name: "order", Type: migrate.Int}},
		PrimaryKey: []string{"id"},
		Checks:     checks,
	}}}
}

func TestAddAndDropCheckWriteTheStatementsOfEachDatabase(t *testing.T) {
	var builder migrate.Builder
	builder.AddCheck("ck_posts_order", "posts", "{{order}} >= 0 AND id > 0")
	builder.DropCheck("ck_posts_order", "posts")

	tests := map[string]struct {
		dialect migrate.Dialect
		want    []string
	}{
		"postgres": {postgres.Dialect{}, []string{
			`ALTER TABLE "posts" ADD CONSTRAINT "ck_posts_order" CHECK ("order" >= 0 AND id > 0)`,
			`ALTER TABLE "posts" DROP CONSTRAINT "ck_posts_order"`,
		}},
		"mysql": {mysql.Dialect{}, []string{
			"ALTER TABLE `posts` ADD CONSTRAINT `ck_posts_order` CHECK (`order` >= 0 AND id > 0)",
			"ALTER TABLE `posts` DROP CHECK `ck_posts_order`",
		}},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := migrate.Statements(test.dialect, builder.Operations())

			if err != nil || strings.Join(got, "\n") != strings.Join(test.want, "\n") {
				t.Errorf("got\n%s\nand %v, want\n%s", strings.Join(got, "\n"), err, strings.Join(test.want, "\n"))
			}
		})
	}
}

func TestDiffAddsDropsAndChangesChecks(t *testing.T) {
	old := migrate.Check{Name: "ck_a", Expression: "{{order}} > 0"}
	changed := migrate.Check{Name: "ck_a", Expression: "{{order}} > 1"}
	other := migrate.Check{Name: "ck_b", Expression: "{{id}} > 0"}

	tests := map[string]struct {
		before, after migrate.Snapshot
		want          string
	}{
		"added":   {checkedSnapshot(), checkedSnapshot(old), "add ck_a"},
		"dropped": {checkedSnapshot(old), checkedSnapshot(), "drop ck_a"},
		"changed": {checkedSnapshot(old), checkedSnapshot(changed), "drop ck_a, add ck_a"},
		"swapped": {checkedSnapshot(old), checkedSnapshot(other), "drop ck_a, add ck_b"},
		"same":    {checkedSnapshot(old), checkedSnapshot(old), ""},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			operations, _, err := migrate.Diff(test.before, test.after)
			if err != nil {
				t.Fatal(err)
			}

			var got []string

			for _, operation := range operations {
				switch operation := operation.(type) {
				case *migrate.AddCheck:
					got = append(got, "add "+operation.Check.Name)
				case *migrate.DropCheck:
					got = append(got, "drop "+operation.Name)
				}
			}

			if strings.Join(got, ", ") != test.want {
				t.Errorf("got %v, want %q", got, test.want)
			}
		})
	}
}

func TestANewTableGetsItsChecksAfterItIsCreated(t *testing.T) {
	operations, _, err := migrate.Diff(migrate.Snapshot{}, checkedSnapshot(migrate.Check{Name: "ck_a", Expression: "{{order}} > 0"}))

	if err != nil || len(operations) != 2 {
		t.Fatalf("got %d operations and %v", len(operations), err)
	}

	if _, isCreate := operations[0].(*migrate.CreateTable); !isCreate {
		t.Errorf("the first operation is %T", operations[0])
	}

	if _, isCheck := operations[1].(*migrate.AddCheck); !isCheck {
		t.Errorf("the second operation is %T", operations[1])
	}
}

func TestGeneratedFileHasTheChecks(t *testing.T) {
	up, _, _ := migrate.Diff(migrate.Snapshot{}, checkedSnapshot(migrate.Check{Name: "ck_a", Expression: "{{order}} > 0"}))
	down, _, _ := migrate.Diff(checkedSnapshot(migrate.Check{Name: "ck_a", Expression: "{{order}} > 0"}), checkedSnapshot())

	source, err := migrate.GenerateFile("migrations", "20261220101500_checks", up, down, nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := parser.ParseFile(token.NewFileSet(), "migration.go", source, parser.AllErrors); err != nil {
		t.Fatalf("the generated file is not Go: %v\n%s", err, source)
	}

	for _, want := range []string{`m.AddCheck("ck_a", "posts", "{{order}} > 0")`, `m.DropCheck("ck_a", "posts")`} {
		if !strings.Contains(string(source), want) {
			t.Errorf("the file lacks %q:\n%s", want, source)
		}
	}
}

func TestSnapshotKeepsTheChecks(t *testing.T) {
	encoded, err := checkedSnapshot(migrate.Check{Name: "ck_a", Expression: "{{order}} > 0"}).Marshal()
	if err != nil {
		t.Fatal(err)
	}

	decoded, err := migrate.ParseSnapshot(encoded)

	if err != nil || len(decoded.Tables[0].Checks) != 1 || decoded.Tables[0].Checks[0].Expression != "{{order}} > 0" {
		t.Errorf("got %+v and %v", decoded, err)
	}
}

func TestTheDatabaseEnforcesAndDropsTheCheck(t *testing.T) {
	for _, fixture := range databases {
		t.Run(fixture.name, func(t *testing.T) {
			conn := fixture.open(t)
			quote := fixture.dialect.QuoteIdentifier

			create, _, err := migrate.Diff(migrate.Snapshot{}, migrate.Snapshot{Tables: []migrate.Table{{
				Name:       "mig_authors",
				Columns:    []migrate.Column{{Name: "id", Type: migrate.Int}, {Name: "order", Type: migrate.Int}},
				PrimaryKey: []string{"id"},
				Checks:     []migrate.Check{{Name: "ck_mig_authors_order", Expression: "{{order}} >= 0"}},
			}}})
			if err != nil {
				t.Fatal(err)
			}

			run := func(operations []migrate.Operation) {
				statements, err := migrate.Statements(fixture.dialect, operations)
				if err != nil {
					t.Fatal(err)
				}

				for _, statement := range statements {
					if _, err := conn.ExecContext(context.Background(), statement); err != nil {
						t.Fatalf("%s: %v", statement, err)
					}
				}
			}
			insertNegative := func(id int) error {
				_, err := conn.Exec(fmt.Sprintf("INSERT INTO %s (id, %s) VALUES (%d, -1)", quote("mig_authors"), quote("order"), id))
				return err
			}

			run(create)

			if err := insertNegative(1); err == nil {
				t.Error("the database took a row that the check refuses")
			}

			run([]migrate.Operation{&migrate.DropCheck{Table: "mig_authors", Name: "ck_mig_authors_order"}})

			if err := insertNegative(2); err != nil {
				t.Errorf("the database refused the row after the check was dropped: %v", err)
			}
		})
	}
}
