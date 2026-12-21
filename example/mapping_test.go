package example

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/The127/golinq/linq"
)

func applyLibraryConfigurations(t *testing.T, db *linq.DB) {
	t.Helper()
	if err := db.Apply(WriterConfiguration{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Apply(NovelConfiguration{}); err != nil {
		t.Fatal(err)
	}
}

func TestMappingToSQL(t *testing.T) {
	tests := []struct {
		name    string
		query   func(db *linq.DB) (string, error)
		wantSQL map[string]string
	}{
		{
			name: "annotations: a key and a foreign key with other names",
			query: func(db *linq.DB) (string, error) {
				statement, _, err := db.Source[Author]().Where(func(a Author) bool { return a.Books.Any() }).ToSQL()
				return statement, err
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t0"."code", "t0"."name" FROM "authors" AS "t0" WHERE EXISTS (SELECT 1 FROM "books" AS "t1" WHERE ("t1"."written_by" = "t0"."code"))`,
				"mysql":    "SELECT `t0`.`code`, `t0`.`name` FROM `authors` AS `t0` WHERE EXISTS (SELECT 1 FROM `books` AS `t1` WHERE (`t1`.`written_by` = `t0`.`code`))",
			},
		},
		{
			name: "annotations: a reference",
			query: func(db *linq.DB) (string, error) {
				statement, _, err := db.Source[Book]().Where(func(b Book) bool { return b.Author.Row.Name == "Lem" }).ToSQL()
				return statement, err
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t0"."id", "t0"."written_by", "t0"."title" FROM "books" AS "t0" LEFT JOIN "authors" AS "t1" ON ("t0"."written_by" = "t1"."code") WHERE ("t1"."name" = $1)`,
				"mysql":    "SELECT `t0`.`id`, `t0`.`written_by`, `t0`.`title` FROM `books` AS `t0` LEFT JOIN `authors` AS `t1` ON (`t0`.`written_by` = `t1`.`code`) WHERE (`t1`.`name` = ?)",
			},
		},
		{
			name: "a configuration: the table, the key, a column and a foreign key",
			query: func(db *linq.DB) (string, error) {
				applyLibraryConfigurations(t, db)
				statement, _, err := db.Source[Writer]().Where(func(w Writer) bool { return w.Novels.Any() }).ToSQL()
				return statement, err
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t0"."code", "t0"."name" FROM "authors" AS "t0" WHERE EXISTS (SELECT 1 FROM "books" AS "t1" WHERE ("t1"."written_by" = "t0"."code"))`,
				"mysql":    "SELECT `t0`.`code`, `t0`.`name` FROM `authors` AS `t0` WHERE EXISTS (SELECT 1 FROM `books` AS `t1` WHERE (`t1`.`written_by` = `t0`.`code`))",
			},
		},
		{
			name: "a method names the table",
			query: func(db *linq.DB) (string, error) {
				statement, _, err := db.Source[Publication]().ToSQL()
				return statement, err
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t0"."id", "t0"."title" FROM "books" AS "t0"`,
				"mysql":    "SELECT `t0`.`id`, `t0`.`title` FROM `books` AS `t0`",
			},
		},
		{
			name: "the conventions accept Id and GadgetId in any letter case",
			query: func(db *linq.DB) (string, error) {
				statement, _, err := db.Source[Gadget]().Where(func(g Gadget) bool { return g.Parts.Any() }).ToSQL()
				return statement, err
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t0"."id" FROM "gadgets" AS "t0" WHERE EXISTS (SELECT 1 FROM "parts" AS "t1" WHERE ("t1"."gadget_id" = "t0"."id"))`,
				"mysql":    "SELECT `t0`.`id` FROM `gadgets` AS `t0` WHERE EXISTS (SELECT 1 FROM `parts` AS `t1` WHERE (`t1`.`gadget_id` = `t0`.`id`))",
			},
		},
	}
	for _, fixture := range fixtures {
		for _, test := range tests {
			t.Run(fixture.name+"/"+test.name, func(t *testing.T) {
				got, err := test.query(fixture.withoutConnection())

				if err != nil {
					t.Fatal(err)
				}
				if want := test.wantSQL[fixture.name]; got != want {
					t.Errorf("sql\n got: %s\nwant: %s", got, want)
				}
			})
		}
	}
}

func TestMappingOnTheDatabase(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			db := fixture.withDatabase(t)
			applyLibraryConfigurations(t, db)
			ctx := context.Background()

			t.Run("annotations", func(t *testing.T) {
				authors, err := db.Source[Author]().
					Where(func(a Author) bool { return a.Books.Count() > 1 }).
					Include(func(a Author) any { return a.Books }).
					ToList(ctx)
				if err != nil || len(authors) != 1 || authors[0].Name != "Lem" {
					t.Fatalf("got %v, %v", authors, err)
				}
				titles := []string{authors[0].Books.Rows[0].Title, authors[0].Books.Rows[1].Title}
				if !slices.Equal(titles, []string{"Solaris", "Fiasco"}) {
					t.Errorf("got %v", titles)
				}
				books, err := db.Source[Book]().
					Where(func(b Book) bool { return b.Author.Row.Name == "Le Guin" }).
					Include(func(b Book) any { return b.Author }).
					ToList(ctx)
				if err != nil || len(books) != 1 || books[0].Title != "The Dispossessed" || books[0].Author.Row.Name != "Le Guin" {
					t.Errorf("got %v, %v", books, err)
				}
			})

			t.Run("a configuration", func(t *testing.T) {
				writers, err := db.Source[Writer]().
					Where(func(w Writer) bool { return w.Novels.Count() > 1 }).
					Include(func(w Writer) any { return w.Novels }).
					ToList(ctx)
				if err != nil || len(writers) != 1 || writers[0].FullName != "Lem" || len(writers[0].Novels.Rows) != 2 {
					t.Fatalf("got %v, %v", writers, err)
				}
				novels, err := db.Source[Novel]().
					Where(func(n Novel) bool { return n.Writer.Row.FullName == "Le Guin" }).
					ToList(ctx)
				if err != nil || len(novels) != 1 || novels[0].Title != "The Dispossessed" {
					t.Errorf("got %v, %v", novels, err)
				}
			})
		})
	}
}

// NoKey has nothing the conventions take for a key.
type NoKey struct{ Name string }

// Weird has a field that can't be a column.
type Weird struct {
	ID   int
	Tags map[string]string
}

// Parent leads to Kid rows, but Kid has no field that holds the key of Parent.
type Parent struct {
	ID   int
	Kids linq.OneToMany[Kid]
}

type Kid struct{ ID int }

// Team and Match have two ManyToOne fields to Team, so the other side of Matches is not clear.
type Team struct {
	ID      int
	Matches linq.OneToMany[Match]
}

type Match struct {
	ID     int
	HomeID int
	AwayID int
	Home   linq.ManyToOne[Team]
	Away   linq.ManyToOne[Team]
}

func entities(entityTypes ...reflect.Type) []reflect.Type { return entityTypes }

func TestValidateReportsWhatTheMappingCannotWorkOut(t *testing.T) {
	db := fixtures[0].withoutConnection()

	tests := []struct {
		name  string
		types []reflect.Type
		want  []string
	}{
		{"a struct without a key", entities(linq.EntityOf[NoKey]()), []string{"NoKey has no key", "Keyless()"}},
		{"a field that is not a column", entities(linq.EntityOf[Weird]()), []string{"Weird.Tags of type map[string]string can't be a column"}},
		{"a foreign key that does not exist", entities(linq.EntityOf[Parent]()), []string{"Parent.Kids needs a foreign key on Kid and has none named Parent" + "ID"}},
		{"two references to the same type", entities(linq.EntityOf[Team]()), []string{"can't tell which of Match.Home and Away is its other side"}},
		{"everything at once", entities(linq.EntityOf[NoKey](), linq.EntityOf[Weird]()), []string{"NoKey has no key", "Weird.Tags"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := db.Validate(test.types...)

			if err == nil {
				t.Fatal("expected an error")
			}
			for _, want := range test.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the error lacks %q:\n%s", want, err)
				}
			}
		})
	}

	t.Run("a valid mapping has no error", func(t *testing.T) {
		if err := db.Validate(linq.EntityOf[User](), linq.EntityOf[Order](), linq.EntityOf[OrderLine](), linq.EntityOf[Stock](), linq.EntityOf[Gadget](), linq.EntityOf[Author]()); err != nil {
			t.Error(err)
		}
	})
}

func TestAQueryOfAnInvalidTypeFails(t *testing.T) {
	db := fixtures[0].withoutConnection()

	_, _, err := db.Source[NoKey]().ToSQL()

	if err == nil || !strings.Contains(err.Error(), "NoKey has no key") {
		t.Errorf("got %v", err)
	}
}

type BadConfiguration struct{}

func (BadConfiguration) Configure(builder *linq.EntityBuilder[Gadget]) {
	builder.Property(func(g Gadget) any { return g.Parts })
	builder.HasMany(func(g Gadget) linq.OneToMany[Part] { return g.Parts }).HasForeignKey(func(p Part) any { return p.Id })
}

func TestApplyRefusesAConfigurationThatNamesNoColumn(t *testing.T) {
	db := fixtures[0].withoutConnection()

	err := db.Apply(BadConfiguration{})

	if err == nil || !strings.Contains(err.Error(), "Gadget.Parts is a navigation property or is left out, so it has no column") {
		t.Errorf("got %v", err)
	}
}
