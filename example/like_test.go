package example

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/The127/golinq/example/myfuncs"
	"github.com/The127/golinq/linq"
	"github.com/The127/golinq/linqpq"
)

func userNames(users []User) []string {
	names := make([]string, len(users))
	for index, user := range users {
		names[index] = user.Name
	}

	return names
}

func TestLikeMatchesWithTheWildcardsOfThePattern(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			prefix, prefixError := db.Source[User]().Where(func(u User) bool { return linq.Like(u.Name, "A%") }).ToList(ctx)
			single, singleError := db.Source[User]().Where(func(u User) bool { return linq.Like(u.Name, "_ee") }).ToList(ctx)
			notLike, notError := db.Source[User]().Where(func(u User) bool { return !linq.Like(u.Name, "%n") }).OrderBy(func(u User) any { return u.ID }).ToList(ctx)

			// assert
			for _, err := range []error{prefixError, singleError, notError} {
				if err != nil {
					t.Fatal(err)
				}
			}

			if !slices.Equal(userNames(prefix), []string{"Ann"}) || !slices.Equal(userNames(single), []string{"Dee"}) || !slices.Equal(userNames(notLike), []string{"Bob", "Cid", "Dee"}) {
				t.Errorf("got %v, %v and %v", userNames(prefix), userNames(single), userNames(notLike))
			}
		})
	}
}

func TestLikeWithACapturedPatternAndEscapedText(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)
			if err := db.Apply(CustomerConfiguration{}); err != nil {
				t.Fatal(err)
			}

			typed := "Zed 100% sure"

			// act
			exact, err := db.Source[Customer]().
				Where(func(c Customer) bool { return linq.Like(c.FullName, linq.EscapeLike(typed)) }).
				ToList(ctx)
			contains, containsError := db.Source[Customer]().
				Where(func(c Customer) bool { return linq.Like(c.FullName, "%"+linq.EscapeLike("0%")+"%") }).
				ToList(ctx)

			// assert
			if err != nil || containsError != nil || len(exact) != 1 || exact[0].FullName != typed || len(contains) != 1 || contains[0].FullName != typed {
				t.Errorf("got %v, %v and %v, %v, want only the text with the percent sign", exact, err, contains, containsError)
			}
		})
	}
}

func TestLikeWithAColumnAsThePattern(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			count, err := db.Source[User]().Where(func(u User) bool { return linq.Like(u.Name, u.Name) }).CountRows(ctx)

			// assert
			if err != nil || count != 4 {
				t.Errorf("got %d and %v, want every user to match its own name", count, err)
			}
		})
	}
}

func TestILikeIgnoresTheCaseOnPostgres(t *testing.T) {
	// arrange
	ctx := context.Background()
	db := fixtures[0].withDatabase(t)

	// act
	prefix, prefixError := db.Source[User]().Where(func(u User) bool { return linqpq.ILike(u.Name, "a%") }).ToList(ctx)
	middle, middleError := db.Source[User]().Where(func(u User) bool { return linqpq.ILike(u.Name, "_OB") }).ToList(ctx)
	other, otherError := db.Source[User]().Where(func(u User) bool { return !linqpq.ILike(u.Name, "%E") }).OrderBy(func(u User) any { return u.ID }).ToList(ctx)

	// assert
	for _, err := range []error{prefixError, middleError, otherError} {
		if err != nil {
			t.Fatal(err)
		}
	}

	if !slices.Equal(userNames(prefix), []string{"Ann"}) || !slices.Equal(userNames(middle), []string{"Bob"}) || !slices.Equal(userNames(other), []string{"Ann", "Bob", "Cid"}) {
		t.Errorf("got %v, %v and %v", userNames(prefix), userNames(middle), userNames(other))
	}
}

func TestLikeAndILikeWriteTheSQLOfTheDialect(t *testing.T) {
	// arrange
	postgresDB := fixtures[0].withoutConnection()
	quote := fixtures[0].dialect.QuoteIdentifier

	// act
	like, likeArguments, likeError := postgresDB.Source[User]().Where(func(u User) bool { return linq.Like(u.Name, "A%") }).ToSQL()
	ilike, ilikeArguments, ilikeError := postgresDB.Source[User]().Where(func(u User) bool { return linqpq.ILike(u.Name, "a%") }).ToSQL()

	// assert
	if likeError != nil || ilikeError != nil {
		t.Fatal(likeError, ilikeError)
	}

	column := quote("t0") + "." + quote("name")
	if !strings.HasSuffix(like, "WHERE ("+column+" LIKE $1 ESCAPE '!')") || !strings.HasSuffix(ilike, "WHERE ("+column+" ILIKE $1 ESCAPE '!')") ||
		!slices.Equal(likeArguments, []any{"A%"}) || !slices.Equal(ilikeArguments, []any{"a%"}) {
		t.Errorf("got:\n%s %v\n%s %v", like, likeArguments, ilike, ilikeArguments)
	}
}

func TestILikeSaysThatMySQLDoesNotHaveIt(t *testing.T) {
	// arrange
	db := fixtures[1].withoutConnection()

	// act
	_, _, err := db.Source[User]().Where(func(u User) bool { return linqpq.ILike(u.Name, "a%") }).ToSQL()

	// assert
	if err == nil || !strings.Contains(err.Error(), "linqpq.ILike") || !strings.Contains(err.Error(), "PostgreSQL") {
		t.Errorf("got %v, want an error that says linqpq.ILike only works on PostgreSQL", err)
	}
}

func TestAFunctionOfYourOwnPackageGetsTheSQLYouRegister(t *testing.T) {
	for _, fixture := range fixtures {
		quote := fixture.dialect.QuoteIdentifier

		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			registered := linq.Open(nil, fixture.dialect, linq.WithFunction("myfuncs", "Reverse", func(arguments []string) string {
				return "REVERSE(" + arguments[0] + ")"
			}))

			// act
			statement, _, err := registered.Source[User]().
				Where(func(u User) bool { return myfuncs.Reverse(u.Name) == "nnA" }).
				ToSQL()
			_, _, unregistered := fixture.withoutConnection().Source[User]().
				Where(func(u User) bool { return myfuncs.Reverse(u.Name) == "nnA" }).
				ToSQL()

			// assert
			if err != nil || !strings.Contains(statement, "(REVERSE("+quote("t0")+"."+quote("name")+") = ") {
				t.Errorf("got %q and %v, want REVERSE(name)", statement, err)
			}

			if unregistered == nil || !strings.Contains(unregistered.Error(), "myfuncs.Reverse") {
				t.Errorf("got %v, want an error that names myfuncs.Reverse", unregistered)
			}
		})
	}
}

func TestILikeIgnoresTheCaseOnEveryDatabase(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)
			typed := "_OB"

			// act
			prefix, prefixError := db.Source[User]().Where(func(u User) bool { return linq.ILike(u.Name, "a%") }).ToList(ctx)
			captured, capturedError := db.Source[User]().Where(func(u User) bool { return linq.ILike(u.Name, typed) }).ToList(ctx)
			other, otherError := db.Source[User]().Where(func(u User) bool { return !linq.ILike(u.Name, "%E") }).OrderBy(func(u User) any { return u.ID }).ToList(ctx)

			// assert
			for _, err := range []error{prefixError, capturedError, otherError} {
				if err != nil {
					t.Fatal(err)
				}
			}

			if !slices.Equal(userNames(prefix), []string{"Ann"}) || !slices.Equal(userNames(captured), []string{"Bob"}) || !slices.Equal(userNames(other), []string{"Ann", "Bob", "Cid"}) {
				t.Errorf("got %v, %v and %v", userNames(prefix), userNames(captured), userNames(other))
			}
		})
	}
}

func TestILikeLowersBothSidesSoTheCollationDoesNotMatter(t *testing.T) {
	// arrange
	db := fixtures[1].withoutConnection()

	// act
	statement, arguments, err := db.Source[User]().Where(func(u User) bool { return linq.ILike(u.Name, "a%") }).ToSQL()

	// assert
	if want := "WHERE (LOWER(`t0`.`name`) LIKE LOWER(?) ESCAPE '!')"; err != nil || !strings.HasSuffix(statement, want) || !slices.Equal(arguments, []any{"a%"}) {
		t.Errorf("got %s %v and %v, want it to end with %s", statement, arguments, err, want)
	}
}
