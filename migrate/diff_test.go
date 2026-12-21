package migrate_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/The127/golinq/dialect/mysql"
	"github.com/The127/golinq/dialect/postgres"
	"github.com/The127/golinq/migrate"
)

func authorsAndBooks() migrate.Snapshot {
	return migrate.Snapshot{Tables: []migrate.Table{
		{
			Name: "authors",
			Columns: []migrate.Column{
				{Name: "code", Type: migrate.Int, Identity: true},
				{Name: "name", Type: migrate.String, MaxLength: 100},
			},
			PrimaryKey: []string{"code"},
		},
		{
			Name: "books",
			Columns: []migrate.Column{
				{Name: "id", Type: migrate.Int, Identity: true},
				{Name: "written_by", Type: migrate.Int},
				{Name: "title", Type: migrate.String, Nullable: true},
			},
			PrimaryKey:  []string{"id"},
			Indexes:     []migrate.Index{{Name: "ix_books_written_by", Columns: []string{"written_by"}}},
			ForeignKeys: []migrate.ForeignKey{{Name: "fk_books_authors", Columns: []string{"written_by"}, RefTable: "authors", RefColumns: []string{"code"}}},
		},
	}}
}

func kinds(operations []migrate.Operation) []string {
	names := make([]string, len(operations))
	for index, operation := range operations {
		names[index] = strings.TrimPrefix(reflect.TypeOf(operation).String(), "*migrate.")
	}
	return names
}

func TestDiffOfANewModelCreatesTablesBeforeTheirConstraints(t *testing.T) {
	operations, warnings, err := migrate.Diff(migrate.Snapshot{}, authorsAndBooks())

	if err != nil || len(warnings) != 0 {
		t.Fatalf("got %v, %v", warnings, err)
	}
	want := []string{"CreateTable", "CreateTable", "CreateIndex", "AddForeignKey"}
	if got := kinds(operations); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestDiffOfNothingChangedIsEmpty(t *testing.T) {
	operations, warnings, err := migrate.Diff(authorsAndBooks(), authorsAndBooks())

	if err != nil || len(operations) != 0 || len(warnings) != 0 {
		t.Errorf("got %v, %v, %v", kinds(operations), warnings, err)
	}
}

func TestDiffOfChangedColumns(t *testing.T) {
	changed := authorsAndBooks()
	changed.Tables[0].Columns[1].MaxLength = 200                                                                    // alter
	changed.Tables[0].Columns = append(changed.Tables[0].Columns, migrate.Column{Name: "born", Type: migrate.Time}) // add, NOT NULL
	changed.Tables[1].Columns = changed.Tables[1].Columns[:2]                                                       // drop title

	operations, warnings, err := migrate.Diff(authorsAndBooks(), changed)

	if err != nil {
		t.Fatal(err)
	}
	if got, want := kinds(operations), []string{"AlterColumn", "AddColumn", "DropColumn"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	added := operations[1].(*migrate.AddColumn)
	if added.Column.Default != "'1970-01-01 00:00:00'" {
		t.Errorf("a NOT NULL column that is added needs a default for the rows that exist, got %q", added.Column.Default)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "books.title is dropped") {
		t.Errorf("got %v", warnings)
	}
}

func TestDiffWarnsThatADroppedAndAnAddedColumnMayBeARename(t *testing.T) {
	renamed := authorsAndBooks()
	renamed.Tables[0].Columns[1].Name = "full_name"

	_, warnings, err := migrate.Diff(authorsAndBooks(), renamed)

	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(warnings, "\n"); !strings.Contains(got, "use RenameColumn") {
		t.Errorf("got %s", got)
	}
}

func TestDiffDropsConstraintsBeforeTheirTables(t *testing.T) {
	operations, warnings, err := migrate.Diff(authorsAndBooks(), migrate.Snapshot{})

	if err != nil {
		t.Fatal(err)
	}
	if got, want := kinds(operations), []string{"DropForeignKey", "DropTable", "DropTable"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if len(warnings) != 2 {
		t.Errorf("got %v", warnings)
	}
}

func TestDiffRefusesToChangeAPrimaryKey(t *testing.T) {
	changed := authorsAndBooks()
	changed.Tables[0].PrimaryKey = []string{"name"}

	_, _, err := migrate.Diff(authorsAndBooks(), changed)

	if err == nil || !strings.Contains(err.Error(), "primary key of authors changes") {
		t.Errorf("got %v", err)
	}
}

func TestSnapshotSurvivesJSON(t *testing.T) {
	encoded, err := authorsAndBooks().Marshal()
	if err != nil {
		t.Fatal(err)
	}

	decoded, err := migrate.ParseSnapshot(encoded)

	if err != nil || !reflect.DeepEqual(decoded, authorsAndBooks()) {
		t.Errorf("got %+v, %v", decoded, err)
	}
}

func TestStatements(t *testing.T) {
	var builder migrate.Builder
	builder.CreateTable("authors", func(table *migrate.TableBuilder) {
		table.Column("code", migrate.Int).Identity()
		table.Column("name", migrate.String).MaxLength(100).Null()
		table.PrimaryKey("code")
	})
	builder.AddColumn("authors", "born", migrate.Time).Default("'1970-01-01 00:00:00'")
	builder.AddColumn("authors", "token", migrate.UUID).Null()
	builder.AddColumn("authors", "profile", migrate.JSON).Null()
	builder.CreateIndex("ix_authors_name", "authors", "name").Unique()
	builder.AddForeignKey("fk_books_authors", "books", []string{"written_by"}, "authors", []string{"code"})
	builder.AlterColumn("authors", migrate.Column{Name: "name", Type: migrate.String, MaxLength: 100, Nullable: true}, migrate.Column{Name: "name", Type: migrate.String, MaxLength: 200})
	builder.DropIndex("ix_authors_name", "authors")
	builder.DropForeignKey("fk_books_authors", "books")

	tests := map[string]struct {
		dialect migrate.Dialect
		want    []string
	}{
		"postgres": {postgres.Dialect{}, []string{
			"CREATE TABLE \"authors\" (\n  \"code\" integer NOT NULL GENERATED BY DEFAULT AS IDENTITY,\n  \"name\" varchar(100) NULL,\n  PRIMARY KEY (\"code\")\n)",
			`ALTER TABLE "authors" ADD COLUMN "born" timestamptz NOT NULL DEFAULT '1970-01-01 00:00:00'`,
			`ALTER TABLE "authors" ADD COLUMN "token" uuid NULL`,
			`ALTER TABLE "authors" ADD COLUMN "profile" jsonb NULL`,
			`CREATE UNIQUE INDEX "ix_authors_name" ON "authors" ("name")`,
			`ALTER TABLE "books" ADD CONSTRAINT "fk_books_authors" FOREIGN KEY ("written_by") REFERENCES "authors" ("code")`,
			`ALTER TABLE "authors" ALTER COLUMN "name" TYPE varchar(200) USING "name"::varchar(200)`,
			`ALTER TABLE "authors" ALTER COLUMN "name" SET NOT NULL`,
			`DROP INDEX "ix_authors_name"`,
			`ALTER TABLE "books" DROP CONSTRAINT "fk_books_authors"`,
		}},
		"mysql": {mysql.Dialect{}, []string{
			"CREATE TABLE `authors` (\n  `code` int NOT NULL AUTO_INCREMENT,\n  `name` varchar(100) NULL,\n  PRIMARY KEY (`code`)\n)",
			"ALTER TABLE `authors` ADD COLUMN `born` datetime(6) NOT NULL DEFAULT '1970-01-01 00:00:00'",
			"ALTER TABLE `authors` ADD COLUMN `token` binary(16) NULL",
			"ALTER TABLE `authors` ADD COLUMN `profile` json NULL",
			"CREATE UNIQUE INDEX `ix_authors_name` ON `authors` (`name`)",
			"ALTER TABLE `books` ADD CONSTRAINT `fk_books_authors` FOREIGN KEY (`written_by`) REFERENCES `authors` (`code`)",
			"ALTER TABLE `authors` MODIFY COLUMN `name` varchar(200) NOT NULL",
			"DROP INDEX `ix_authors_name` ON `authors`",
			"ALTER TABLE `books` DROP FOREIGN KEY `fk_books_authors`",
		}},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := migrate.Statements(test.dialect, builder.Operations())

			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(test.want, "\n"))
			}
		})
	}
}

func TestACreateTableKeepsEveryColumnWhenColumnsAreAdded(t *testing.T) {
	var builder migrate.Builder
	builder.CreateTable("wide", func(table *migrate.TableBuilder) {
		for _, name := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"} {
			table.Column(name, migrate.Int).Null()
		}
	})

	create := builder.Operations()[0].(*migrate.CreateTable)

	for _, column := range create.Columns {
		if !column.Nullable {
			t.Errorf("the column %s lost Null()", column.Name)
		}
	}
}
