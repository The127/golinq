package linq_test

import (
	"context"
	"database/sql"
	"slices"
	"testing"
	"unicode/utf8"

	"github.com/The127/golinq/linq"
)

// The accounts are ann (3 letters), bob (3) and héllo, which has 5 characters and 6 bytes in UTF-8.
func TestLenCountsBytesAndRuneCountCountsCharacters(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		if _, err := conn.Exec(`INSERT INTO accounts (owner, balance, note, version) VALUES ('héllo', 1, NULL, 1)`); err != nil {
			t.Fatal(err)
		}

		// act
		bytes, bytesErr := db.Source[account]().OrderBy(func(a account) any { return a.ID }).Select(func(a account) int { return len(a.Owner) }).ToList(context.Background())
		characters, charactersErr := db.Source[account]().OrderBy(func(a account) any { return a.ID }).Select(func(a account) int { return utf8.RuneCountInString(a.Owner) }).ToList(context.Background())
		longer, longerErr := db.Source[account]().Where(func(a account) bool { return len(a.Owner) > 5 }).CountRows(context.Background())
		fewer, fewerErr := db.Source[account]().Where(func(a account) bool { return utf8.RuneCountInString(a.Owner) > 4 }).CountRows(context.Background())

		// assert
		for _, failure := range []error{bytesErr, charactersErr, longerErr, fewerErr} {
			if failure != nil {
				t.Fatal(failure)
			}
		}

		if !slices.Equal(bytes, []int{3, 3, 6}) || !slices.Equal(characters, []int{3, 3, 5}) || longer != 1 || fewer != 1 {
			t.Errorf("got %v, %v, %d and %d, want 3 3 6, 3 3 5, 1 and 1", bytes, characters, longer, fewer)
		}
	})
}
