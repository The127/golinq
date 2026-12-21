package linq_test

import (
	"context"
	"database/sql"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/The127/golinq/dialect/postgres"
	"github.com/The127/golinq/internal/dbtest"
	"github.com/The127/golinq/linq"
	"github.com/The127/golinq/linqpq"
	"github.com/The127/golinq/migrate"
)

type crate struct {
	ID     int
	Name   string
	Labels linq.Hstore
	Note   linq.Hstore
}

func onPostgresWithCrates(t *testing.T, test func(t *testing.T, db *linq.DB, conn *sql.DB)) {
	t.Helper()

	conn := dbtest.Isolated(t, "postgres", "linq_hstore").Open(t)

	for _, statement := range []string{
		`CREATE EXTENSION IF NOT EXISTS hstore`,
		`CREATE TABLE crates (id serial PRIMARY KEY, name text NOT NULL, labels hstore NOT NULL, note hstore NULL)`,
	} {
		if _, err := conn.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}

	test(t, linq.Open(conn, postgres.Dialect{}), conn)
}

func addCrates(t *testing.T, db *linq.DB, crates ...*crate) {
	t.Helper()

	session := db.NewSession()
	for _, added := range crates {
		if err := session.Add(added); err != nil {
			t.Fatal(err)
		}
	}

	if err := session.SaveChanges(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func crateNames(t *testing.T, query linq.Query[crate]) []string {
	t.Helper()

	found, err := query.OrderBy(func(c crate) any { return c.ID }).ToList(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	names := make([]string, len(found))
	for index, found := range found {
		names[index] = found.Name
	}

	return names
}

func TestHstoreFieldsAreWrittenAndReadBack(t *testing.T) {
	onPostgresWithCrates(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		addCrates(t, db, &crate{Name: "a", Labels: linq.Hstore{"env": "prod", `we"ird`: `a\b, c=>d`}})

		// act
		found, err := db.Source[crate]().ToList(context.Background())

		// assert
		if err != nil || len(found) != 1 || !maps.Equal(found[0].Labels, linq.Hstore{"env": "prod", `we"ird`: `a\b, c=>d`}) || found[0].Note != nil {
			t.Errorf("got %+v (%v)", found, err)
		}
	})
}

func TestASessionNoticesAChangeInsideAnHstore(t *testing.T) {
	onPostgresWithCrates(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		addCrates(t, db, &crate{Name: "a", Labels: linq.Hstore{"env": "prod"}})

		session := db.NewSession()

		loaded, err := session.Source[crate]().ToList(context.Background())
		if err != nil {
			t.Fatal(err)
		}

		// act
		loaded[0].Labels["env"] = "test"
		saveErr := session.SaveChanges(context.Background())

		// assert
		again, err := db.Source[crate]().ToList(context.Background())
		if saveErr != nil || err != nil || again[0].Labels["env"] != "test" {
			t.Errorf("got %+v (%v and %v)", again, saveErr, err)
		}
	})
}

func TestWhereAsksAnHstoreForAKeyAndAValue(t *testing.T) {
	onPostgresWithCrates(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		addCrates(t, db,
			&crate{Name: "a", Labels: linq.Hstore{"env": "prod", "team": "core"}},
			&crate{Name: "b", Labels: linq.Hstore{"env": "test"}},
			&crate{Name: "c", Labels: linq.Hstore{}},
		)

		// act
		withTeam := crateNames(t, db.Source[crate]().Where(func(c crate) bool { return linqpq.HstoreHasKey(c.Labels, "team") }))
		inProd := crateNames(t, db.Source[crate]().Where(func(c crate) bool { return linqpq.HstoreGet(c.Labels, "env") == "prod" }))
		withoutEnv := crateNames(t, db.Source[crate]().Where(func(c crate) bool { return !linqpq.HstoreHasKey(c.Labels, "env") }))

		contains := crateNames(t, db.Source[crate]().Where(func(c crate) bool { return linqpq.HstoreContains(c.Labels, linq.Hstore{"env": "prod", "team": "core"}) }))
		containsNone := crateNames(t, db.Source[crate]().Where(func(c crate) bool {
			return linqpq.HstoreContains(c.Labels, linq.Hstore{"env": "prod", "team": "other"})
		}))

		// assert
		if !slices.Equal(withTeam, []string{"a"}) || !slices.Equal(inProd, []string{"a"}) || !slices.Equal(withoutEnv, []string{"c"}) {
			t.Errorf("got %v, %v and %v", withTeam, inProd, withoutEnv)
		}

		if !slices.Equal(contains, []string{"a"}) || len(containsNone) != 0 {
			t.Errorf("got %v and %v from the containment", contains, containsNone)
		}
	})
}

func TestAnHstoreColumnIsHstoreInTheSnapshot(t *testing.T) {
	// arrange
	db := linq.Open(nil, sessionDialects["postgres"])
	db.Entity[crate]()

	// act
	snapshot, err := db.Snapshot()

	// assert
	if err != nil {
		t.Fatal(err)
	}

	var labels migrate.Column

	for _, column := range snapshot.Tables[0].Columns {
		if column.Name == "labels" {
			labels = column
		}
	}

	if labels.SQLType != "hstore" || labels.Type != migrate.String || labels.Nullable {
		t.Errorf("got %+v", labels)
	}
}

func TestHstoreFunctionsSayThatMySQLDoesNotHaveThem(t *testing.T) {
	// arrange
	db := linq.Open(nil, sessionDialects["mysql"])

	// act
	_, _, err := db.Source[crate]().Where(func(c crate) bool { return linqpq.HstoreHasKey(c.Labels, "env") }).ToSQL()

	// assert
	if err == nil || !strings.Contains(err.Error(), "linqpq.HstoreHasKey") {
		t.Errorf("got %v, want an error that names linqpq.HstoreHasKey", err)
	}
}

func TestAGINIndexOfAnHstoreColumnIsCreated(t *testing.T) {
	onPostgresWithCrates(t, func(t *testing.T, _ *linq.DB, conn *sql.DB) {
		// arrange
		statement, err := postgres.Dialect{}.CreateIndex("crates", migrate.Index{Name: "ix_crates_labels", Columns: []string{"labels"}, Method: "gin"})
		if err != nil {
			t.Fatal(err)
		}

		// act
		_, err = conn.Exec(statement)

		// assert
		if err != nil {
			t.Errorf("%s: %v", statement, err)
		}
	})
}

func TestExecuteUpdateSetsAnHstoreField(t *testing.T) {
	onPostgresWithCrates(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		addCrates(t, db, &crate{Name: "a", Labels: linq.Hstore{"env": "prod"}}, &crate{Name: "b", Labels: linq.Hstore{"env": "test"}})

		labels := linq.Hstore{"env": "staging", "team": "core"}

		// act
		changed, err := db.Source[crate]().
			Where(func(c crate) bool { return c.Name == "a" }).
			ExecuteUpdate(context.Background(), func(c crate) crate { return crate{Labels: labels} })

		// assert
		found := crateNames(t, db.Source[crate]().Where(func(c crate) bool { return linqpq.HstoreGet(c.Labels, "env") == "staging" }))
		if err != nil || changed != 1 || !slices.Equal(found, []string{"a"}) {
			t.Errorf("got %d (%v) and %v", changed, err, found)
		}
	})
}
