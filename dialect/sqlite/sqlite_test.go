package sqlite_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/The127/golinq/dialect/sqlite"
	"github.com/The127/golinq/linq"
	"github.com/The127/golinq/migrate"
)

func TestClassifyErrorReadsTheMessage(t *testing.T) {
	tests := map[string]struct {
		message string
		want    linq.Failure
	}{
		"unique":      {"constraint failed: UNIQUE constraint failed: seats.label (2067)", linq.Failure{Kind: linq.UniqueViolation, Table: "seats", Column: "label"}},
		"two columns": {"UNIQUE constraint failed: seats.row, seats.number", linq.Failure{Kind: linq.UniqueViolation, Table: "seats", Column: "row, number"}},
		"primary key": {"PRIMARY KEY constraint failed: seats.id", linq.Failure{Kind: linq.UniqueViolation, Table: "seats", Column: "id"}},
		"foreign key": {"FOREIGN KEY constraint failed (787)", linq.Failure{Kind: linq.ForeignKeyViolation}},
		"not null":    {"NOT NULL constraint failed: seats.note (1299)", linq.Failure{Kind: linq.NotNullViolation, Table: "seats", Column: "note"}},
		"check":       {"CHECK constraint failed: ck_seats_label (275)", linq.Failure{Kind: linq.CheckViolation, Constraint: "ck_seats_label"}},
		"locked":      {"database is locked (5)", linq.Failure{Kind: linq.LockTimeout}},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			// act
			got, known := sqlite.Dialect{}.ClassifyError(errors.New(test.message))

			// assert
			if !known || got != test.want {
				t.Errorf("got %+v and %v, want %+v", got, known, test.want)
			}
		})
	}
}

func TestClassifyErrorIgnoresOtherErrors(t *testing.T) {
	for _, err := range []error{nil, errors.New("no such table: seats")} {
		if _, known := (sqlite.Dialect{}).ClassifyError(err); known {
			t.Errorf("%v should not be known", err)
		}
	}
}

func TestPagingNeedsALimitForAnOffset(t *testing.T) {
	two, five := 2, 5

	tests := map[string]struct {
		take, skip *int
		want       string
	}{
		"none":      {nil, nil, ""},
		"take":      {&two, nil, " LIMIT 2"},
		"skip":      {nil, &five, " LIMIT -1 OFFSET 5"},
		"take skip": {&two, &five, " LIMIT 2 OFFSET 5"},
	}

	for name, test := range tests {
		if got := (sqlite.Dialect{}).Paging(test.take, test.skip); got != test.want {
			t.Errorf("%s: got %q, want %q", name, got, test.want)
		}
	}
}

func TestSmallSyntax(t *testing.T) {
	dialect := sqlite.Dialect{}

	if got := dialect.QuoteIdentifier(`a"b`); got != `"a""b"` {
		t.Errorf("quote: %s", got)
	}

	if got := dialect.Returning("id", "version"); got != ` RETURNING "id", "version"` {
		t.Errorf("returning: %s", got)
	}

	if dialect.Placeholder(3) != "?" || dialect.Concat("a", "b") != "(a || b)" || dialect.IntegerDivide("a", "b") != "(a / b)" {
		t.Error("placeholder, concat or division is wrong")
	}
}

func TestJSONValueReadsWithJSONExtract(t *testing.T) {
	path := []linq.JSONPathElement{{Key: "sizes"}, {IsIndex: true, Index: 1}}
	bind := func(value any) string { return "?" }

	tests := map[linq.JSONLeaf]string{
		linq.JSONLeafInteger: `CAST(json_extract("c", ?) AS INTEGER)`,
		linq.JSONLeafFloat:   `CAST(json_extract("c", ?) AS REAL)`,
		linq.JSONLeafString:  `json_extract("c", ?)`,
	}

	for leaf, want := range tests {
		if got := (sqlite.Dialect{}).JSONValue(`"c"`, path, leaf, bind); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

func TestStatementsPutConstraintsInsideCreateTable(t *testing.T) {
	// arrange
	operations := []migrate.Operation{
		&migrate.CreateTable{Name: "rooms", Columns: []migrate.Column{{Name: "id", Type: migrate.Int, Identity: true}}, PrimaryKey: []string{"id"}},
		&migrate.CreateTable{Name: "seats", Columns: []migrate.Column{{Name: "room_id", Type: migrate.Int}}},
		&migrate.AddForeignKey{Table: "seats", ForeignKey: migrate.ForeignKey{Name: "fk_seats_room", Columns: []string{"room_id"}, RefTable: "rooms", RefColumns: []string{"id"}}},
		&migrate.AddCheck{Table: "seats", Check: migrate.Check{Name: "ck_seats", Expression: "{{room_id}} > 0"}},
	}

	// act
	statements, err := migrate.Statements(sqlite.Dialect{}, operations)

	// assert
	if err != nil || len(statements) != 2 {
		t.Fatalf("got %v and %v", statements, err)
	}

	for _, want := range []string{`CONSTRAINT "fk_seats_room" FOREIGN KEY ("room_id") REFERENCES "rooms" ("id")`, `CONSTRAINT "ck_seats" CHECK ("room_id" > 0)`} {
		if !strings.Contains(statements[1], want) {
			t.Errorf("%s is missing in\n%s", want, statements[1])
		}
	}
}

func TestStatementsRefuseWhatSQLiteCannotDo(t *testing.T) {
	tests := map[string]migrate.Operation{
		"foreign key on a table that exists": &migrate.AddForeignKey{Table: "seats", ForeignKey: migrate.ForeignKey{Name: "fk"}},
		"check on a table that exists":       &migrate.AddCheck{Table: "seats", Check: migrate.Check{Name: "ck"}},
		"drop a foreign key":                 &migrate.DropForeignKey{Table: "seats", Name: "fk"},
		"drop a check":                       &migrate.DropCheck{Table: "seats", Name: "ck"},
		"change a type":                      &migrate.AlterColumn{Table: "seats", Old: migrate.Column{Name: "n", Type: migrate.Int}, New: migrate.Column{Name: "n", Type: migrate.String}},
	}

	for name, operation := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := migrate.Statements(sqlite.Dialect{}, []migrate.Operation{operation}); err == nil {
				t.Error("want an error")
			}
		})
	}
}

func TestStatementsSkipWhatTheTableTakesAlong(t *testing.T) {
	// arrange
	operations := []migrate.Operation{
		&migrate.DropForeignKey{Table: "seats", Name: "fk"},
		&migrate.DropCheck{Table: "seats", Name: "ck"},
		&migrate.DropTable{Name: "seats"},
	}

	// act
	statements, err := migrate.Statements(sqlite.Dialect{}, operations)

	// assert
	if err != nil || len(statements) != 1 || statements[0] != `DROP TABLE "seats"` {
		t.Errorf("got %v and %v", statements, err)
	}
}

func TestMakingATextLongerChangesNothing(t *testing.T) {
	// arrange
	alter := &migrate.AlterColumn{Table: "seats", Old: migrate.Column{Name: "n", Type: migrate.String, MaxLength: 40}, New: migrate.Column{Name: "n", Type: migrate.String, MaxLength: 60}}

	// act
	statements, err := migrate.Statements(sqlite.Dialect{}, []migrate.Operation{alter})

	// assert
	if err != nil || len(statements) != 0 {
		t.Errorf("got %v and %v", statements, err)
	}
}

func TestColumnDefinition(t *testing.T) {
	tests := map[string]struct {
		column migrate.Column
		want   string
	}{
		"identity": {migrate.Column{Type: migrate.BigInt, Identity: true}, "integer NOT NULL"},
		"default":  {migrate.Column{Type: migrate.String, Default: "'new'"}, "text NOT NULL DEFAULT ('new')"},
		"nullable": {migrate.Column{Type: migrate.Time, Nullable: true}, "datetime NULL"},
		"json":     {migrate.Column{Type: migrate.JSON}, "text NOT NULL"},
		"own type": {migrate.Column{Type: migrate.String, SQLType: "varchar(9)"}, "varchar(9) NOT NULL"},
	}

	for name, test := range tests {
		got, err := sqlite.Dialect{}.ColumnDefinition(test.column)
		if err != nil || got != test.want {
			t.Errorf("%s: got %q and %v, want %q", name, got, err, test.want)
		}
	}

	if _, err := (sqlite.Dialect{}).ColumnDefinition(migrate.Column{Type: "nope"}); err == nil {
		t.Error("an unknown type should be an error")
	}
}

func TestCreateIndexRefusesWhatSQLiteHasNot(t *testing.T) {
	// act
	statement, err := sqlite.Dialect{}.CreateIndex("seats", migrate.Index{Name: "ix", Columns: []string{"a", "b"}, Unique: true, Descending: []string{"b"}, Filter: "a > 0"})

	// assert
	if want := `CREATE UNIQUE INDEX "ix" ON "seats" ("a", "b" DESC) WHERE a > 0`; err != nil || statement != want {
		t.Errorf("got %q and %v, want %q", statement, err, want)
	}

	for _, index := range []migrate.Index{{Method: "gin"}, {Operators: map[string]string{"a": "x"}}, {Include: []string{"a"}}, {NullsNotDistinct: true}} {
		if _, err := (sqlite.Dialect{}).CreateIndex("seats", index); err == nil {
			t.Errorf("%+v should be refused", index)
		}
	}
}
