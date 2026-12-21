package linq_test

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"

	"github.com/The127/golinq/dialect/postgres"
	"github.com/The127/golinq/linq"
	"github.com/The127/golinq/linqpq"
	"github.com/The127/golinq/migrate"
)

// withProfiles adds ann (dark, font 12, score 1.5, tags a and b), bob (light, font 20,
// score 2.5, tag c) and cid (dark, font 8, score 3.5, extra with the theme "x").
func withProfiles(t *testing.T, db *linq.DB) {
	t.Helper()

	for _, created := range []*profile{
		{Name: "ann", Settings: preferences{Theme: "dark", Sizes: map[string]int{"font": 12}, Score: 1.5}, Tags: []string{"a", "b"}},
		{Name: "bob", Settings: preferences{Theme: "light", Sizes: map[string]int{"font": 20}, Score: 2.5}, Tags: []string{"c"}},
		{Name: "cid", Settings: preferences{Theme: "dark", Sizes: map[string]int{"font": 8}, Score: 3.5}, Tags: []string{}, Extra: &preferences{Theme: "x"}},
	} {
		saveProfile(t, db, created)
	}
}

func profileNames(profiles []profile) []string {
	names := make([]string, len(profiles))
	for index, found := range profiles {
		names[index] = found.Name
	}

	return names
}

func namesOf(t *testing.T, query linq.Query[profile]) []string {
	t.Helper()

	found, err := query.OrderBy(func(p profile) any { return p.ID }).ToList(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	return profileNames(found)
}

func TestWhereReadsAStringInsideAJSONField(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		withProfiles(t, db)

		got := namesOf(t, db.Source[profile]().Where(func(p profile) bool { return p.Settings.Theme == "dark" }))

		if !slices.Equal(got, []string{"ann", "cid"}) {
			t.Errorf("got %v, want ann and cid", got)
		}
	})
}

func TestWhereReadsANumberInsideAMapOfAJSONField(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		withProfiles(t, db)
		key := "font"

		literal := namesOf(t, db.Source[profile]().Where(func(p profile) bool { return p.Settings.Sizes["font"] > 10 }))
		captured := namesOf(t, db.Source[profile]().Where(func(p profile) bool { return p.Settings.Sizes[key] < 10 }))
		decimal := namesOf(t, db.Source[profile]().Where(func(p profile) bool { return p.Settings.Score > 2 }))

		if !slices.Equal(literal, []string{"ann", "bob"}) || !slices.Equal(captured, []string{"cid"}) || !slices.Equal(decimal, []string{"bob", "cid"}) {
			t.Errorf("got %v, %v and %v", literal, captured, decimal)
		}
	})
}

func TestWhereReadsAnElementOfAJSONArrayAndTheValueBehindAPointer(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		withProfiles(t, db)

		first := namesOf(t, db.Source[profile]().Where(func(p profile) bool { return p.Tags[0] == "a" }))
		behindPointer := namesOf(t, db.Source[profile]().Where(func(p profile) bool { return p.Extra.Theme == "x" }))

		if !slices.Equal(first, []string{"ann"}) || !slices.Equal(behindPointer, []string{"cid"}) {
			t.Errorf("got %v and %v", first, behindPointer)
		}
	})
}

func TestSelectAndOrderByReadInsideAJSONField(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		withProfiles(t, db)

		themes, err := db.Source[profile]().
			OrderByDescending(func(p profile) any { return p.Settings.Sizes["font"] }).
			Select(func(p profile) string { return p.Settings.Theme }).
			ToList(context.Background())

		if err != nil || !slices.Equal(themes, []string{"light", "dark", "dark"}) {
			t.Errorf("got %v and %v, want the themes by font size, from the largest", themes, err)
		}
	})
}

func TestJSONContainsFindsTheRowsThatHoldTheDocument(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		skipOnSQLite(t, "it has no JSON containment")

		withProfiles(t, db)

		withTag := namesOf(t, db.Source[profile]().Where(func(p profile) bool { return linq.JSONContains(p.Tags, []string{"b"}) }))
		withTheme := namesOf(t, db.Source[profile]().Where(func(p profile) bool { return linq.JSONContains(p.Settings, map[string]string{"Theme": "dark"}) }))

		if !slices.Equal(withTag, []string{"ann"}) || !slices.Equal(withTheme, []string{"ann", "cid"}) {
			t.Errorf("got %v and %v", withTag, withTheme)
		}
	})
}

func TestPostgresCanAskForAKeyAndAPath(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		skipOnSQLite(t, "these are PostgreSQL functions")

		if strings.Contains(t.Name(), "mysql") {
			t.Skip("these are PostgreSQL functions")
		}

		withProfiles(t, db)

		hasKey := namesOf(t, db.Source[profile]().Where(func(p profile) bool { return linqpq.JSONHasKey(p.Settings, "Theme") }))
		missing := namesOf(t, db.Source[profile]().Where(func(p profile) bool { return linqpq.JSONHasKey(p.Settings, "Nope") }))
		onPath := namesOf(t, db.Source[profile]().Where(func(p profile) bool { return linqpq.JSONPathExists(p.Settings, "$.Sizes.font ? (@ > 10)") }))

		if len(hasKey) != 3 || len(missing) != 0 || !slices.Equal(onPath, []string{"ann", "bob"}) {
			t.Errorf("got %v, %v and %v", hasKey, missing, onPath)
		}
	})
}

func TestAGINIndexOfAJSONColumnIsCreated(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, _ *linq.DB, conn *sql.DB) {
		skipOnSQLite(t, "GIN indexes are PostgreSQL only")

		if strings.Contains(t.Name(), "mysql") {
			t.Skip("GIN indexes are PostgreSQL only")
		}

		statement, err := postgres.Dialect{}.CreateIndex("profiles", migrate.Index{
			Name: "ix_profiles_settings", Columns: []string{"settings"}, Method: "gin", Operators: map[string]string{"settings": "jsonb_path_ops"},
		})
		if err != nil {
			t.Fatal(err)
		}

		if _, err := conn.Exec(statement); err != nil {
			t.Errorf("%s: %v", statement, err)
		}
	})
}

func TestJSONQueriesWriteThePathAsArguments(t *testing.T) {
	for provider, want := range map[string]string{
		"postgres": `jsonb_extract_path_text("t0"."settings", $1, $2)`,
		"mysql":    "JSON_UNQUOTE(JSON_EXTRACT(`t0`.`settings`, ?))",
	} {
		t.Run(provider, func(t *testing.T) {
			db := linq.Open(nil, sessionDialects[provider])

			statement, arguments, err := db.Source[profile]().Where(func(p profile) bool { return p.Settings.Sizes["a.b"] == 1 || p.Settings.Theme == "x" }).ToSQL()
			if err != nil {
				t.Fatal(err)
			}

			if provider == "postgres" && (!strings.Contains(statement, want) || !strings.Contains(statement, `::bigint`) || arguments[0] != "Sizes" || arguments[1] != "a.b") {
				t.Errorf("got %s and %v", statement, arguments)
			}

			if provider == "mysql" && (!strings.Contains(statement, want) || arguments[0] != `$.Sizes."a.b"`) {
				t.Errorf("got %s and %v", statement, arguments)
			}
		})
	}
}

func TestPostgresFunctionsSayThatMySQLDoesNotHaveThem(t *testing.T) {
	db := linq.Open(nil, sessionDialects["mysql"])

	_, _, err := db.Source[profile]().Where(func(p profile) bool { return linqpq.JSONHasKey(p.Settings, "Theme") }).ToSQL()

	if err == nil || !strings.Contains(err.Error(), "linqpq.JSONHasKey") {
		t.Errorf("got %v, want an error that names linqpq.JSONHasKey", err)
	}
}
