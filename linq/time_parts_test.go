package linq_test

import (
	"context"
	"database/sql"
	"slices"
	"testing"
	"time"

	"github.com/The127/golinq/linq"
)

func TestThePartsOfATimeWorkOnEveryDatabase(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		session := db.NewSession()
		if err := session.Add(&job{Title: "build", CreatedAt: time.Date(2024, time.March, 15, 13, 45, 30, 0, time.UTC)}); err != nil {
			t.Fatal(err)
		}

		if err := session.SaveChanges(context.Background()); err != nil {
			t.Fatal(err)
		}

		// act
		year, yearErr := db.Source[job]().Select(func(j job) int { return j.CreatedAt.Year() }).First(context.Background())
		month, monthErr := db.Source[job]().Select(func(j job) int { return int(j.CreatedAt.Month()) }).First(context.Background())
		day, dayErr := db.Source[job]().Select(func(j job) int { return j.CreatedAt.Day() }).First(context.Background())
		hour, hourErr := db.Source[job]().Select(func(j job) int { return j.CreatedAt.Hour() }).First(context.Background())
		minute, minuteErr := db.Source[job]().Select(func(j job) int { return j.CreatedAt.Minute() }).First(context.Background())
		second, secondErr := db.Source[job]().Select(func(j job) int { return j.CreatedAt.Second() }).First(context.Background())
		inMarch, marchErr := db.Source[job]().Where(func(j job) bool { return j.CreatedAt.Month() == time.March && j.CreatedAt.Year() == 2024 }).CountRows(context.Background())

		// assert
		for _, failure := range []error{yearErr, monthErr, dayErr, hourErr, minuteErr, secondErr, marchErr} {
			if failure != nil {
				t.Fatal(failure)
			}
		}

		got := []int{year, month, day, hour, minute, second, int(inMarch)}
		if !slices.Equal(got, []int{2024, 3, 15, 13, 45, 30, 1}) {
			t.Errorf("got %v, want 2024 3 15 13 45 30 and 1", got)
		}
	})
}
