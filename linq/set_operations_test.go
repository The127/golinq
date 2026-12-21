package linq_test

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"

	"github.com/The127/golinq/linq"
)

// The accounts of onEveryDatabase are ann (balance 100) and bob (balance 50).

func accountOwners(t *testing.T, query linq.Query[account]) []string {
	t.Helper()

	found, err := query.OrderBy(func(a account) any { return a.Owner }).ToList(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	owners := make([]string, len(found))
	for index, found := range found {
		owners[index] = found.Owner
	}

	return owners
}

func TestUnionHasEachRowOnce(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		owners := accountOwners(t, db.Source[account]().
			Where(func(a account) bool { return a.Balance > 60 }).
			Union(db.Source[account]().Where(func(a account) bool { return a.Owner != "nobody" })))

		// assert
		if !slices.Equal(owners, []string{"ann", "bob"}) {
			t.Errorf("got %v", owners)
		}
	})
}

func TestConcatKeepsDuplicates(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		owners := accountOwners(t, db.Source[account]().
			Where(func(a account) bool { return a.Balance > 60 }).
			Concat(db.Source[account]().Where(func(a account) bool { return a.Owner == "ann" })))

		// assert
		if !slices.Equal(owners, []string{"ann", "ann"}) {
			t.Errorf("got %v", owners)
		}
	})
}

func TestIntersectHasTheRowsOfBothSides(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		owners := accountOwners(t, db.Source[account]().
			Where(func(a account) bool { return a.Balance > 10 }).
			Intersect(db.Source[account]().Where(func(a account) bool { return a.Balance > 60 })))

		// assert
		if !slices.Equal(owners, []string{"ann"}) {
			t.Errorf("got %v", owners)
		}
	})
}

func TestExceptHasTheRowsOfTheFirstSideOnly(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		owners := accountOwners(t, db.Source[account]().
			Except(db.Source[account]().Where(func(a account) bool { return a.Balance > 60 })))

		// assert
		if !slices.Equal(owners, []string{"bob"}) {
			t.Errorf("got %v", owners)
		}
	})
}

func TestAQueryGoesOnAfterAUnion(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		both := db.Source[account]().
			Where(func(a account) bool { return a.Owner == "ann" }).
			Union(db.Source[account]().Where(func(a account) bool { return a.Owner == "bob" }))
		ctx := context.Background()

		// act
		cheapest, err := both.OrderBy(func(a account) any { return a.Balance }).Take(1).ToList(ctx)
		rich, richErr := both.Where(func(a account) bool { return a.Balance > 60 }).CountRows(ctx)
		exists, existsErr := both.Where(func(a account) bool { return a.Balance > 1000 }).Exists(ctx)

		// assert
		if err != nil || len(cheapest) != 1 || cheapest[0].Owner != "bob" || richErr != nil || rich != 1 || existsErr != nil || exists {
			t.Errorf("got %+v (%v), %d (%v) and %v (%v)", cheapest, err, rich, richErr, exists, existsErr)
		}
	})
}

func TestASideCanHaveAnOrderAndAPage(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		owners := accountOwners(t, db.Source[account]().
			OrderBy(func(a account) any { return a.Balance }).Take(1).
			Union(db.Source[account]().OrderByDescending(func(a account) any { return a.Balance }).Take(1)))

		// assert
		if !slices.Equal(owners, []string{"ann", "bob"}) {
			t.Errorf("got %v", owners)
		}
	})
}

func TestTheSidesOfAUnionCanSelectValues(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		names, err := db.Source[account]().
			Where(func(a account) bool { return a.Balance > 60 }).
			Select(func(a account) string { return a.Owner }).
			Union(db.Source[account]().
				Where(func(a account) bool { return a.Balance < 60 }).
				Select(func(a account) string { return a.Owner })).
			OrderBy(func(owner string) any { return owner }).
			ToList(context.Background())

		// assert
		if err != nil || !slices.Equal(names, []string{"ann", "bob"}) {
			t.Errorf("got %v (%v)", names, err)
		}
	})
}

func TestTheArgumentsOfBothSidesAreNumberedInOrder(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		high, low, owner := 60, 60, "bob"

		// act
		owners := accountOwners(t, db.Source[account]().
			Where(func(a account) bool { return a.Balance > high }).
			Union(db.Source[account]().Where(func(a account) bool { return a.Balance < low && a.Owner == owner })).
			Where(func(a account) bool { return a.Owner != "nobody" }))

		// assert
		if !slices.Equal(owners, []string{"ann", "bob"}) {
			t.Errorf("got %v", owners)
		}
	})
}

func TestAUnionReadsJSONFieldsAsTheEntityDoes(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		withProfiles(t, db)

		// act
		found, err := db.Source[profile]().
			Where(func(p profile) bool { return p.Name == "ann" }).
			Union(db.Source[profile]().Where(func(p profile) bool { return p.Name == "bob" })).
			OrderBy(func(p profile) any { return p.ID }).
			ToList(context.Background())

		// assert
		if err != nil || len(found) != 2 || found[0].Settings.Theme != "dark" || found[1].Settings.Theme != "light" {
			t.Errorf("got %+v (%v)", found, err)
		}
	})
}

func TestUnionWritesEachSideOnItsOwnOnEveryDialect(t *testing.T) {
	for provider := range sessionDialects {
		t.Run(provider, func(t *testing.T) {
			// arrange
			db := linq.Open(nil, sessionDialects[provider])

			// act
			statement, _, err := db.Source[account]().
				Where(func(a account) bool { return a.Balance > 60 }).
				Union(db.Source[account]().Where(func(a account) bool { return a.Balance < 60 })).
				ToSQL()

			// assert
			if err != nil || !strings.Contains(statement, " UNION SELECT ") || strings.Contains(statement, "(SELECT") && strings.Contains(statement, ") UNION (") {
				t.Errorf("got %s (%v)", statement, err)
			}
		})
	}
}

func TestASetOperationRefusesAnInclude(t *testing.T) {
	// arrange
	db := linq.Open(nil, sessionDialects["postgres"])

	// act
	_, _, err := db.Source[account]().
		Select(func(a account) string { return a.Owner }).
		Union(db.Source[account]().Select(func(a account) string { return a.Owner })).
		ToSQL()
	_, _, includeErr := db.Source[folder]().
		Union(db.Source[folder]().Include(func(f folder) any { return f.Files })).
		ToSQL()

	// assert
	if err != nil {
		t.Errorf("got %v for two queries of the same shape", err)
	}

	if includeErr == nil || !strings.Contains(includeErr.Error(), "Include") {
		t.Errorf("got %v, want an error that names Include", includeErr)
	}
}
