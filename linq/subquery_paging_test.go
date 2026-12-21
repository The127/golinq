package linq_test

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"

	"github.com/The127/golinq/linq"
)

// withFourFiles has the folders docs (1) and pics (2), and the files a, b, c and d in docs.
func withFourFiles(t *testing.T, conn *sql.DB) {
	t.Helper()

	withFolders(t, conn)

	if _, err := conn.Exec(`INSERT INTO files (name, folder_id) VALUES ('c', 1), ('d', 1)`); err != nil {
		t.Fatal(err)
	}
}

func fileNames(t *testing.T, query linq.Query[file]) []string {
	t.Helper()

	found, err := query.OrderBy(func(f file) any { return f.Name }).ToList(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	names := make([]string, len(found))
	for index, found := range found {
		names[index] = found.Name
	}

	return names
}

func TestASubqueryInCanTakeTheFirstRowsOfAnOrder(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		withFourFiles(t, conn)

		// act
		firstTwo := fileNames(t, db.Source[file]().Where(func(f file) bool {
			return db.Source[file]().OrderBy(func(x file) any { return x.Name }).Take(2).Select(func(x file) int { return x.ID }).Contains(f.ID)
		}))
		lastTwo := fileNames(t, db.Source[file]().Where(func(f file) bool {
			return db.Source[file]().OrderByDescending(func(x file) any { return x.Name }).Take(2).Select(func(x file) int { return x.ID }).Contains(f.ID)
		}))
		middle := fileNames(t, db.Source[file]().Where(func(f file) bool {
			return db.Source[file]().OrderBy(func(x file) any { return x.Name }).Skip(1).Take(2).Select(func(x file) int { return x.ID }).Contains(f.ID)
		}))

		// assert
		if !slices.Equal(firstTwo, []string{"a", "b"}) || !slices.Equal(lastTwo, []string{"c", "d"}) || !slices.Equal(middle, []string{"b", "c"}) {
			t.Errorf("got %v, %v and %v", firstTwo, lastTwo, middle)
		}
	})
}

func TestASubqueryCountsAndAddsUpAPageOfRows(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		withFourFiles(t, conn)

		// act
		threeOfFour := folderNames(t, db.Source[folder]().Where(func(f folder) bool {
			return db.Source[file]().Where(func(x file) bool { return x.FolderID == f.ID }).OrderBy(func(x file) any { return x.ID }).Take(3).Count() == 3
		}))
		allFour := folderNames(t, db.Source[folder]().Where(func(f folder) bool {
			return db.Source[file]().Where(func(x file) bool { return x.FolderID == f.ID }).OrderBy(func(x file) any { return x.ID }).Take(5).Count() == 4
		}))
		idsOfTheLastTwo := folderNames(t, db.Source[folder]().Where(func(f folder) bool {
			return db.Source[file]().Where(func(x file) bool { return x.FolderID == f.ID }).OrderBy(func(x file) any { return x.ID }).Skip(2).Take(2).Sum(func(x file) int { return x.ID }) == 7
		}))
		largest := folderNames(t, db.Source[folder]().Where(func(f folder) bool {
			return db.Source[file]().Where(func(x file) bool { return x.FolderID == f.ID }).OrderBy(func(x file) any { return x.ID }).Take(2).Max(func(x file) int { return x.ID }) == 2
		}))

		// assert
		if !slices.Equal(threeOfFour, []string{"docs"}) || !slices.Equal(allFour, []string{"docs"}) || !slices.Equal(idsOfTheLastTwo, []string{"docs"}) || !slices.Equal(largest, []string{"docs"}) {
			t.Errorf("got %v, %v, %v and %v", threeOfFour, allFour, idsOfTheLastTwo, largest)
		}
	})
}

func TestASubqueryAnyCanSkipRows(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		withFourFiles(t, conn)

		// act
		moreThanThree := folderNames(t, db.Source[folder]().Where(func(f folder) bool {
			return db.Source[file]().Where(func(x file) bool { return x.FolderID == f.ID }).OrderBy(func(x file) any { return x.Name }).Skip(3).Any()
		}))
		moreThanFour := folderNames(t, db.Source[folder]().Where(func(f folder) bool {
			return db.Source[file]().Where(func(x file) bool { return x.FolderID == f.ID }).OrderBy(func(x file) any { return x.Name }).Skip(4).Any()
		}))

		// assert
		if !slices.Equal(moreThanThree, []string{"docs"}) || len(moreThanFour) != 0 {
			t.Errorf("got %v and %v", moreThanThree, moreThanFour)
		}
	})
}

func TestAPagedSubqueryInWritesAWrapperForMySQL(t *testing.T) {
	for provider := range sessionDialects {
		t.Run(provider, func(t *testing.T) {
			// arrange
			db := linq.Open(nil, sessionDialects[provider])

			// act
			statement, _, err := db.Source[file]().Where(func(f file) bool {
				return db.Source[file]().OrderBy(func(x file) any { return x.Name }).Take(2).Select(func(x file) int { return x.ID }).Contains(f.ID)
			}).ToSQL()

			// assert
			if err != nil || !strings.Contains(statement, " IN (SELECT ") || !strings.Contains(statement, "FROM (SELECT ") || !strings.Contains(statement, "LIMIT 2") {
				t.Errorf("got %s (%v), want a derived table around the LIMIT, which MySQL needs", statement, err)
			}
		})
	}
}
