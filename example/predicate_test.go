package example

import (
	"slices"
	"testing"

	"github.com/The127/golinq/linq"
)

// olderThan shows that a predicate can come out of a function and keep its parameter.
func olderThan(minimum int) linq.Predicate[User] {
	return linq.NewPredicate(func(u User) bool { return u.Age > minimum })
}

func TestPredicateGivesTheSameSQLAsItsLambda(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			db := fixture.withoutConnection()
			minAge := 18
			adult := linq.NewPredicate(func(u User) bool { return u.Age >= minAge && u.Name != "root" })

			fromPredicate, predicateArguments, err := db.Source[User]().Where(adult).ToSQL()
			if err != nil {
				t.Fatal(err)
			}
			inline, inlineArguments, err := db.Source[User]().
				Where(func(u User) bool { return u.Age >= minAge && u.Name != "root" }).
				ToSQL()
			if err != nil {
				t.Fatal(err)
			}

			if fromPredicate != inline || !slices.Equal(predicateArguments, inlineArguments) {
				t.Errorf("predicate: %s %v\ninline: %s %v", fromPredicate, predicateArguments, inline, inlineArguments)
			}
		})
	}
}

func TestPredicateReadsCapturedValuesWhenAQueryTakesIt(t *testing.T) {
	db := fixtures[0].withoutConnection()
	minAge := 18
	adult := linq.NewPredicate(func(u User) bool { return u.Age >= minAge })

	_, before, err := db.Source[User]().Where(adult).ToSQL()
	if err != nil {
		t.Fatal(err)
	}
	minAge = 40
	_, after, err := db.Source[User]().Where(adult).ToSQL()
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(before, []any{18}) || !slices.Equal(after, []any{40}) {
		t.Errorf("before: %v, after: %v", before, after)
	}
}

func TestPredicatesFromFunctionsCombineWithAnd(t *testing.T) {
	db := fixtures[0].withoutConnection()
	hasEmail := linq.NewPredicate(func(u User) bool { return u.Email != nil })

	statement, arguments, err := db.Source[User]().Where(olderThan(20)).Where(hasEmail).Where(olderThan(40)).ToSQL()

	if err != nil {
		t.Fatal(err)
	}
	want := `SELECT "t0"."id", "t0"."name", "t0"."age", "t0"."email", "t0"."created_at" FROM "users" AS "t0" ` +
		`WHERE ("t0"."age" > $1) AND ("t0"."email" IS NOT NULL) AND ("t0"."age" > $2)`
	if statement != want || !slices.Equal(arguments, []any{20, 40}) {
		t.Errorf("got %s %v\nwant %s [20 40]", statement, arguments, want)
	}
}

func TestPredicateInASubqueryGivesTheSameSQLAsItsLambda(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			db := fixture.withoutConnection()
			minTotal := 60
			bigOrder := linq.NewPredicate(func(o Order) bool { return o.Total > minTotal })

			fromPredicate, predicateArguments, err := db.Source[User]().
				Where(func(u User) bool {
					return db.Source[Order]().Where(func(o Order) bool { return o.UserID == u.ID }).Where(bigOrder).Any()
				}).
				ToSQL()
			if err != nil {
				t.Fatal(err)
			}
			inline, inlineArguments, err := db.Source[User]().
				Where(func(u User) bool {
					return db.Source[Order]().
						Where(func(o Order) bool { return o.UserID == u.ID }).
						Where(func(o Order) bool { return o.Total > minTotal }).
						Any()
				}).
				ToSQL()
			if err != nil {
				t.Fatal(err)
			}

			if fromPredicate != inline || !slices.Equal(predicateArguments, inlineArguments) {
				t.Errorf("predicate: %s %v\ninline: %s %v", fromPredicate, predicateArguments, inline, inlineArguments)
			}
		})
	}
}

func TestCombinedPredicatesToSQL(t *testing.T) {
	minAge := 18
	adult := linq.NewPredicate(func(u User) bool { return u.Age >= minAge })
	hasEmail := linq.NewPredicate(func(u User) bool { return u.Email != nil })

	tests := []struct {
		name      string
		combine   func() linq.Predicate[User]
		wantWhere map[string]string
	}{
		{"and", func() linq.Predicate[User] { return adult.And(hasEmail) }, map[string]string{
			"postgres": `(("t0"."age" >= $1) AND ("t0"."email" IS NOT NULL))`,
			"mysql":    "((`t0`.`age` >= ?) AND (`t0`.`email` IS NOT NULL))",
		}},
		{"or", func() linq.Predicate[User] { return adult.Or(hasEmail) }, map[string]string{
			"postgres": `(("t0"."age" >= $1) OR ("t0"."email" IS NOT NULL))`,
			"mysql":    "((`t0`.`age` >= ?) OR (`t0`.`email` IS NOT NULL))",
		}},
		{"not", func() linq.Predicate[User] { return adult.Not() }, map[string]string{
			"postgres": `(NOT ("t0"."age" >= $1))`,
			"mysql":    "(NOT (`t0`.`age` >= ?))",
		}},
		{"nested", func() linq.Predicate[User] { return adult.And(hasEmail.Not()) }, map[string]string{
			"postgres": `(("t0"."age" >= $1) AND (NOT ("t0"."email" IS NOT NULL)))`,
			"mysql":    "((`t0`.`age` >= ?) AND (NOT (`t0`.`email` IS NOT NULL)))",
		}},
	}
	for _, fixture := range fixtures {
		for _, test := range tests {
			t.Run(fixture.name+"/"+test.name, func(t *testing.T) {
				db := fixture.withoutConnection()

				statement, arguments, err := db.Source[User]().Where(test.combine()).ToSQL()

				if err != nil {
					t.Fatal(err)
				}
				quote := fixture.dialect.QuoteIdentifier
				columns := quote("t0") + "." + quote("id") + ", " + quote("t0") + "." + quote("name") + ", " + quote("t0") + "." + quote("age") +
					", " + quote("t0") + "." + quote("email") + ", " + quote("t0") + "." + quote("created_at")
				want := "SELECT " + columns + " FROM " + quote("users") + " AS " + quote("t0") + " WHERE " + test.wantWhere[fixture.name]
				if statement != want || !slices.Equal(arguments, []any{18}) {
					t.Errorf("got %s %v\nwant %s [18]", statement, arguments, want)
				}
			})
		}
	}
}
