package linq_test

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"

	"github.com/The127/golinq/linq"
)

func folderNames(t *testing.T, query linq.Query[folder]) []string {
	t.Helper()

	found, err := query.OrderBy(func(f folder) any { return f.ID }).ToList(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	names := make([]string, len(found))
	for index, found := range found {
		names[index] = found.Name
	}

	return names
}

func TestFirstValueReadsTheFirstRowOfAnOrderedSubquery(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		withFolders(t, conn)

		// act
		lastIsB := folderNames(t, db.Source[folder]().Where(func(f folder) bool {
			return db.Source[file]().
				Where(func(x file) bool { return x.FolderID == f.ID }).
				OrderByDescending(func(x file) any { return x.Name }).
				Select(func(x file) string { return x.Name }).
				FirstValue() == "b"
		}))
		firstIsA := folderNames(t, db.Source[folder]().Where(func(f folder) bool {
			return db.Source[file]().
				Where(func(x file) bool { return x.FolderID == f.ID }).
				OrderBy(func(x file) any { return x.Name }).
				Select(func(x file) string { return x.Name }).
				FirstValue() == "a"
		}))
		secondIsB := folderNames(t, db.Source[folder]().Where(func(f folder) bool {
			return db.Source[file]().
				Where(func(x file) bool { return x.FolderID == f.ID }).
				OrderBy(func(x file) any { return x.Name }).
				Skip(1).
				Select(func(x file) string { return x.Name }).
				FirstValue() == "b"
		}))

		// assert
		if !slices.Equal(lastIsB, []string{"docs"}) || !slices.Equal(firstIsA, []string{"docs"}) || !slices.Equal(secondIsB, []string{"docs"}) {
			t.Errorf("got %v, %v and %v", lastIsB, firstIsA, secondIsB)
		}
	})
}

func TestFirstValueWritesOrderByAndLimitOnEveryDialect(t *testing.T) {
	for provider, want := range map[string]string{
		"postgres": `ORDER BY "t1"."name" DESC LIMIT 1 OFFSET 1)`,
		"mysql":    "ORDER BY `t1`.`name` DESC LIMIT 1 OFFSET 1)",
		"sqlite":   `ORDER BY "t1"."name" DESC LIMIT 1 OFFSET 1)`,
	} {
		t.Run(provider, func(t *testing.T) {
			// arrange
			db := linq.Open(nil, sessionDialects[provider])

			// act
			statement, _, err := db.Source[folder]().Where(func(f folder) bool {
				return db.Source[file]().
					Where(func(x file) bool { return x.FolderID == f.ID }).
					OrderByDescending(func(x file) any { return x.Name }).
					Skip(1).
					Select(func(x file) string { return x.Name }).
					FirstValue() == "b"
			}).ToSQL()

			// assert
			if err != nil || !strings.Contains(statement, want) {
				t.Errorf("got %s (%v), want it to have %s", statement, err, want)
			}
		})
	}
}
