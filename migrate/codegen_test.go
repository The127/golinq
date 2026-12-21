package migrate_test

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/The127/golinq/migrate"
)

func TestGeneratedFileIsGoThatRegistersTheMigration(t *testing.T) {
	up, warnings, err := migrate.Diff(migrate.Snapshot{}, authorsAndBooks())
	if err != nil {
		t.Fatal(err)
	}
	down, _, _ := migrate.Diff(authorsAndBooks(), migrate.Snapshot{})

	source, err := migrate.GenerateFile("migrations", "20261220101500_init", up, down, append(warnings, "a table may be a rename"))

	if err != nil {
		t.Fatal(err)
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "migration.go", source, parser.AllErrors); err != nil {
		t.Fatalf("the generated file is not Go: %v\n%s", err, source)
	}
	for _, want := range []string{
		`ID: "20261220101500_init"`,
		`t.Column("code", migrate.Int).Identity()`,
		`t.Column("title", migrate.String).Null()`,
		`m.CreateIndex("ix_books_written_by", "books", "written_by")`,
		`m.AddForeignKey("fk_books_authors", "books", []string{"written_by"}, "authors", []string{"code"})`,
		`m.DropForeignKey("fk_books_authors", "books")`,
		`// Warning: a table may be a rename.`,
	} {
		if !strings.Contains(string(source), want) {
			t.Errorf("the file lacks %q:\n%s", want, source)
		}
	}
}
