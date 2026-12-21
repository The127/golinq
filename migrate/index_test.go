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

func TestCreateIndexWritesTheOptionsOfEachDatabase(t *testing.T) {
	full := migrate.Index{
		Name: "ix_posts_title", Columns: []string{"title", "created"}, Unique: true,
		Method: "btree", Descending: []string{"created"}, Operators: map[string]string{"title": "text_pattern_ops"},
		Include: []string{"author"}, Filter: "deleted IS NULL", NullsNotDistinct: true,
	}
	tests := map[string]struct {
		dialect migrate.Dialect
		index   migrate.Index
		want    string
	}{
		"postgres writes everything": {
			postgres.Dialect{}, full,
			`CREATE UNIQUE INDEX "ix_posts_title" ON "posts" USING btree ("title" text_pattern_ops, "created" DESC) INCLUDE ("author") NULLS NOT DISTINCT WHERE deleted IS NULL`,
		},
		"postgres plain": {
			postgres.Dialect{}, migrate.Index{Name: "ix_a", Columns: []string{"a"}},
			`CREATE INDEX "ix_a" ON "posts" ("a")`,
		},
		"mysql sorts descending and names the method": {
			mysql.Dialect{}, migrate.Index{Name: "ix_a", Columns: []string{"a", "b"}, Method: "hash", Descending: []string{"b"}, Unique: true},
			"CREATE UNIQUE INDEX `ix_a` USING HASH ON `posts` (`a`, `b` DESC)",
		},
		"mysql fulltext": {
			mysql.Dialect{}, migrate.Index{Name: "ix_a", Columns: []string{"a"}, Method: "fulltext"},
			"CREATE FULLTEXT INDEX `ix_a` ON `posts` (`a`)",
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := test.dialect.CreateIndex("posts", test.index)

			if err != nil || got != test.want {
				t.Errorf("got %q, %v\nwant %q", got, err, test.want)
			}
		})
	}
}

func TestCreateIndexRefusesWhatTheDatabaseCannotDo(t *testing.T) {
	tests := map[string]struct {
		dialect migrate.Dialect
		index   migrate.Index
		want    string
	}{
		"mysql operator class":               {mysql.Dialect{}, migrate.Index{Name: "i", Columns: []string{"a"}, Operators: map[string]string{"a": "x"}}, "no operator classes"},
		"mysql include":                      {mysql.Dialect{}, migrate.Index{Name: "i", Columns: []string{"a"}, Include: []string{"b"}}, "can't include"},
		"mysql filter":                       {mysql.Dialect{}, migrate.Index{Name: "i", Columns: []string{"a"}, Filter: "a > 1"}, "no partial indexes"},
		"mysql nulls":                        {mysql.Dialect{}, migrate.Index{Name: "i", Columns: []string{"a"}, NullsNotDistinct: true}, "NULLS NOT DISTINCT"},
		"mysql gin":                          {mysql.Dialect{}, migrate.Index{Name: "i", Columns: []string{"a"}, Method: "gin"}, "no index method"},
		"mysql unique fulltext":              {mysql.Dialect{}, migrate.Index{Name: "i", Columns: []string{"a"}, Method: "fulltext", Unique: true}, "can't be unique"},
		"postgres method that is not a name": {postgres.Dialect{}, migrate.Index{Name: "i", Columns: []string{"a"}, Method: "gin; DROP TABLE x"}, "not the name of an index method"},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := test.dialect.CreateIndex("posts", test.index)

			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("got %v, want an error with %q", err, test.want)
			}
		})
	}
}

func indexedSnapshot(index migrate.Index) migrate.Snapshot {
	return migrate.Snapshot{Tables: []migrate.Table{{
		Name:       "posts",
		Columns:    []migrate.Column{{Name: "id", Type: migrate.Int}, {Name: "title", Type: migrate.String}, {Name: "created", Type: migrate.Time}, {Name: "author", Type: migrate.Int}},
		PrimaryKey: []string{"id"},
		Indexes:    []migrate.Index{index},
	}}}
}

func TestChangingAnIndexOptionDropsAndCreatesTheIndex(t *testing.T) {
	before := indexedSnapshot(migrate.Index{Name: "ix_t", Columns: []string{"title"}, Filter: "id > 1"})
	after := indexedSnapshot(migrate.Index{Name: "ix_t", Columns: []string{"title"}, Filter: "id > 2"})

	operations, _, err := migrate.Diff(before, after)

	if err != nil || len(operations) != 2 {
		t.Fatalf("got %d operations and %v, want a drop and a create", len(operations), err)
	}

	if _, isDrop := operations[0].(*migrate.DropIndex); !isDrop {
		t.Errorf("the first operation is %T, want a drop", operations[0])
	}
}

func TestGeneratedFileHasTheOptionsOfTheIndex(t *testing.T) {
	index := migrate.Index{
		Name: "ix_t", Columns: []string{"title", "created"}, Unique: true, Method: "btree", Descending: []string{"created"},
		Operators: map[string]string{"title": "text_pattern_ops"}, Include: []string{"author"}, Filter: "id > 1", NullsNotDistinct: true,
	}
	up, _, _ := migrate.Diff(migrate.Snapshot{}, indexedSnapshot(index))

	source, err := migrate.GenerateFile("migrations", "20261220101500_index", up, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := parser.ParseFile(token.NewFileSet(), "migration.go", source, parser.AllErrors); err != nil {
		t.Fatalf("the generated file is not Go: %v\n%s", err, source)
	}

	want := `m.CreateIndex("ix_t", "posts", "title", "created").Unique().Method("btree").Descending("created").Operator("title", "text_pattern_ops").Include("author").Filter("id > 1").NullsNotDistinct()`
	if !strings.Contains(string(source), want) {
		t.Errorf("the file lacks %q:\n%s", want, source)
	}
}

func TestSnapshotKeepsTheOptionsOfTheIndex(t *testing.T) {
	index := migrate.Index{Name: "ix_t", Columns: []string{"title"}, Method: "gin", Operators: map[string]string{"title": "gin_trgm_ops"}, Include: []string{"author"}, Filter: "id > 1", NullsNotDistinct: true, Descending: []string{"title"}}
	encoded, err := indexedSnapshot(index).Marshal()
	if err != nil {
		t.Fatal(err)
	}

	decoded, err := migrate.ParseSnapshot(encoded)

	if err != nil || len(decoded.Tables[0].Indexes) != 1 || decoded.Tables[0].Indexes[0].Operators["title"] != "gin_trgm_ops" || decoded.Tables[0].Indexes[0].Filter != "id > 1" {
		t.Errorf("got %+v, %v", decoded, err)
	}
}

func TestTheDatabaseAcceptsTheIndexes(t *testing.T) {
	indexes := map[string][]migrate.Index{
		"postgres": {
			{Name: "ix_unique_title", Columns: []string{"title", "created"}, Unique: true, Descending: []string{"created"}, Include: []string{"author"}, Filter: "author > 0", NullsNotDistinct: true},
			{Name: "ix_hash_author", Columns: []string{"author"}, Method: "hash"},
			{Name: "ix_pattern", Columns: []string{"title"}, Operators: map[string]string{"title": "text_pattern_ops"}},
		},
		"mysql": {
			{Name: "ix_desc", Columns: []string{"author", "created"}, Descending: []string{"created"}, Unique: true},
			{Name: "ix_fulltext", Columns: []string{"title"}, Method: "fulltext"},
		},
	}

	for _, fixture := range databases {
		t.Run(fixture.name, func(t *testing.T) {
			conn := fixture.open(t)

			if _, err := conn.Exec("DROP TABLE IF EXISTS " + fixture.dialect.QuoteIdentifier("mig_posts")); err != nil {
				t.Fatal(err)
			}

			t.Cleanup(func() { _, _ = conn.Exec("DROP TABLE IF EXISTS " + fixture.dialect.QuoteIdentifier("mig_posts")) })

			var table migrate.Builder
			table.CreateTable("mig_posts", func(builder *migrate.TableBuilder) {
				builder.Column("id", migrate.Int)
				builder.Column("title", migrate.String).MaxLength(200).Null()
				builder.Column("created", migrate.Time)
				builder.Column("author", migrate.Int)
				builder.PrimaryKey("id")
			})

			operations := table.Operations()
			for _, index := range indexes[fixture.name] {
				operations = append(operations, &migrate.CreateIndex{Table: "mig_posts", Index: index})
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
