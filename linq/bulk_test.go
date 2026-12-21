package linq_test

import (
	"context"
	"database/sql"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/The127/golinq/linq"
)

func balances(t *testing.T, conn *sql.DB) []string {
	t.Helper()

	rows, err := conn.Query(`SELECT owner, balance FROM accounts ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	var found []string

	for rows.Next() {
		var (
			owner   string
			balance int
		)

		if err := rows.Scan(&owner, &balance); err != nil {
			t.Fatal(err)
		}

		found = append(found, owner+":"+strconv.Itoa(balance))
	}

	return found
}

func TestExecuteDeleteRemovesTheRowsThatMatch(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		count, err := db.Source[account]().Where(func(a account) bool { return a.Balance < 80 }).ExecuteDelete(context.Background())

		if left := balances(t, conn); err != nil || count != 1 || !slices.Equal(left, []string{"ann:100"}) {
			t.Errorf("got %d, %v and %v", count, err, left)
		}
	})
}

func TestExecuteDeleteWithoutAWhereRemovesEveryRow(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		count, err := db.Source[account]().ExecuteDelete(context.Background())

		if left := balances(t, conn); err != nil || count != 2 || len(left) != 0 {
			t.Errorf("got %d, %v and %v", count, err, left)
		}
	})
}

func TestExecuteUpdateSetsValuesAndExpressions(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		owner := "carl"

		count, err := db.Source[account]().Where(func(a account) bool { return a.Owner == "bob" }).
			ExecuteUpdate(context.Background(), func(a account) account { return account{Owner: owner, Balance: a.Balance * 2} })

		if left := balances(t, conn); err != nil || count != 1 || !slices.Equal(left, []string{"ann:100", "carl:100"}) {
			t.Errorf("got %d, %v and %v", count, err, left)
		}
	})
}

func TestExecuteUpdateOfASessionSetLeavesTheTrackedRowAlone(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		session := db.NewSession()

		count, err := session.Source[account]().Where(func(a account) bool { return a.Balance > 0 }).
			ExecuteUpdate(context.Background(), func(a account) account { return account{Balance: 1} })

		if left := balances(t, conn); err != nil || count != 2 || !slices.Equal(left, []string{"ann:1", "bob:1"}) {
			t.Errorf("got %d, %v and %v", count, err, left)
		}
	})
}

func TestBulkOperationsFollowQueryFilters(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		db = filteredDB(t, db, conn)

		hidden, err := db.Source[journal]().ExecuteUpdate(context.Background(), func(j journal) journal { return journal{Name: "x"} })
		all, allError := db.Source[journal]().IgnoreQueryFilters().ExecuteDelete(context.Background())

		if err != nil || hidden != 1 || allError != nil || all != 3 {
			t.Errorf("got %d (%v) and %d (%v), want 1 row updated and every row deleted", hidden, err, all, allError)
		}
	})
}

func TestBulkOperationsRefuseWhatTheyCannotWrite(t *testing.T) {
	db := linq.Open(nil, sessionDialects["postgres"])
	ctx := context.Background()

	_, paged := db.Source[account]().Take(1).ExecuteDelete(ctx)
	_, joined := linq.Join(db.Source[account](), db.Source[tag](), func(a account) int { return a.ID }, func(g tag) int { return g.ID }).Select(func(p linq.Pair[account, tag]) int { return p.Left.ID }).ExecuteDelete(ctx)
	_, key := db.Source[account]().ExecuteUpdate(ctx, func(a account) account { return account{ID: 5} })
	_, nothing := db.Source[account]().ExecuteUpdate(ctx, func(a account) account { return account{} })
	_, selected := db.Source[account]().Select(func(a account) account { return account{Balance: a.Balance} }).ExecuteUpdate(ctx, func(a account) account { return account{Balance: 1} })

	for name, err := range map[string]error{"paged": paged, "joined": joined, "key": key, "nothing": nothing, "selected": selected} {
		if err == nil || !strings.HasPrefix(err.Error(), "linq: ") {
			t.Errorf("%s: got %v, want a linq error", name, err)
		}
	}
}

func TestFromSQLReadsRowsOfYourStatement(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		placeholder := "$1"
		if strings.Contains(t.Name(), "mysql") {
			placeholder = "?"
		}

		query := db.FromSQL[account]("SELECT * FROM accounts WHERE balance >= "+placeholder, 50)

		all, err := query.OrderBy(func(a account) any { return a.ID }).ToList(context.Background())
		narrowed, narrowedError := query.Where(func(a account) bool { return a.Owner == "bob" }).ToList(context.Background())
		count, countError := query.CountRows(context.Background())
		owners, ownersError := query.OrderBy(func(a account) any { return a.ID }).Select(func(a account) string { return a.Owner }).ToList(context.Background())

		if err != nil || len(all) != 2 || narrowedError != nil || len(narrowed) != 1 || narrowed[0].Owner != "bob" || countError != nil || count != 2 ||
			ownersError != nil || !slices.Equal(owners, []string{"ann", "bob"}) {
			t.Errorf("got %v (%v), %v (%v), %d (%v) and %v (%v)", all, err, narrowed, narrowedError, count, countError, owners, ownersError)
		}
	})
}

func TestFromSQLOfASessionTracksTheRows(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		session := db.NewSession()

		found, err := session.FromSQL[account]("SELECT * FROM accounts").Where(func(a account) bool { return a.Owner == "ann" }).First(context.Background())
		if err != nil {
			t.Fatal(err)
		}

		found.Balance = 7
		saveError := session.SaveChanges(context.Background())

		if left := balances(t, conn); saveError != nil || !slices.Equal(left, []string{"ann:7", "bob:50"}) {
			t.Errorf("got %v and %v", left, saveError)
		}
	})
}

func TestFromSQLRefusesASelectThatTakesArguments(t *testing.T) {
	db := linq.Open(nil, sessionDialects["postgres"])

	_, err := db.FromSQL[account]("SELECT * FROM accounts WHERE balance > $1", 1).Select(func(a account) account { return account{Balance: a.Balance + 1} }).ToList(context.Background())

	if err == nil || !strings.Contains(err.Error(), "FromSQL") {
		t.Errorf("got %v, want an error that names FromSQL", err)
	}
}

func TestExecuteSQLRunsAStatement(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		placeholder := "$1"
		if strings.Contains(t.Name(), "mysql") {
			placeholder = "?"
		}

		count, err := db.ExecuteSQL(context.Background(), "UPDATE accounts SET balance = balance + 1 WHERE balance < "+placeholder, 80)

		if left := balances(t, conn); err != nil || count != 1 || !slices.Equal(left, []string{"ann:100", "bob:51"}) {
			t.Errorf("got %d, %v and %v", count, err, left)
		}
	})
}
