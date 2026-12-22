package example

import (
	"context"
	"testing"
)

type halfAge struct {
	Name string
	Half float64
}

type negatedAge struct{ Opposite int }

func TestAConversionToAFloatKeepsTheFractionOfADivision(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			rows, err := db.Source[User]().
				Where(func(u User) bool { return float64(u.Age)/2 > 11.2 }).
				OrderBy(func(u User) any { return u.ID }).
				Select(func(u User) halfAge { return halfAge{Name: u.Name, Half: float64(u.Age) / 2} }).
				ToList(ctx)

			// assert
			if err != nil || len(rows) != 2 || rows[0] != (halfAge{"Ann", 15}) || rows[1] != (halfAge{"Cid", 22.5}) {
				t.Errorf("got %v (%v), want Ann 15 and Cid 22.5", rows, err)
			}
		})
	}
}

func TestAConversionFromAFloatToAnIntegerDropsTheFraction(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			rows, err := db.Source[User]().
				OrderBy(func(u User) any { return u.ID }).
				Select(func(u User) negatedAge { return negatedAge{Opposite: int(float64(u.Age) * 0.45)} }).
				ToList(ctx)

			// assert
			want := []negatedAge{{13}, {7}, {20}, {9}}
			if err != nil || len(rows) != 4 || rows[0] != want[0] || rows[1] != want[1] || rows[2] != want[2] || rows[3] != want[3] {
				t.Errorf("got %v (%v), want %v, which Go truncates", rows, err, want)
			}
		})
	}
}

func TestAConversionBetweenIntegerTypesChangesNothing(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)
			var limit int64 = 20

			// act
			count, err := db.Source[User]().Where(func(u User) bool { return int64(u.Age) > limit }).CountRows(ctx)

			// assert
			if err != nil || count != 3 {
				t.Errorf("got %d (%v), want 3", count, err)
			}
		})
	}
}

func TestAMinusSignNegatesAValue(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			count, countErr := db.Source[User]().Where(func(u User) bool { return -u.Age < -20 }).CountRows(ctx)
			rows, err := db.Source[User]().
				OrderBy(func(u User) any { return -u.Age }).
				Select(func(u User) negatedAge { return negatedAge{Opposite: -u.Age} }).
				Take(1).
				ToList(ctx)

			// assert
			if countErr != nil || err != nil || count != 3 || len(rows) != 1 || rows[0].Opposite != -45 {
				t.Errorf("got %d (%v) and %v (%v), want 3 and the oldest user, -45", count, countErr, rows, err)
			}
		})
	}
}
