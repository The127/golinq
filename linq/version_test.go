package linq_test

import (
	"strings"
	"testing"

	"github.com/The127/golinq/dialect/postgres"
	"github.com/The127/golinq/linq"
	"github.com/The127/golinq/migrate"
)

type taggedAccount struct {
	ID      int
	Owner   string
	Version int `db:",version"`
}

type textVersion struct {
	ID      int
	Version string `db:",version"`
}

type twoVersions struct {
	ID    int
	First int `db:",version"`
	Last  int `db:",version"`
}

type configuredAccount struct {
	ID       int
	Revision int64
}

type configuredAccountConfiguration struct{}

func (configuredAccountConfiguration) Configure(builder *linq.EntityBuilder[configuredAccount]) {
	builder.Property(func(a configuredAccount) any { return a.Revision }).IsVersion()
}

func versionColumn(t *testing.T, db *linq.DB, table string) migrate.Column {
	t.Helper()

	snapshot, err := db.Snapshot()
	if err != nil {
		t.Fatal(err)
	}

	for _, candidate := range snapshot.Tables {
		if candidate.Name != table {
			continue
		}

		for _, column := range candidate.Columns {
			if column.Name == "version" || column.Name == "revision" {
				return column
			}
		}
	}

	t.Fatalf("the snapshot has no version column in %s", table)

	return migrate.Column{}
}

func TestValidateAcceptsAnIntegerVersionField(t *testing.T) {
	// arrange
	db := linq.Open(nil, postgres.Dialect{})

	// act
	err := db.Validate(linq.EntityOf[taggedAccount]())

	// assert
	if err != nil {
		t.Errorf("got %v", err)
	}
}

func TestValidateRefusesAVersionThatIsNotAnInteger(t *testing.T) {
	// arrange
	db := linq.Open(nil, postgres.Dialect{})

	// act
	err := db.Validate(linq.EntityOf[textVersion]())

	// assert
	if err == nil || !strings.Contains(err.Error(), "version") || !strings.Contains(err.Error(), "integer") {
		t.Errorf("got %v, want a problem that names the version and says it must be an integer", err)
	}
}

func TestValidateRefusesTwoVersionFields(t *testing.T) {
	// arrange
	db := linq.Open(nil, postgres.Dialect{})

	// act
	err := db.Validate(linq.EntityOf[twoVersions]())

	// assert
	if err == nil || !strings.Contains(err.Error(), "more than one version") {
		t.Errorf("got %v, want a problem about more than one version field", err)
	}
}

func TestSnapshotHasAnIntegerColumnForTheVersion(t *testing.T) {
	// arrange
	db := linq.Open(nil, postgres.Dialect{})
	db.Entity[taggedAccount]()

	// act
	column := versionColumn(t, db, "tagged_accounts")

	// assert
	if column.Type != migrate.Int || column.Nullable {
		t.Errorf("got %+v, want a NOT NULL int column", column)
	}
}

func TestIsVersionMarksTheFieldOfAConfiguration(t *testing.T) {
	// arrange
	db := linq.Open(nil, postgres.Dialect{})

	// act
	err := db.Apply(configuredAccountConfiguration{})
	if err != nil {
		t.Fatal(err)
	}

	err = db.Validate(linq.EntityOf[configuredAccount]())

	// assert
	if err != nil {
		t.Errorf("got %v", err)
	}

	if column := versionColumn(t, db, "configured_accounts"); column.Type != migrate.BigInt {
		t.Errorf("got %+v, want a bigint column", column)
	}
}
