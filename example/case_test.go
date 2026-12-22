package example

import (
	"context"
	"slices"
	"testing"
)

func TestIfAndSwitchBecomeACase(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)
			bonus := 5

			// act
			chosen, chosenErr := db.Source[User]().Where(func(u User) bool {
				if u.Age >= 40 {
					return true
				}

				if u.Email == nil {
					return false
				}

				return u.Age < 25
			}).CountRows(ctx)
			groups, groupsErr := db.Source[User]().OrderBy(func(u User) any { return u.ID }).Select(groupOf).ToList(ctx)
			byName, byNameErr := db.Source[User]().OrderBy(func(u User) any { return u.ID }).Select(func(u User) int {
				switch u.Name {
				case "Ann", "Bob":
					return 1
				case "Cid":
					return 2
				}

				return 3
			}).ToList(ctx)
			ordered, orderedErr := db.Source[User]().OrderBy(func(u User) any {
				if u.Age > 20 {
					return 0
				} else {
					return 1
				}
			}).ThenBy(func(u User) any { return u.ID }).ToList(ctx)
			captured, capturedErr := db.Source[User]().OrderBy(func(u User) any { return u.ID }).Select(func(u User) int {
				if u.Age > 20 {
					if u.Age > 40 {
						return bonus * 2
					}

					return bonus
				}

				return 0
			}).ToList(ctx)

			// assert
			for _, failure := range []error{chosenErr, groupsErr, byNameErr, orderedErr, capturedErr} {
				if failure != nil {
					t.Fatal(failure)
				}
			}

			names := make([]string, len(ordered))
			for index, user := range ordered {
				names[index] = user.Name
			}

			wantGroups := []string{"adult", "minor", "senior", "adult"}
			if chosen != 2 || !slices.Equal(groups, wantGroups) || !slices.Equal(byName, []int{1, 1, 2, 3}) ||
				!slices.Equal(names, []string{"Ann", "Cid", "Dee", "Bob"}) || !slices.Equal(captured, []int{5, 0, 10, 5}) {
				t.Errorf("got %d, %v, %v, %v and %v, want 2, the groups, 1 1 2 3, Ann Cid Dee Bob and 5 0 10 5", chosen, groups, byName, names, captured)
			}
		})
	}
}

func groupOf(u User) string {
	switch {
	case u.Age < 18:
		return "minor"
	case u.Age < 40:
		return "adult"
	default:
		return "senior"
	}
}
