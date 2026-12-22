package example

import (
	"context"
	"testing"
	"time"
)

// The users of the test data were all created when the fixture ran, so a time an hour ago is
// before every row and a time an hour from now is after every row.
func TestAWhereComparesATimeWithAfterBeforeAndEqual(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)
			anHourAgo, inAnHour := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)

			// act
			createdAfter, afterErr := db.Source[User]().Where(func(u User) bool { return u.CreatedAt.After(anHourAgo) }).CountRows(ctx)
			createdBefore, beforeErr := db.Source[User]().Where(func(u User) bool { return u.CreatedAt.Before(inAnHour) }).CountRows(ctx)
			notAfter, notAfterErr := db.Source[User]().Where(func(u User) bool { return !u.CreatedAt.After(inAnHour) }).CountRows(ctx)
			none, noneErr := db.Source[User]().Where(func(u User) bool { return u.CreatedAt.Before(anHourAgo) }).CountRows(ctx)
			first, err := db.Source[User]().OrderBy(func(u User) any { return u.ID }).First(ctx)
			same, sameErr := db.Source[User]().Where(func(u User) bool { return u.CreatedAt.Equal(first.CreatedAt) }).CountRows(ctx)
			constant, constantErr := db.Source[User]().Where(func(u User) bool { return u.CreatedAt.After(time.Now().Add(-time.Hour)) }).CountRows(ctx)

			// assert
			for _, failure := range []error{afterErr, beforeErr, notAfterErr, noneErr, err, sameErr, constantErr} {
				if failure != nil {
					t.Fatal(failure)
				}
			}

			if createdAfter != 4 || createdBefore != 4 || notAfter != 4 || none != 0 || same < 1 || constant != 4 {
				t.Errorf("got %d, %d, %d, %d, %d and %d, want 4, 4, 4, 0, at least 1 and 4", createdAfter, createdBefore, notAfter, none, same, constant)
			}
		})
	}
}

func TestATimeInASubqueryAndASelectCompares(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)
			anHourAgo := time.Now().Add(-time.Hour)

			// act
			found, err := db.Source[Order]().Where(func(o Order) bool {
				return db.Source[User]().Where(func(u User) bool { return u.ID == o.UserID && u.CreatedAt.After(anHourAgo) }).Any()
			}).CountRows(ctx)

			// assert
			if err != nil || found != 3 {
				t.Errorf("got %d (%v), want the 3 orders of recent users", found, err)
			}
		})
	}
}
