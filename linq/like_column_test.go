package linq_test

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"

	"github.com/The127/golinq/linq"
)

// jobTitlesWith inserts the jobs (title, status) and returns the titles that the query keeps, in order.
func jobTitlesWith(t *testing.T, db *linq.DB, conn *sql.DB, jobs [][2]string, keep func(linq.Query[job]) linq.Query[job]) []string {
	t.Helper()

	for _, row := range jobs {
		if _, err := conn.Exec(`INSERT INTO jobs (title, status) VALUES ('` + row[0] + `', '` + row[1] + `')`); err != nil {
			t.Fatal(err)
		}
	}

	found, err := keep(db.Source[job]()).OrderBy(func(j job) any { return j.ID }).ToList(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	titles := make([]string, len(found))
	for index, found := range found {
		titles[index] = found.Title
	}

	return titles
}

// The status is the searched text and the title the text that is searched, and both are columns.
var wildcardJobs = [][2]string{
	{"abc", "a_c"}, // _ is a wildcard for b, but a text of its own here
	{"a_c", "a_c"}, // really contains it
	{"100 percent", "0%"},
	{"100%", "0%"},  // really contains it
	{"bang!", "g!"}, // the escape character itself
	{"bang", "g!"},
}

func TestContainsEscapesTheWildcardsOfAColumn(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// act
		titles := jobTitlesWith(t, db, conn, wildcardJobs, func(q linq.Query[job]) linq.Query[job] {
			return q.Where(func(j job) bool { return strings.Contains(j.Title, j.Status) })
		})

		// assert
		if !slices.Equal(titles, []string{"a_c", "100%", "bang!"}) {
			t.Errorf("got %v", titles)
		}
	})
}

func TestHasPrefixAndHasSuffixEscapeTheWildcardsOfAColumn(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// act
		prefixed := jobTitlesWith(t, db, conn, [][2]string{{"a_cd", "a_"}, {"abcd", "a_"}, {"x%y", "x%"}, {"xyz", "x%"}}, func(q linq.Query[job]) linq.Query[job] {
			return q.Where(func(j job) bool { return strings.HasPrefix(j.Title, j.Status) })
		})

		// assert
		if !slices.Equal(prefixed, []string{"a_cd", "x%y"}) {
			t.Errorf("got %v", prefixed)
		}
	})
}

func TestHasSuffixEscapesTheWildcardsOfAColumn(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// act
		suffixed := jobTitlesWith(t, db, conn, [][2]string{{"cd_a", "_a"}, {"cdba", "_a"}, {"y%x", "%x"}, {"zyx", "%x"}}, func(q linq.Query[job]) linq.Query[job] {
			return q.Where(func(j job) bool { return strings.HasSuffix(j.Title, j.Status) })
		})

		// assert
		if !slices.Equal(suffixed, []string{"cd_a", "y%x"}) {
			t.Errorf("got %v", suffixed)
		}
	})
}
