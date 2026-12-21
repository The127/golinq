package linq_test

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/The127/golinq/linq"
	"github.com/The127/golinq/migrate"
)

// region is found by its Code, which no other region has. The stores point to the Code, not to the ID.
type region struct {
	ID     int
	Code   string `altkey:""`
	Name   string
	Stores linq.OneToMany[store] `fk:"RegionCode" principal:"Code"`
}

type store struct {
	ID         int
	RegionCode string
	Name       string
	Region     linq.ManyToOne[region] `fk:"RegionCode" principal:"Code"`
}

// withRegions has the regions N (north) and S (south), and the stores a and b in N and c in S.
func withRegions(t *testing.T, conn *sql.DB) {
	t.Helper()

	for _, statement := range []string{
		`INSERT INTO regions (code, name) VALUES ('N', 'north'), ('S', 'south')`,
		`INSERT INTO stores (region_code, name) VALUES ('N', 'a'), ('N', 'b'), ('S', 'c')`,
	} {
		if _, err := conn.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
}

func TestIncludeLoadsRowsThatPointToAnAlternateKey(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		withRegions(t, conn)

		regions, err := db.NewSession().Source[region]().Include(func(r region) any { return r.Stores }).OrderBy(func(r region) any { return r.ID }).ToList(context.Background())
		stores, storesError := db.Source[store]().Include(func(s store) any { return s.Region }).OrderBy(func(s store) any { return s.ID }).ToList(context.Background())

		if err != nil || storesError != nil || len(regions) != 2 || len(regions[0].Stores.Rows) != 2 || len(regions[1].Stores.Rows) != 1 ||
			len(stores) != 3 || stores[2].Region.Row == nil || stores[2].Region.Row.Name != "south" {
			t.Errorf("got %v (%v) and %v (%v)", regions, err, stores, storesError)
		}
	})
}

func TestALambdaFollowsAReferenceToAnAlternateKey(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		withRegions(t, conn)

		southern, err := db.Source[store]().Where(func(s store) bool { return s.Region.Row.Name == "south" }).Select(func(s store) string { return s.Name }).ToList(context.Background())
		withStore, withError := db.Source[region]().Where(func(r region) bool { return r.Stores.Where(func(s store) bool { return s.Name == "c" }).Any() }).
			Select(func(r region) string { return r.Name }).ToList(context.Background())
		counted, countError := db.Source[region]().Where(func(r region) bool { return r.Stores.Count() == 2 }).Select(func(r region) string { return r.Name }).ToList(context.Background())

		if err != nil || !slices.Equal(southern, []string{"c"}) || withError != nil || !slices.Equal(withStore, []string{"south"}) || countError != nil || !slices.Equal(counted, []string{"north"}) {
			t.Errorf("got %v (%v), %v (%v) and %v (%v)", southern, err, withStore, withError, counted, countError)
		}
	})
}

func TestASessionWritesTheAlternateKeyIntoTheForeignKey(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		withRegions(t, conn)

		session := db.NewSession()
		east := &region{Code: "E", Name: "east"}
		first, second := &store{Name: "d"}, &store{Name: "e"}
		east.Stores.Rows = []*store{first, second}

		if err := session.Add(east); err != nil {
			t.Fatal(err)
		}

		saveError := session.SaveChanges(context.Background())

		// Moving a store to another region changes its foreign key to the code of the new one.
		south, _ := session.Source[region]().Include(func(r region) any { return r.Stores }).Where(func(r region) bool { return r.Code == "S" }).First(context.Background())
		east.Stores.Rows = east.Stores.Rows[:1]
		south.Stores.Rows = append(south.Stores.Rows, second)
		moveError := session.SaveChanges(context.Background())

		var codes []string

		rows, _ := conn.Query(`SELECT region_code FROM stores WHERE name IN ('d', 'e') ORDER BY name`)
		defer rows.Close()

		for rows.Next() {
			var code string
			_ = rows.Scan(&code)
			codes = append(codes, code)
		}

		if saveError != nil || moveError != nil || first.RegionCode != "E" || !slices.Equal(codes, []string{"E", "S"}) {
			t.Errorf("got %v and %v, %q and %v", saveError, moveError, first.RegionCode, codes)
		}
	})
}

var errDuplicateCode = errors.New("the code is taken")

type codedRegionConfiguration struct{}

func (codedRegionConfiguration) Configure(builder *linq.EntityBuilder[region]) {
	builder.HasAlternateKey(func(r region) any { return r.Code }).WithError(errDuplicateCode)
}

func TestADuplicateAlternateKeyBecomesAnError(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		withRegions(t, conn)

		if err := db.Apply(codedRegionConfiguration{}); err != nil {
			t.Fatal(err)
		}

		session := db.NewSession()
		_ = session.Add(&region{Code: "N", Name: "again"})

		err := session.SaveChanges(context.Background())

		if !errors.Is(err, errDuplicateCode) || !errors.Is(err, linq.ErrUniqueViolation) {
			t.Errorf("got %v", err)
		}
	})
}

func TestTheSnapshotHasAUniqueConstraintAndAForeignKeyToTheAlternateKey(t *testing.T) {
	db := linq.Open(nil, sessionDialects["postgres"])
	db.Entity[region]()
	db.Entity[store]()

	snapshot, err := db.Snapshot()
	if err != nil {
		t.Fatal(err)
	}

	var regions, stores migrate.Table

	for _, table := range snapshot.Tables {
		switch table.Name {
		case "regions":
			regions = table
		case "stores":
			stores = table
		}
	}

	unique := slices.ContainsFunc(regions.Indexes, func(index migrate.Index) bool {
		return index.Unique && slices.Equal(index.Columns, []string{"code"}) && strings.HasPrefix(index.Name, "ak_")
	})
	pointsAtCode := len(stores.ForeignKeys) == 1 && slices.Equal(stores.ForeignKeys[0].RefColumns, []string{"code"})

	if err != nil || !unique || !pointsAtCode {
		t.Errorf("got %+v and %+v, want a unique ak_ index on code and a foreign key to it", regions.Indexes, stores.ForeignKeys)
	}
}

type orphanPrincipal struct {
	ID    int
	Items linq.OneToMany[orphanItem] `fk:"OwnerName" principal:"Name"`
	Name  string
}

type orphanItem struct {
	ID        int
	OwnerName string
}

func TestAPrincipalKeyThatIsNotAnAlternateKeyIsRefused(t *testing.T) {
	db := linq.Open(nil, sessionDialects["postgres"])

	_, _, err := db.Source[orphanPrincipal]().Where(func(o orphanPrincipal) bool { return o.Items.Any() }).ToSQL()

	if err == nil || !strings.Contains(err.Error(), "alternate key") {
		t.Errorf("got %v, want an error that says Name is not an alternate key", err)
	}
}

type lane struct {
	ID      int
	Number  string
	Parcels linq.OneToMany[parcel]
}

type parcel struct {
	ID         int
	LaneNumber string
	Lane       linq.ManyToOne[lane]
}

type laneConfiguration struct{}

func (laneConfiguration) Configure(builder *linq.EntityBuilder[lane]) {
	builder.HasAlternateKey(func(l lane) any { return l.Number })
	builder.HasMany(func(l lane) linq.OneToMany[parcel] { return l.Parcels }).
		HasForeignKey(func(p parcel) any { return p.LaneNumber }).
		HasPrincipalKey(func(l lane) any { return l.Number })
}

type parcelConfiguration struct{}

func (parcelConfiguration) Configure(builder *linq.EntityBuilder[parcel]) {
	builder.HasOne(func(p parcel) linq.ManyToOne[lane] { return p.Lane }).
		HasForeignKey(func(p parcel) any { return p.LaneNumber }).
		HasPrincipalKey(func(l lane) any { return l.Number })
}

func TestAPrincipalKeyCanBeConfigured(t *testing.T) {
	db := linq.Open(nil, sessionDialects["postgres"])
	if err := db.Apply(laneConfiguration{}); err != nil {
		t.Fatal(err)
	}

	if err := db.Apply(parcelConfiguration{}); err != nil {
		t.Fatal(err)
	}

	snapshot, err := db.Snapshot()
	if err != nil {
		t.Fatal(err)
	}

	var parcels migrate.Table

	for _, table := range snapshot.Tables {
		if table.Name == "parcels" {
			parcels = table
		}
	}

	if len(parcels.ForeignKeys) != 1 || !slices.Equal(parcels.ForeignKeys[0].RefColumns, []string{"number"}) || !slices.Equal(parcels.ForeignKeys[0].Columns, []string{"lane_number"}) {
		t.Errorf("got %+v, want a foreign key from lane_number to number", parcels.ForeignKeys)
	}
}
