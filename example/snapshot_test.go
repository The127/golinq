package example

import (
	"database/sql"
	"reflect"
	"strings"
	"testing"
	"time"

	"golinq/dialect/postgres"
	"golinq/linq"
	"golinq/migrate"
)

// Everything has a field of each kind that a column can have.
type Everything struct {
	ID       int
	Flag     bool
	Small    int16
	Big      int64
	Count    uint32
	Real     float32
	Precise  float64
	Name     string `max:"50"`
	Blob     []byte
	At       time.Time
	Maybe    *string
	Nullable sql.NullInt64
	Raw      string `coltype:"jsonb"`
	Token    Token
	Status   string `default:"'new'"`
}

// Token is a UUID like the one of github.com/google/uuid: 16 bytes that know how to be scanned.
type Token [16]byte

func (token *Token) Scan(any) error { return nil }

type nameAtKey struct {
	Name string
	At   time.Time
}

// EverythingConfiguration changes some of what the tags say.
type EverythingConfiguration struct{}

func (EverythingConfiguration) Configure(builder *linq.EntityBuilder[Everything]) {
	builder.Property(func(e Everything) any { return e.Name }).HasMaxLength(80)
	builder.Property(func(e Everything) any { return e.Precise }).HasColumnType("numeric(12,2)")
	builder.Property(func(e Everything) any { return e.Count }).HasDefaultValue(7)
	builder.Property(func(e Everything) any { return e.Status }).HasDefaultValue("it's new")
	builder.Property(func(e Everything) any { return e.At }).HasDefaultValueSQL("now()")
	builder.Property(func(e Everything) any { return e.ID }).ValueGeneratedNever()
	builder.HasIndex(func(e Everything) any { return nameAtKey{Name: e.Name, At: e.At} }).IsUnique()
}

// Ticket is numbered by the program and not by the database.
type Ticket struct {
	Code int `db:"code,key,noidentity"`
}

// Money has a Scan method, so the type of its column can't be told from the Go type.
type Money struct{ Cents int }

func (money *Money) Scan(any) error { return nil }

type Priced struct {
	ID   int
	Cost Money
}

type PricedConfiguration struct{}

func (PricedConfiguration) Configure(builder *linq.EntityBuilder[Priced]) {
	builder.Property(func(p Priced) any { return p.Cost }).HasColumnType("numeric(12,2)")
}

func snapshotOf(t *testing.T, register func(db *linq.DB)) migrate.Snapshot {
	t.Helper()
	db := linq.Open(nil, postgres.Dialect{})
	register(db)
	snapshot, err := db.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func tableNamed(t *testing.T, snapshot migrate.Snapshot, name string) migrate.Table {
	t.Helper()
	for _, table := range snapshot.Tables {
		if table.Name == name {
			return table
		}
	}
	t.Fatalf("there is no table %s in %+v", name, snapshot)
	return migrate.Table{}
}

func TestSnapshotChoosesColumnTypesFromGoTypes(t *testing.T) {
	snapshot := snapshotOf(t, func(db *linq.DB) { db.Entity[Everything]() })

	want := migrate.Table{
		Name: "everythings",
		Columns: []migrate.Column{
			{Name: "id", Type: migrate.Int, Identity: true},
			{Name: "flag", Type: migrate.Bool},
			{Name: "small", Type: migrate.SmallInt},
			{Name: "big", Type: migrate.BigInt},
			{Name: "count", Type: migrate.BigInt},
			{Name: "real", Type: migrate.Float},
			{Name: "precise", Type: migrate.Double},
			{Name: "name", Type: migrate.String, MaxLength: 50},
			{Name: "blob", Type: migrate.Bytes},
			{Name: "at", Type: migrate.Time},
			{Name: "maybe", Type: migrate.String, Nullable: true},
			{Name: "nullable", Type: migrate.BigInt, Nullable: true},
			{Name: "raw", Type: migrate.String, SQLType: "jsonb"},
			{Name: "token", Type: migrate.UUID},
			{Name: "status", Type: migrate.String, Default: "'new'"},
		},
		PrimaryKey: []string{"id"},
	}
	if got := tableNamed(t, snapshot, "everythings"); !reflect.DeepEqual(got, want) {
		t.Errorf("got\n%+v\nwant\n%+v", got, want)
	}
}

func TestSnapshotFollowsTheConfiguration(t *testing.T) {
	snapshot := snapshotOf(t, func(db *linq.DB) {
		if err := db.Apply(EverythingConfiguration{}); err != nil {
			t.Fatal(err)
		}
	})

	table := tableNamed(t, snapshot, "everythings")

	byName := map[string]migrate.Column{}
	for _, column := range table.Columns {
		byName[column.Name] = column
	}
	if byName["name"].MaxLength != 80 || byName["precise"].SQLType != "numeric(12,2)" || byName["id"].Identity {
		t.Errorf("the configuration was not used: %+v", table.Columns)
	}
	wantDefaults := map[string]string{"count": "7", "status": "'it''s new'", "at": "now()"}
	for column, want := range wantDefaults {
		if byName[column].Default != want {
			t.Errorf("the default of %s is %q, want %q", column, byName[column].Default, want)
		}
	}
	wantIndex := migrate.Index{Name: "ix_everythings_name_at", Columns: []string{"name", "at"}, Unique: true}
	if len(table.Indexes) != 1 || !reflect.DeepEqual(table.Indexes[0], wantIndex) {
		t.Errorf("got %+v, want %+v", table.Indexes, wantIndex)
	}
}

func TestSnapshotLetsAKeyOptOutOfIdentity(t *testing.T) {
	snapshot := snapshotOf(t, func(db *linq.DB) { db.Entity[Ticket]() })

	table := tableNamed(t, snapshot, "tickets")

	if len(table.Columns) != 1 || table.Columns[0].Identity || !reflect.DeepEqual(table.PrimaryKey, []string{"code"}) {
		t.Errorf("got %+v", table)
	}
}

func TestSnapshotHasTheForeignKeysOfNavigationProperties(t *testing.T) {
	// Book is not added. Author leads to it.
	snapshot := snapshotOf(t, func(db *linq.DB) { db.Entity[Author]() })

	books := tableNamed(t, snapshot, "books")

	wantKey := migrate.ForeignKey{Name: "fk_books_written_by_authors", Columns: []string{"written_by"}, RefTable: "authors", RefColumns: []string{"code"}}
	wantIndex := migrate.Index{Name: "ix_books_written_by", Columns: []string{"written_by"}}
	if len(books.ForeignKeys) != 1 || !reflect.DeepEqual(books.ForeignKeys[0], wantKey) {
		t.Errorf("got %+v, want %+v", books.ForeignKeys, wantKey)
	}
	if len(books.Indexes) != 1 || !reflect.DeepEqual(books.Indexes[0], wantIndex) {
		t.Errorf("got %+v, want %+v", books.Indexes, wantIndex)
	}
}

func TestSnapshotIsTheSameWhateverTheOrderOfRegistration(t *testing.T) {
	forwards := snapshotOf(t, func(db *linq.DB) { db.Entity[User](); db.Entity[Order](); db.Entity[Author]() })
	backwards := snapshotOf(t, func(db *linq.DB) { db.Entity[Author](); db.Entity[Order](); db.Entity[User]() })

	first, _ := forwards.Marshal()
	second, _ := backwards.Marshal()

	if string(first) != string(second) {
		t.Errorf("the two snapshots differ:\n%s\n%s", first, second)
	}
}

func TestSnapshotRefusesWhatItCannotChoose(t *testing.T) {
	tests := map[string]struct {
		register func(db *linq.DB)
		want     string
	}{
		"a type with a Scan method and no column type": {func(db *linq.DB) { db.Entity[Priced]() }, "the SQL type for example.Money can't be chosen"},
		"two structs in one table": {func(db *linq.DB) {
			db.Entity[Author]()
			if err := db.Apply(WriterConfiguration{}); err != nil {
				panic(err)
			}
			if err := db.Apply(NovelConfiguration{}); err != nil {
				panic(err)
			}
		}, "both map to the table authors"},
		"a struct that is not valid": {func(db *linq.DB) { db.Entity[NoKey]() }, "NoKey has no key"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			db := linq.Open(nil, postgres.Dialect{})
			test.register(db)

			_, err := db.Snapshot()

			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("got %v, want an error with %q", err, test.want)
			}
		})
	}

	t.Run("a column type from the configuration makes it work", func(t *testing.T) {
		snapshot := snapshotOf(t, func(db *linq.DB) {
			if err := db.Apply(PricedConfiguration{}); err != nil {
				t.Fatal(err)
			}
		})

		cost := tableNamed(t, snapshot, "priceds").Columns[1]

		if cost.Name != "cost" || cost.SQLType != "numeric(12,2)" {
			t.Errorf("got %+v", cost)
		}
	})
}

func TestAnIndexOnAFieldThatIsNotMappedIsRefused(t *testing.T) {
	db := linq.Open(nil, postgres.Dialect{})

	err := db.Apply(badIndexConfiguration{})

	if err == nil || !strings.Contains(err.Error(), "Orders is a navigation property or is left out") {
		t.Errorf("got %v", err)
	}
}

type badIndexConfiguration struct{}

func (badIndexConfiguration) Configure(builder *linq.EntityBuilder[User]) {
	builder.HasIndex(func(u User) any { return u.Orders })
}

type Slotted struct {
	ID   int
	Slot Money `coltype:"numeric(12,2)"`
}

type SlottedConfiguration struct{}

func (SlottedConfiguration) Configure(builder *linq.EntityBuilder[Slotted]) {
	builder.Property(func(s Slotted) any { return s.Slot }).HasDefaultValue(Money{Cents: 1})
}

func TestSnapshotRefusesADefaultValueThatItCannotWrite(t *testing.T) {
	db := linq.Open(nil, postgres.Dialect{})
	if err := db.Apply(SlottedConfiguration{}); err == nil || !strings.Contains(err.Error(), "can't be written") {
		t.Errorf("got %v, want a refusal of the default of the type Money", err)
	}
}
