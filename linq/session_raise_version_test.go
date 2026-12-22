package linq_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/The127/golinq/linq"
)

func TestRaiseVersionRaisesTheVersionOfARowThatHasNoOtherChange(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		ann := loadAccounts(t, db, session)["ann"]

		// act
		raiseError := session.RaiseVersion(ann)
		saveError := session.SaveChanges(context.Background())

		// assert
		stored, _ := readAccount(t, conn, 1)
		if raiseError != nil || saveError != nil || stored.Version != 2 || ann.Version != 2 || stored.Balance != 100 {
			t.Errorf("got %v and %v, stored %+v and the entity at version %d, want version 2 and nothing else changed", raiseError, saveError, stored, ann.Version)
		}
	})
}

func TestRaiseVersionRaisesTheVersionOnceOnly(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		ann := loadAccounts(t, db, session)["ann"]

		if err := session.RaiseVersion(ann); err != nil {
			t.Fatal(err)
		}

		if err := session.SaveChanges(context.Background()); err != nil {
			t.Fatal(err)
		}

		// act
		err := session.SaveChanges(context.Background())

		// assert
		stored, _ := readAccount(t, conn, 1)
		if err != nil || stored.Version != 2 {
			t.Errorf("got %v and %+v, want version 2 after the second save", err, stored)
		}
	})
}

func TestRaiseVersionFailsTheSaveIfSomeoneChangedTheRowInBetween(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		ann := loadAccounts(t, db, session)["ann"]

		other := db.NewSession()
		otherAnn := loadAccounts(t, db, other)["ann"]
		otherAnn.Balance = 1

		if err := other.SaveChanges(context.Background()); err != nil {
			t.Fatal(err)
		}

		if err := session.RaiseVersion(ann); err != nil {
			t.Fatal(err)
		}

		if err := session.Add(&tag{Label: "blue"}); err != nil {
			t.Fatal(err)
		}

		// act
		err := session.SaveChanges(context.Background())

		// assert
		if !errors.Is(err, linq.ErrConcurrencyConflict) || countTags(t, conn) != 1 {
			t.Errorf("got %v and %d tags, want a conflict and the one tag that was there", err, countTags(t, conn))
		}
	})
}

func TestRaiseVersionFailsTheSaveOfAnotherSessionThatReadTheRow(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		checking, reader := db.NewSession(), db.NewSession()
		checkedAnn, readAnn := loadAccounts(t, db, checking)["ann"], loadAccounts(t, db, reader)["ann"]

		if err := checking.RaiseVersion(checkedAnn); err != nil {
			t.Fatal(err)
		}

		if err := checking.SaveChanges(context.Background()); err != nil {
			t.Fatal(err)
		}

		// act
		readAnn.Balance = 2
		err := reader.SaveChanges(context.Background())

		// assert
		if !errors.Is(err, linq.ErrConcurrencyConflict) {
			t.Errorf("got %v, want a conflict", err)
		}
	})
}

func TestRaiseVersionRefusesAnEntityWithoutAVersion(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		session := db.NewSession()

		// act
		err := session.RaiseVersion(&tag{ID: 1, Label: "red"})

		// assert
		if err == nil {
			t.Error("got no error, want one that says tag has no version")
		}
	})
}

func TestRaiseVersionRefusesAnAddedEntity(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		session := db.NewSession()
		added := &account{Owner: "dan"}

		if err := session.Add(added); err != nil {
			t.Fatal(err)
		}

		// act
		err := session.RaiseVersion(added)

		// assert
		if err == nil {
			t.Error("got no error, want one that says an added account has no row yet")
		}
	})
}
