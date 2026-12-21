package linq_test

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"

	"golinq/linq"
)

type journal struct {
	ID       int
	Name     string
	Deleted  bool
	Tenant   int
	Articles linq.OneToMany[article] `fk:"JournalID"`
}

type article struct {
	ID        int
	Title     string
	JournalID int
	Deleted   bool
}

// journalConfiguration hides the deleted journals of tenant 1.
type journalConfiguration struct{}

func (journalConfiguration) Configure(builder *linq.EntityBuilder[journal]) {
	tenant := 1

	builder.HasQueryFilter(func(j journal) bool { return !j.Deleted && j.Tenant == tenant })
}

type articleConfiguration struct{}

func (articleConfiguration) Configure(builder *linq.EntityBuilder[article]) {
	builder.HasQueryFilter(func(e article) bool { return !e.Deleted })
}

// withJournals has the journals a (tenant 1), b (tenant 1, deleted), c (tenant 2),
// and the articles a1, a2 (deleted), b1 and c1.
func withJournals(t *testing.T, conn *sql.DB) {
	t.Helper()

	for _, statement := range []string{
		`INSERT INTO journals (name, deleted, tenant) VALUES ('a', false, 1), ('b', true, 1), ('c', false, 2)`,
		`INSERT INTO articles (title, journal_id, deleted) VALUES ('a1', 1, false), ('a2', 1, true), ('b1', 2, false), ('c1', 3, false)`,
	} {
		if _, err := conn.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
}

func filteredDB(t *testing.T, db *linq.DB, conn *sql.DB) *linq.DB {
	t.Helper()

	withJournals(t, conn)

	if err := db.Apply(journalConfiguration{}); err != nil {
		t.Fatal(err)
	}

	if err := db.Apply(articleConfiguration{}); err != nil {
		t.Fatal(err)
	}

	if err := db.Apply(articleConfiguration{}); err != nil {
		t.Fatal(err)
	}

	return db
}

func journalNames(t *testing.T, query linq.Query[journal]) []string {
	t.Helper()

	found, err := query.OrderBy(func(j journal) any { return j.ID }).ToList(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	names := make([]string, len(found))
	for index, one := range found {
		names[index] = one.Name
	}

	return names
}

func TestAQueryFilterHidesRowsFromEveryQuery(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		db = filteredDB(t, db, conn)

		all := journalNames(t, db.Source[journal]())
		narrowed := journalNames(t, db.Source[journal]().Where(func(j journal) bool { return j.Name != "a" }))
		count, err := db.Source[journal]().CountRows(context.Background())
		exists, existsError := db.Source[journal]().Where(func(j journal) bool { return j.Name == "b" }).Exists(context.Background())

		if !slices.Equal(all, []string{"a"}) || len(narrowed) != 0 || count != 1 || err != nil || exists || existsError != nil {
			t.Errorf("got %v, %v, %d, %v and %v", all, narrowed, count, exists, err)
		}
	})
}

func TestIgnoreQueryFiltersShowsEveryRow(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		db = filteredDB(t, db, conn)

		all := journalNames(t, db.Source[journal]().IgnoreQueryFilters())

		if !slices.Equal(all, []string{"a", "b", "c"}) {
			t.Errorf("got %v, want every journal", all)
		}
	})
}

func TestAQueryFilterAppliesToATrackedSet(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		db = filteredDB(t, db, conn)
		session := db.NewSession()

		found, err := session.Source[journal]().ToList(context.Background())
		_, hiddenError := session.Source[journal]().Find(context.Background(), 2)
		shown, shownError := session.Source[journal]().IgnoreQueryFilters().Find(context.Background(), 2)

		if err != nil || len(found) != 1 || hiddenError != linq.ErrNotFound || shownError != nil || shown.Name != "b" {
			t.Errorf("got %d rows, %v, %v and %v", len(found), err, hiddenError, shownError)
		}
	})
}

func TestAQueryFilterAppliesToIncludedRows(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		db = filteredDB(t, db, conn)

		found, err := db.Source[journal]().Include(func(j journal) any { return j.Articles }).ToList(context.Background())
		everything, everythingError := db.Source[journal]().IgnoreQueryFilters().Include(func(j journal) any { return j.Articles }).OrderBy(func(j journal) any { return j.ID }).ToList(context.Background())

		if err != nil || everythingError != nil || len(found) != 1 || len(found[0].Articles.Rows) != 1 || found[0].Articles.Rows[0].Title != "a1" ||
			len(everything) != 3 || len(everything[0].Articles.Rows) != 2 {
			t.Errorf("got %+v and %+v, want a1 only, and both articles when filters are ignored", found, everything)
		}
	})
}

func TestAQueryFilterAppliesToASubquery(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		db = filteredDB(t, db, conn)

		withDeleted := journalNames(t, db.Source[journal]().IgnoreQueryFilters().Where(func(j journal) bool {
			return j.Articles.Where(func(e article) bool { return e.Deleted }).Any()
		}))
		withTitle := journalNames(t, db.Source[journal]().IgnoreQueryFilters().Where(func(j journal) bool {
			return db.Source[article]().Where(func(e article) bool { return e.JournalID == j.ID && e.Title == "a2" }).Any()
		}))

		if len(withDeleted) != 0 || len(withTitle) != 0 {
			t.Errorf("got %v and %v, want a deleted article to be invisible to a subquery", withDeleted, withTitle)
		}
	})
}

func TestAQueryFilterAppliesToAJoinedTable(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		db = filteredDB(t, db, conn)

		titles, err := linq.Join(db.Source[journal](), db.Source[article](), func(j journal) int { return j.ID }, func(e article) int { return e.JournalID }).
			OrderBy(func(p linq.Pair[journal, article]) any { return p.Right.ID }).
			Select(func(p linq.Pair[journal, article]) string { return p.Right.Title }).
			ToList(context.Background())

		if err != nil || !slices.Equal(titles, []string{"a1"}) {
			t.Errorf("got %v and %v, want a1 only", titles, err)
		}
	})
}

func TestAQueryFilterIsPartOfTheStatement(t *testing.T) {
	db := linq.Open(nil, sessionDialects["postgres"])
	if err := db.Apply(articleConfiguration{}); err != nil {
		t.Fatal(err)
	}

	statement, _, err := db.Source[article]().Where(func(e article) bool { return e.Title == "x" }).ToSQL()
	ignoring, _, ignoringError := db.Source[article]().IgnoreQueryFilters().ToSQL()

	if err != nil || ignoringError != nil || !strings.Contains(statement, "NOT") || strings.Contains(ignoring, "WHERE") {
		t.Errorf("got %q (%v) and %q (%v)", statement, err, ignoring, ignoringError)
	}
}
