package example

import (
	"database/sql"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/The127/golinq/dialect/postgres"
	"github.com/The127/golinq/linq"
	"github.com/The127/golinq/migrate"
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

// Post has indexes from tags. The fields that share a name are one index.
type Post struct {
	ID      int
	Title   string    `index:"ix_posts_search,unique"`
	Created time.Time `index:"ix_posts_search,desc"`
	Slug    string    `index:",method=hash"`
	Author  int
}

type PostConfiguration struct{}

func (PostConfiguration) Configure(builder *linq.EntityBuilder[Post]) {
	builder.HasIndex(func(p Post) any { return p.Title }).
		HasDatabaseName("ix_posts_title_pattern").
		HasMethod("btree").
		HasOperators("text_pattern_ops").
		IncludeProperties(func(p Post) any { return postIncluded{Author: p.Author, Created: p.Created} }).
		HasFilter("author > 0").
		AreNullsDistinct(false)
	builder.HasIndex(func(p Post) any { return postByAuthorAndSlug{Author: p.Author, Slug: p.Slug} }).IsDescending(true, false)
}

type postIncluded struct {
	Author  int
	Created time.Time
}

type postByAuthorAndSlug struct {
	Author int
	Slug   string
}

func indexNamed(t *testing.T, table migrate.Table, name string) migrate.Index {
	t.Helper()

	for _, index := range table.Indexes {
		if index.Name == name {
			return index
		}
	}

	t.Fatalf("there is no index %s in %+v", name, table.Indexes)

	return migrate.Index{}
}

func TestSnapshotHasTheIndexesOfTags(t *testing.T) {
	snapshot := snapshotOf(t, func(db *linq.DB) { db.Entity[Post]() })

	table := tableNamed(t, snapshot, "posts")

	search := indexNamed(t, table, "ix_posts_search")
	wantSearch := migrate.Index{Name: "ix_posts_search", Columns: []string{"title", "created"}, Unique: true, Descending: []string{"created"}}
	wantSlug := migrate.Index{Name: "ix_posts_slug", Columns: []string{"slug"}, Method: "hash"}

	if !reflect.DeepEqual(search, wantSearch) || !reflect.DeepEqual(indexNamed(t, table, "ix_posts_slug"), wantSlug) {
		t.Errorf("got %+v and %+v, want %+v and %+v", search, indexNamed(t, table, "ix_posts_slug"), wantSearch, wantSlug)
	}
}

func TestSnapshotHasTheIndexOptionsOfTheConfiguration(t *testing.T) {
	snapshot := snapshotOf(t, func(db *linq.DB) {
		if err := db.Apply(PostConfiguration{}); err != nil {
			t.Fatal(err)
		}
	})

	table := tableNamed(t, snapshot, "posts")

	pattern := indexNamed(t, table, "ix_posts_title_pattern")
	wantPattern := migrate.Index{
		Name: "ix_posts_title_pattern", Columns: []string{"title"}, Method: "btree", Operators: map[string]string{"title": "text_pattern_ops"},
		Include: []string{"author", "created"}, Filter: "author > 0", NullsNotDistinct: true,
	}
	byAuthor := indexNamed(t, table, "ix_posts_author_slug")

	if !reflect.DeepEqual(pattern, wantPattern) || !reflect.DeepEqual(byAuthor.Descending, []string{"author"}) {
		t.Errorf("got %+v and %+v, want %+v and the author sorted descending", pattern, byAuthor, wantPattern)
	}
}

type TooSortedConfiguration struct{}

func (TooSortedConfiguration) Configure(builder *linq.EntityBuilder[Post]) {
	builder.HasIndex(func(p Post) any { return p.Title }).IsDescending(true, true)
}

func TestSnapshotRefusesMoreSortOrdersThanFields(t *testing.T) {
	db := linq.Open(nil, postgres.Dialect{})
	if err := db.Apply(TooSortedConfiguration{}); err != nil {
		t.Fatal(err)
	}

	if _, err := db.Snapshot(); err == nil || !strings.Contains(err.Error(), "more IsDescending or HasOperators values than fields") {
		t.Errorf("got %v", err)
	}
}

// Chapter has a partial index that starts with its foreign key. It only has some rows, so the foreign key gets an index of its own.
type Chapter struct {
	ID       int
	Title    string
	Volume   linq.ManyToOne[Volume] `fk:"VolumeID"`
	VolumeID int
}

type Volume struct {
	ID       int
	Chapters linq.OneToMany[Chapter] `fk:"VolumeID"`
}

type ChapterConfiguration struct{}

func (ChapterConfiguration) Configure(builder *linq.EntityBuilder[Chapter]) {
	builder.HasIndex(func(c Chapter) any { return c.VolumeID }).HasDatabaseName("ix_chapters_published").HasFilter("title <> ''")
}

func TestAPartialIndexDoesNotStandInForTheIndexOfAForeignKey(t *testing.T) {
	snapshot := snapshotOf(t, func(db *linq.DB) {
		if err := db.Apply(ChapterConfiguration{}); err != nil {
			t.Fatal(err)
		}
	})

	names := []string{}
	for _, index := range tableNamed(t, snapshot, "chapters").Indexes {
		names = append(names, index.Name)
	}

	want := []string{"ix_chapters_published", "ix_chapters_volume_id"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("got %v, want %v", names, want)
	}
}

// Crew names its foreign key with a tag on the OneToMany side.
type Crew struct {
	ID      int
	Sailors linq.OneToMany[Sailor] `constraint:"fk_sailors_in_crew"`
}

type Sailor struct {
	ID     int
	CrewID int
	Crew   linq.ManyToOne[Crew]
}

// Dock and Boat name the foreign key in a configuration.
type Dock struct {
	ID    int
	Boats linq.OneToMany[Boat]
}

type Boat struct {
	ID     int
	DockID int
	Dock   linq.ManyToOne[Dock]
}

type BoatConfiguration struct{}

func (BoatConfiguration) Configure(builder *linq.EntityBuilder[Boat]) {
	builder.HasOne(func(b Boat) linq.ManyToOne[Dock] { return b.Dock }).HasConstraintName("fk_boat_at_dock")
}

// Squad and Soldier name the one foreign key differently on each side.
type Squad struct {
	ID       int
	Soldiers linq.OneToMany[Soldier] `constraint:"fk_one"`
}

type Soldier struct {
	ID      int
	SquadID int
	Squad   linq.ManyToOne[Squad] `constraint:"fk_two"`
}

type Pier struct{ ID int }

type PierConfiguration struct{}

func (PierConfiguration) Configure(builder *linq.EntityBuilder[Pier]) {
	builder.HasPrimaryKeyName("pk_pier")
}

func TestSnapshotUsesTheNameOfAForeignKeyThatTheModelGives(t *testing.T) {
	tests := map[string]struct {
		register func(db *linq.DB)
		table    string
		want     string
	}{
		"a tag on the collection":      {func(db *linq.DB) { db.Entity[Crew]() }, "sailors", "fk_sailors_in_crew"},
		"a configuration on the field": {func(db *linq.DB) { _ = db.Apply(BoatConfiguration{}); db.Entity[Dock]() }, "boats", "fk_boat_at_dock"},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			table := tableNamed(t, snapshotOf(t, test.register), test.table)

			if len(table.ForeignKeys) != 1 || table.ForeignKeys[0].Name != test.want {
				t.Errorf("got %+v, want the name %s", table.ForeignKeys, test.want)
			}
		})
	}
}

func TestSnapshotRefusesTwoNamesForOneForeignKey(t *testing.T) {
	db := linq.Open(nil, postgres.Dialect{})
	db.Entity[Squad]()

	if _, err := db.Snapshot(); err == nil || !strings.Contains(err.Error(), `named "fk_one" on one side and "fk_two" on the other`) {
		t.Errorf("got %v", err)
	}
}

func TestSnapshotNamesThePrimaryKeyWhenTheModelOrTheStrategyDoes(t *testing.T) {
	named := snapshotOf(t, func(db *linq.DB) { _ = db.Apply(PierConfiguration{}) })
	byStrategy := linq.Open(nil, postgres.Dialect{}, linq.WithNamingStrategy(linq.Naming{NamePrimaryKeys: true}))
	byStrategy.Entity[Dock]()
	conventional, err := byStrategy.Snapshot()
	plain := snapshotOf(t, func(db *linq.DB) { db.Entity[Author]() })

	got := []string{tableNamed(t, named, "piers").PrimaryKeyName, tableNamed(t, conventional, "docks").PrimaryKeyName, tableNamed(t, plain, "authors").PrimaryKeyName}
	if err != nil || !reflect.DeepEqual(got, []string{"pk_pier", "pk_docks", ""}) {
		t.Errorf("got %q and %v", got, err)
	}
}

type upperConstraints struct{ linq.Naming }

func (upperConstraints) PrimaryKeyName(table string) string { return "PK_" + strings.ToUpper(table) }
func (upperConstraints) ForeignKeyName(table string, _ []string, referencedTable string) string {
	return "FK_" + strings.ToUpper(table) + "_" + strings.ToUpper(referencedTable)
}
func (upperConstraints) IndexName(table string, columns []string) string {
	return "IX_" + strings.ToUpper(table) + "_" + strings.ToUpper(strings.Join(columns, "_"))
}

func TestAStrategyOfYourOwnNamesTheConstraints(t *testing.T) {
	db := linq.Open(nil, postgres.Dialect{}, linq.WithNamingStrategy(upperConstraints{}))
	db.Entity[Boat]()

	snapshot, err := db.Snapshot()
	boats := tableNamed(t, snapshot, "boats")

	if err != nil || boats.PrimaryKeyName != "PK_BOATS" || boats.ForeignKeys[0].Name != "FK_BOATS_DOCKS" || boats.Indexes[0].Name != "IX_BOATS_DOCK_ID" {
		t.Errorf("got %+v and %v", boats, err)
	}
}

// Passenger has CHECK constraints, one written as a function and one as SQL.
type Passenger struct {
	ID    int
	Age   int
	Name  string
	Fare  float64
	Group Money `coltype:"numeric(12,2)"`
}

type PassengerConfiguration struct{}

func (PassengerConfiguration) Configure(builder *linq.EntityBuilder[Passenger]) {
	oldest := 150

	builder.HasCheckConstraint("ck_passengers_age", func(p Passenger) bool { return p.Age >= 0 && p.Age < oldest })
	builder.HasCheckConstraint("ck_passengers_name", func(p Passenger) bool { return p.Name != "" && p.Fare > 0.5 })
	builder.HasCheckConstraintSQL("ck_passengers_fare", "{{fare}} <= 1000")
}

type UnwritableCheckConfiguration struct{}

func (UnwritableCheckConfiguration) Configure(builder *linq.EntityBuilder[Passenger]) {
	limit := Money{Cents: 5}

	builder.HasCheckConstraint("ck_passengers_group", func(p Passenger) bool { return p.Group == limit })
}

type UnnamedCheckConfiguration struct{}

func (UnnamedCheckConfiguration) Configure(builder *linq.EntityBuilder[Passenger]) {
	builder.HasCheckConstraintSQL("", "1 = 1")
}

func TestSnapshotHasTheChecksOfTheModel(t *testing.T) {
	snapshot := snapshotOf(t, func(db *linq.DB) {
		if err := db.Apply(PassengerConfiguration{}); err != nil {
			t.Fatal(err)
		}
	})

	got := map[string]string{}
	for _, check := range tableNamed(t, snapshot, "passengers").Checks {
		got[check.Name] = check.Expression
	}

	want := map[string]string{
		"ck_passengers_age":  "(({{age}} >= 0) AND ({{age}} < 150))",
		"ck_passengers_name": "(({{name}} <> '') AND ({{fare}} > 0.5))",
		"ck_passengers_fare": "{{fare}} <= 1000",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestSnapshotRefusesACheckThatItCannotWrite(t *testing.T) {
	db := linq.Open(nil, postgres.Dialect{})
	if err := db.Apply(UnwritableCheckConfiguration{}); err != nil {
		t.Fatal(err)
	}

	if _, err := db.Snapshot(); err == nil || !strings.Contains(err.Error(), "ck_passengers_group") {
		t.Errorf("got %v, want an error that names the check", err)
	}
}

func TestAConfigurationRefusesACheckWithoutAName(t *testing.T) {
	db := linq.Open(nil, postgres.Dialect{})

	if err := db.Apply(UnnamedCheckConfiguration{}); err == nil || !strings.Contains(err.Error(), "needs a name") {
		t.Errorf("got %v", err)
	}
}

// Note stores a map as JSON, and a slice that can be missing.
type Note struct {
	ID    int
	Data  map[string]int `db:",json"`
	Links *[]string      `db:",json"`
}

func TestSnapshotMakesAJSONColumnOfAJSONField(t *testing.T) {
	snapshot := snapshotOf(t, func(db *linq.DB) { db.Entity[Note]() })

	want := migrate.Table{
		Name: "notes",
		Columns: []migrate.Column{
			{Name: "id", Type: migrate.Int, Identity: true},
			{Name: "data", Type: migrate.JSON},
			{Name: "links", Type: migrate.JSON, Nullable: true},
		},
		PrimaryKey: []string{"id"},
	}
	if got := tableNamed(t, snapshot, "notes"); !reflect.DeepEqual(got, want) {
		t.Errorf("got\n%+v\nwant\n%+v", got, want)
	}
}
