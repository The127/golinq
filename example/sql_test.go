package example

import (
	"slices"
	"strings"
	"testing"

	"github.com/The127/golinq/linq"
)

func TestToSQL(t *testing.T) {
	minAge := 18
	prefix := "A"
	var noEmail *string
	term := "50%_"
	minTotal := 60
	ids := []int{2, 4}
	var noIDs []int

	tests := []struct {
		name          string
		query         func(db *linq.DB) (string, []any, error)
		wantSQL       map[string]string
		wantArguments []any
	}{
		{
			name: "where with captured value and constant",
			query: func(db *linq.DB) (string, []any, error) {
				return db.Source[User]().
					Where(func(u User) bool { return u.Age >= minAge && u.Name != "root" }).
					ToSQL()
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t0"."id", "t0"."name", "t0"."age", "t0"."email", "t0"."created_at" FROM "users" AS "t0" WHERE (("t0"."age" >= $1) AND ("t0"."name" <> $2))`,
				"mysql":    "SELECT `t0`.`id`, `t0`.`name`, `t0`.`age`, `t0`.`email`, `t0`.`created_at` FROM `users` AS `t0` WHERE ((`t0`.`age` >= ?) AND (`t0`.`name` <> ?))",
			},
			wantArguments: []any{18, "root"},
		},
		{
			name: "nil comparison becomes IS NULL",
			query: func(db *linq.DB) (string, []any, error) {
				return db.Source[User]().
					Where(func(u User) bool { return u.Email == nil }).
					Where(func(u User) bool { return u.Email != noEmail }).
					ToSQL()
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t0"."id", "t0"."name", "t0"."age", "t0"."email", "t0"."created_at" FROM "users" AS "t0" WHERE ("t0"."email" IS NULL) AND ("t0"."email" IS NOT NULL)`,
				"mysql":    "SELECT `t0`.`id`, `t0`.`name`, `t0`.`age`, `t0`.`email`, `t0`.`created_at` FROM `users` AS `t0` WHERE (`t0`.`email` IS NULL) AND (`t0`.`email` IS NOT NULL)",
			},
		},
		{
			name: "string function, negation, order and paging",
			query: func(db *linq.DB) (string, []any, error) {
				return db.Source[User]().
					Where(func(u User) bool { return !strings.HasPrefix(strings.ToLower(u.Name), prefix) }).
					OrderByDescending(func(u User) any { return u.Age }).
					ThenBy(func(u User) any { return u.Name }).
					Skip(5).Take(10).
					ToSQL()
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t0"."id", "t0"."name", "t0"."age", "t0"."email", "t0"."created_at" FROM "users" AS "t0" WHERE (NOT (LOWER("t0"."name") LIKE ($1 || '%') ESCAPE '!')) ORDER BY "t0"."age" DESC, "t0"."name" LIMIT 10 OFFSET 5`,
				"mysql":    "SELECT `t0`.`id`, `t0`.`name`, `t0`.`age`, `t0`.`email`, `t0`.`created_at` FROM `users` AS `t0` WHERE (NOT (LOWER(`t0`.`name`) LIKE CONCAT(?, '%') ESCAPE '!')) ORDER BY `t0`.`age` DESC, `t0`.`name` LIMIT 10 OFFSET 5",
			},
			wantArguments: []any{"A"},
		},
		{
			name: "skip without take",
			query: func(db *linq.DB) (string, []any, error) {
				return db.Source[User]().Skip(5).ToSQL()
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t0"."id", "t0"."name", "t0"."age", "t0"."email", "t0"."created_at" FROM "users" AS "t0" OFFSET 5`,
				"mysql":    "SELECT `t0`.`id`, `t0`.`name`, `t0`.`age`, `t0`.`email`, `t0`.`created_at` FROM `users` AS `t0` LIMIT 18446744073709551615 OFFSET 5",
			},
		},
		{
			name: "wildcards in the searched text are escaped",
			query: func(db *linq.DB) (string, []any, error) {
				return db.Source[User]().
					Where(func(u User) bool { return strings.Contains(u.Name, term) }).
					ToSQL()
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t0"."id", "t0"."name", "t0"."age", "t0"."email", "t0"."created_at" FROM "users" AS "t0" WHERE ("t0"."name" LIKE (('%' || $1) || '%') ESCAPE '!')`,
				"mysql":    "SELECT `t0`.`id`, `t0`.`name`, `t0`.`age`, `t0`.`email`, `t0`.`created_at` FROM `users` AS `t0` WHERE (`t0`.`name` LIKE CONCAT(CONCAT('%', ?), '%') ESCAPE '!')",
			},
			wantArguments: []any{"50!%!_"},
		},
		{
			name: "select into a struct with string addition",
			query: func(db *linq.DB) (string, []any, error) {
				return db.Source[User]().Select(func(u User) UserSummary {
					return UserSummary{Label: u.Name + " (" + prefix + ")", Years: u.Age + 1}
				}).ToSQL()
			},
			wantSQL: map[string]string{
				"postgres": `SELECT ((("t0"."name" || $1) || $2) || $3), ("t0"."age" + $4) FROM "users" AS "t0"`,
				"mysql":    "SELECT CONCAT(CONCAT(CONCAT(`t0`.`name`, ?), ?), ?), (`t0`.`age` + ?) FROM `users` AS `t0`",
			},
			wantArguments: []any{" (", "A", ")", 1},
		},
		{
			name: "correlated subquery in a condition",
			query: func(db *linq.DB) (string, []any, error) {
				return db.Source[User]().
					Where(func(u User) bool {
						return db.Source[Order]().
							Where(func(o Order) bool { return o.UserID == u.ID }).
							Where(func(o Order) bool { return o.Total > minTotal }).
							Any()
					}).
					ToSQL()
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t0"."id", "t0"."name", "t0"."age", "t0"."email", "t0"."created_at" FROM "users" AS "t0" WHERE EXISTS (SELECT 1 FROM "orders" AS "t1" WHERE ("t1"."user_id" = "t0"."id") AND ("t1"."total" > $1))`,
				"mysql":    "SELECT `t0`.`id`, `t0`.`name`, `t0`.`age`, `t0`.`email`, `t0`.`created_at` FROM `users` AS `t0` WHERE EXISTS (SELECT 1 FROM `orders` AS `t1` WHERE (`t1`.`user_id` = `t0`.`id`) AND (`t1`.`total` > ?))",
			},
			wantArguments: []any{60},
		},
		{
			name: "scalar subquery next to an outer argument",
			query: func(db *linq.DB) (string, []any, error) {
				return db.Source[User]().
					Where(func(u User) bool {
						return u.Age > minAge && db.Source[Order]().Where(func(o Order) bool { return o.UserID == u.ID }).Sum(func(o Order) int { return o.Total }) > minTotal
					}).
					ToSQL()
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t0"."id", "t0"."name", "t0"."age", "t0"."email", "t0"."created_at" FROM "users" AS "t0" WHERE (("t0"."age" > $1) AND ((SELECT SUM("t1"."total") FROM "orders" AS "t1" WHERE ("t1"."user_id" = "t0"."id")) > $2))`,
				"mysql":    "SELECT `t0`.`id`, `t0`.`name`, `t0`.`age`, `t0`.`email`, `t0`.`created_at` FROM `users` AS `t0` WHERE ((`t0`.`age` > ?) AND ((SELECT SUM(`t1`.`total`) FROM `orders` AS `t1` WHERE (`t1`.`user_id` = `t0`.`id`)) > ?))",
			},
			wantArguments: []any{18, 60},
		},
		{
			name: "average in a subquery",
			query: func(db *linq.DB) (string, []any, error) {
				return db.Source[User]().
					Where(func(u User) bool {
						return db.Source[Order]().Where(func(o Order) bool { return o.UserID == u.ID }).Avg(func(o Order) int { return o.Total }) > 50.5
					}).
					ToSQL()
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t0"."id", "t0"."name", "t0"."age", "t0"."email", "t0"."created_at" FROM "users" AS "t0" WHERE ((SELECT AVG("t1"."total") FROM "orders" AS "t1" WHERE ("t1"."user_id" = "t0"."id")) > $1)`,
				"mysql":    "SELECT `t0`.`id`, `t0`.`name`, `t0`.`age`, `t0`.`email`, `t0`.`created_at` FROM `users` AS `t0` WHERE ((SELECT AVG(CAST(`t1`.`total` AS DOUBLE)) FROM `orders` AS `t1` WHERE (`t1`.`user_id` = `t0`.`id`)) > ?)",
			},
			wantArguments: []any{50.5},
		},
		{
			name: "IN with a subquery",
			query: func(db *linq.DB) (string, []any, error) {
				return db.Source[User]().
					Where(func(u User) bool {
						return db.Source[Order]().Select(func(o Order) int { return o.UserID }).Contains(u.ID)
					}).
					ToSQL()
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t0"."id", "t0"."name", "t0"."age", "t0"."email", "t0"."created_at" FROM "users" AS "t0" WHERE ("t0"."id" IN (SELECT "t1"."user_id" FROM "orders" AS "t1"))`,
				"mysql":    "SELECT `t0`.`id`, `t0`.`name`, `t0`.`age`, `t0`.`email`, `t0`.`created_at` FROM `users` AS `t0` WHERE (`t0`.`id` IN (SELECT `t1`.`user_id` FROM `orders` AS `t1`))",
			},
		},
		{
			name: "IN with a captured slice",
			query: func(db *linq.DB) (string, []any, error) {
				return db.Source[User]().
					Where(func(u User) bool { return slices.Contains(ids, u.ID) }).
					ToSQL()
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t0"."id", "t0"."name", "t0"."age", "t0"."email", "t0"."created_at" FROM "users" AS "t0" WHERE ("t0"."id" IN ($1, $2))`,
				"mysql":    "SELECT `t0`.`id`, `t0`.`name`, `t0`.`age`, `t0`.`email`, `t0`.`created_at` FROM `users` AS `t0` WHERE (`t0`.`id` IN (?, ?))",
			},
			wantArguments: []any{2, 4},
		},
		{
			name: "IN with an empty slice matches nothing",
			query: func(db *linq.DB) (string, []any, error) {
				return db.Source[User]().
					Where(func(u User) bool { return slices.Contains(noIDs, u.ID) }).
					ToSQL()
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t0"."id", "t0"."name", "t0"."age", "t0"."email", "t0"."created_at" FROM "users" AS "t0" WHERE (1 = 0)`,
				"mysql":    "SELECT `t0`.`id`, `t0`.`name`, `t0`.`age`, `t0`.`email`, `t0`.`created_at` FROM `users` AS `t0` WHERE (1 = 0)",
			},
		},
		{
			name: "subquery in a projection",
			query: func(db *linq.DB) (string, []any, error) {
				return db.Source[User]().Select(func(u User) UserSummary {
					return UserSummary{Label: u.Name, Years: db.Source[Order]().Where(func(o Order) bool { return o.UserID == u.ID }).Count()}
				}).ToSQL()
			},
			wantSQL: map[string]string{
				"postgres": `SELECT "t0"."name", (SELECT COUNT(*) FROM "orders" AS "t1" WHERE ("t1"."user_id" = "t0"."id")) FROM "users" AS "t0"`,
				"mysql":    "SELECT `t0`.`name`, (SELECT COUNT(*) FROM `orders` AS `t1` WHERE (`t1`.`user_id` = `t0`.`id`)) FROM `users` AS `t0`",
			},
		},
	}
	for _, fixture := range fixtures {
		for _, test := range tests {
			t.Run(fixture.name+"/"+test.name, func(t *testing.T) {
				gotSQL, gotArguments, err := test.query(fixture.withoutConnection())
				if err != nil {
					t.Fatal(err)
				}
				if want := test.wantSQL[fixture.name]; gotSQL != want {
					t.Errorf("sql\n got: %s\nwant: %s", gotSQL, want)
				}
				if len(gotArguments) != len(test.wantArguments) {
					t.Fatalf("arguments: got %v, want %v", gotArguments, test.wantArguments)
				}
				for index := range gotArguments {
					if gotArguments[index] != test.wantArguments[index] {
						t.Errorf("argument %d: got %v, want %v", index, gotArguments[index], test.wantArguments[index])
					}
				}
			})
		}
	}
}

func TestCustomMapping(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			db := fixture.withoutConnection()
			if err := db.Apply(CustomerConfiguration{}); err != nil {
				t.Fatal(err)
			}

			statement, _, err := db.Source[Customer]().
				Where(func(c Customer) bool { return c.FullName == "Ann" }).
				ToSQL()

			if err != nil {
				t.Fatal(err)
			}
			quote := fixture.dialect.QuoteIdentifier
			want := "SELECT " + quote("t0") + "." + quote("id") + ", " + quote("t0") + "." + quote("full_name") +
				" FROM " + quote("people") + " AS " + quote("t0") +
				" WHERE (" + quote("t0") + "." + quote("full_name") + " = " + fixture.dialect.Placeholder(1) + ")"
			if statement != want {
				t.Errorf("got:  %s\nwant: %s", statement, want)
			}
		})
	}
}
