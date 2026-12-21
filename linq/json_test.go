package linq_test

import (
	"context"
	"database/sql"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/The127/golinq/linq"
)

type preferences struct {
	Theme string
	Sizes map[string]int
	Score float64
}

type profile struct {
	ID       int
	Name     string
	Settings preferences  `db:",json"`
	Tags     []string     `db:",json"`
	Extra    *preferences `db:",json"`
}

func newProfile() *profile {
	return &profile{Name: "ann", Settings: preferences{Theme: "dark", Sizes: map[string]int{"font": 12}}, Tags: []string{"a", "b"}}
}

func saveProfile(t *testing.T, db *linq.DB, created *profile) {
	t.Helper()

	session := db.NewSession()
	if err := session.Add(created); err != nil {
		t.Fatal(err)
	}

	if err := session.SaveChanges(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestJSONFieldsAreWrittenAndReadBack(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		created := newProfile()
		created.Extra = &preferences{Theme: "light"}

		// act
		saveProfile(t, db, created)
		read, err := db.NewSession().Source[profile]().Find(context.Background(), created.ID)

		// assert
		if err != nil || !reflect.DeepEqual(read, created) {
			t.Errorf("got %+v and %v, want %+v", read, err, created)
		}

		secondTag := `SELECT tags->>1 FROM profiles`
		if strings.Contains(t.Name(), "mysql") {
			secondTag = `SELECT JSON_UNQUOTE(JSON_EXTRACT(tags, '$[1]')) FROM profiles`
		}

		var stored string
		if err := conn.QueryRow(secondTag).Scan(&stored); err != nil || stored != "b" {
			t.Errorf("got %q and %v, want the database to see the JSON array", stored, err)
		}
	})
}

func TestANilPointerOfAJSONFieldIsNull(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		created := newProfile()

		// act
		saveProfile(t, db, created)

		// assert
		var isNull bool
		if err := conn.QueryRow(`SELECT extra IS NULL FROM profiles`).Scan(&isNull); err != nil || !isNull {
			t.Errorf("got %v and %v, want extra to be NULL", isNull, err)
		}

		read, err := db.NewSession().Source[profile]().Find(context.Background(), created.ID)
		if err != nil || read.Extra != nil {
			t.Errorf("got %+v and %v, want a nil Extra", read, err)
		}
	})
}

func TestAChangeInsideAJSONFieldIsSaved(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		created := newProfile()
		saveProfile(t, db, created)

		session := db.NewSession()
		loaded, _ := session.Source[profile]().Find(context.Background(), created.ID)

		// act
		loaded.Settings.Sizes["font"] = 20
		loaded.Tags = append(loaded.Tags, "c")
		err := session.SaveChanges(context.Background())

		// assert
		read, readError := db.NewSession().Source[profile]().Find(context.Background(), created.ID)
		if err != nil || readError != nil || read.Settings.Sizes["font"] != 20 || len(read.Tags) != 3 {
			t.Errorf("got %+v, %v and %v, want font 20 and three tags", read, err, readError)
		}
	})
}

func TestAJSONFieldThatDidNotChangeWritesNothing(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		created := newProfile()
		saveProfile(t, db, created)

		var saves int

		db.OnSaved(func(context.Context, *linq.SaveContext) error {
			saves++
			return nil
		})

		session := db.NewSession()
		loaded, _ := session.Source[profile]().Find(context.Background(), created.ID)
		loaded.Settings.Sizes["font"] = 12 // the value it has

		// act
		err := session.SaveChanges(context.Background())

		// assert
		if err != nil || saves != 0 {
			t.Errorf("got %v and %d saves, want nothing to write", err, saves)
		}
	})
}

func TestTheOldValueOfAJSONFieldIsAvailableToInterceptors(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		created := newProfile()
		saveProfile(t, db, created)

		var oldTheme string

		var themeChanged bool

		db.OnSaving(func(_ context.Context, save *linq.SaveContext) error {
			for _, change := range save.Changes {
				if _, old, isProfile := linq.As[profile](change); isProfile && old != nil {
					oldTheme, themeChanged = old.Settings.Theme, change.Changed("Settings")
				}
			}

			return nil
		})

		session := db.NewSession()
		loaded, _ := session.Source[profile]().Find(context.Background(), created.ID)
		loaded.Settings = preferences{Theme: "light"}

		// act
		err := session.SaveChanges(context.Background())

		// assert
		if err != nil || oldTheme != "dark" || !themeChanged {
			t.Errorf("got %v, old theme %q and changed %v", err, oldTheme, themeChanged)
		}
	})
}

type untagged struct {
	ID       int
	Settings preferences
}

func TestAStructWithoutTheTagSaysHowToStoreItAsJSON(t *testing.T) {
	db := linq.Open(nil, sessionDialects["postgres"])

	_, _, err := db.Source[untagged]().ToSQL()

	if err == nil || !strings.Contains(err.Error(), `db:",json"`) {
		t.Errorf("got %v, want an error that names the json tag", err)
	}
}

type unsupportedJSON struct {
	ID   int
	Call func() `db:",json"`
}

func TestAFieldThatJSONCannotStoreIsRefused(t *testing.T) {
	db := linq.Open(nil, sessionDialects["postgres"])

	_, _, err := db.Source[unsupportedJSON]().ToSQL()

	if err == nil || !strings.Contains(err.Error(), "can't be stored as JSON") {
		t.Errorf("got %v", err)
	}
}

func TestAJSONFieldThatCannotBeEncodedFailsTheSave(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		created := newProfile()
		created.Settings.Score = math.NaN()

		session := db.NewSession()
		_ = session.Add(created)

		// act
		err := session.SaveChanges(context.Background())

		// assert
		var count int

		_ = conn.QueryRow(`SELECT COUNT(*) FROM profiles`).Scan(&count)

		if err == nil || !strings.Contains(err.Error(), "JSON") || count != 0 {
			t.Errorf("got %v and %d rows, want an error about JSON and nothing written", err, count)
		}
	})
}
