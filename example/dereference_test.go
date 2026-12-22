package example

import (
	"context"
	"testing"
)

func TestAPointerFieldCanBeDereferencedInALambda(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)
			wanted := "dee@example.com"

			// act
			byValue, valueErr := db.Source[User]().Where(func(u User) bool { return u.Email != nil && *u.Email == "ann@example.com" }).CountRows(ctx)
			byCaptured, capturedErr := db.Source[User]().Where(func(u User) bool { return u.Email != nil && *u.Email == wanted }).CountRows(ctx)
			ordered, orderedErr := db.Source[User]().
				Where(func(u User) bool { return u.Email != nil }).
				OrderByDescending(func(u User) any { return *u.Email }).
				First(ctx)

			// assert
			for _, err := range []error{valueErr, capturedErr, orderedErr} {
				if err != nil {
					t.Fatal(err)
				}
			}

			if byValue != 1 || byCaptured != 1 || ordered.Name != "Dee" {
				t.Errorf("got %d, %d and %s, want 1, 1 and Dee", byValue, byCaptured, ordered.Name)
			}
		})
	}
}
