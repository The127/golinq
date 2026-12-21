package linq_test

import (
	"context"
	"database/sql"
	"slices"
	"testing"

	"github.com/The127/golinq/linq"
)

func TestExecuteUpdateSetsAJSONField(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		withProfiles(t, db)

		replacement := preferences{Theme: "neon", Sizes: map[string]int{"font": 30}}
		tags := []string{"x", "y"}

		// act
		changed, err := db.Source[profile]().
			Where(func(p profile) bool { return p.Name == "ann" }).
			ExecuteUpdate(context.Background(), func(p profile) profile { return profile{Settings: replacement, Tags: tags} })

		// assert
		found, readErr := db.Source[profile]().Where(func(p profile) bool { return p.Name == "ann" }).First(context.Background())
		if err != nil || changed != 1 || readErr != nil || found.Settings.Theme != "neon" || found.Settings.Sizes["font"] != 30 || !slices.Equal(found.Tags, tags) {
			t.Errorf("got %d (%v) and %+v (%v)", changed, err, found, readErr)
		}
	})
}

func TestExecuteUpdateSetsAJSONFieldToNull(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		withProfiles(t, db)

		var none *preferences

		// act
		_, err := db.Source[profile]().
			Where(func(p profile) bool { return p.Name == "cid" }).
			ExecuteUpdate(context.Background(), func(p profile) profile { return profile{Extra: none} })

		// assert
		found, readErr := db.Source[profile]().Where(func(p profile) bool { return p.Name == "cid" }).First(context.Background())
		if err != nil || readErr != nil || found.Extra != nil {
			t.Errorf("got %+v (%v and %v), want no extra", found, err, readErr)
		}
	})
}
