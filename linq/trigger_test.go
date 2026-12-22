package linq_test

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"testing"

	"github.com/The127/golinq/linq"
)

func TestBeforeInsertCanChangeTheEntity(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		db.Triggers[account]().BeforeInsert(func(_ context.Context, event *linq.Event[account]) error {
			event.Entity.Balance = 500
			return nil
		})

		session := db.NewSession()
		created := &account{Owner: "cid"}
		_ = session.Add(created)

		// act
		err := session.SaveChanges(context.Background())

		// assert
		row, _ := readAccount(t, conn, created.ID)
		if err != nil || row.Balance != 500 {
			t.Errorf("got %v and balance %d, want 500 from the trigger", err, row.Balance)
		}
	})
}

func TestTriggersOnlyRunForTheirKindAndTheirType(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		skipOnRqlite(t, "a Saved interceptor can't see the keys that the database gives before the batch is sent")

		// arrange
		var calls []string

		record := func(name string) linq.Trigger[account] {
			return func(context.Context, *linq.Event[account]) error {
				calls = append(calls, name)
				return nil
			}
		}

		db.Triggers[account]().
			BeforeInsert(record("before insert")).AfterInsert(record("after insert")).
			BeforeUpdate(record("before update")).AfterUpdate(record("after update")).
			BeforeDelete(record("before delete")).AfterDelete(record("after delete"))

		session := db.NewSession()
		accounts := loadAccounts(t, db, session)
		accounts["ann"].Balance = 1
		_ = session.Remove(accounts["bob"])
		_ = session.Add(&account{Owner: "cid"})
		_ = session.Add(&tag{Label: "not an account"})

		// act
		err := session.SaveChanges(context.Background())

		// assert
		want := []string{"before insert", "before update", "before delete", "after insert", "after update", "after delete"}
		if err != nil || len(calls) != len(want) {
			t.Fatalf("got %v and %v, want %v", err, calls, want)
		}

		for position := range want {
			if calls[position] != want[position] {
				t.Errorf("got %v, want %v", calls, want)
				break
			}
		}
	})
}

func TestTriggersOfOneKindRunInTheOrderTheyWereAdded(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		var order []int

		add := func(number int) linq.Trigger[tag] {
			return func(context.Context, *linq.Event[tag]) error {
				order = append(order, number)
				return nil
			}
		}

		db.Triggers[tag]().BeforeInsert(add(1)).BeforeInsert(add(2))
		db.Triggers[tag]().BeforeInsert(add(3))

		session := db.NewSession()
		_ = session.Add(&tag{Label: "x"})

		// act
		err := session.SaveChanges(context.Background())

		// assert
		if err != nil || len(order) != 3 || order[0] != 1 || order[1] != 2 || order[2] != 3 {
			t.Errorf("got %v and %v, want 1, 2, 3 each once", err, order)
		}
	})
}

func TestBeforeUpdateSeesWhatChanged(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		var balanceChanged, ownerChanged bool

		var oldBalance int

		db.Triggers[account]().BeforeUpdate(func(_ context.Context, event *linq.Event[account]) error {
			balanceChanged, ownerChanged, oldBalance = event.Changed("Balance"), event.Changed("Owner"), event.Old.Balance
			return nil
		})

		session := db.NewSession()
		accounts := loadAccounts(t, db, session)
		accounts["ann"].Balance = 1

		// act
		err := session.SaveChanges(context.Background())

		// assert
		if err != nil || !balanceChanged || ownerChanged || oldBalance != 100 {
			t.Errorf("got %v, balance changed %v, owner changed %v and old balance %d", err, balanceChanged, ownerChanged, oldBalance)
		}
	})
}

func TestBeforeTriggerCanAddAnAuditRowThatHasATriggerToo(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		tagTriggered := 0

		db.Triggers[account]().BeforeInsert(func(_ context.Context, event *linq.Event[account]) error {
			return event.Session.Add(&tag{Label: "new " + event.Entity.Owner})
		})
		db.Triggers[tag]().BeforeInsert(func(context.Context, *linq.Event[tag]) error {
			tagTriggered++
			return nil
		})

		session := db.NewSession()
		_ = session.Add(&account{Owner: "cid"})

		// act
		err := session.SaveChanges(context.Background())

		// assert
		if err != nil || countRows(t, conn, "tags") != 2 || tagTriggered != 1 {
			t.Errorf("got %v, %d tags and %d tag triggers, want the audit tag, and its own trigger once", err, countRows(t, conn, "tags"), tagTriggered)
		}
	})
}

func TestBeforeDeleteCanRefuse(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		refused := errors.New("accounts with money can't go")

		db.Triggers[account]().BeforeDelete(func(_ context.Context, event *linq.Event[account]) error {
			if event.Entity.Balance > 0 {
				return refused
			}

			return nil
		})

		session := db.NewSession()
		accounts := loadAccounts(t, db, session)
		_ = session.Remove(accounts["ann"])

		// act
		err := session.SaveChanges(context.Background())

		// assert
		if !errors.Is(err, refused) || countRows(t, conn, "accounts") != 2 {
			t.Errorf("got %v and %d accounts, want the refusal and both accounts", err, countRows(t, conn, "accounts"))
		}
	})
}

func TestAfterInsertSeesTheKeyAndRunsStatementsInTheTransaction(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		skipOnRqlite(t, "a Saved interceptor can't see the keys that the database gives before the batch is sent")

		// arrange
		db.Triggers[account]().AfterInsert(func(ctx context.Context, event *linq.Event[account]) error {
			_, err := event.Tx.ExecContext(ctx, `INSERT INTO tags (label) VALUES ('account `+strconv.Itoa(event.Entity.ID)+`')`)
			return err
		})

		session := db.NewSession()
		created := &account{Owner: "cid"}
		_ = session.Add(created)

		// act
		err := session.SaveChanges(context.Background())

		// assert
		var label string

		_ = conn.QueryRow(`SELECT label FROM tags ORDER BY id DESC LIMIT 1`).Scan(&label)

		if err != nil || created.ID == 0 || label != "account "+strconv.Itoa(created.ID) {
			t.Errorf("got %v, ID %d and the tag %q", err, created.ID, label)
		}
	})
}

func TestAfterTriggerErrorRollsBackEverything(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		skipOnRqlite(t, "a Saved interceptor can't see the keys that the database gives before the batch is sent")

		// arrange
		refused := errors.New("no")

		db.Triggers[tag]().AfterInsert(func(context.Context, *linq.Event[tag]) error { return refused })

		session := db.NewSession()
		_ = session.Add(&account{Owner: "cid"})
		_ = session.Add(&tag{Label: "x"})

		// act
		err := session.SaveChanges(context.Background())

		// assert
		if !errors.Is(err, refused) || countRows(t, conn, "accounts") != 2 || countRows(t, conn, "tags") != 1 {
			t.Errorf("got %v, %d accounts and %d tags, want nothing written", err, countRows(t, conn, "accounts"), countRows(t, conn, "tags"))
		}
	})
}

func TestAfterCommitRunsOnceTheRowsAreInTheDatabase(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		var kinds []linq.ChangeKind

		var rowsThen int

		db.Triggers[account]().AfterCommit(func(_ context.Context, event *linq.Event[account]) {
			kinds = append(kinds, event.Kind)
			rowsThen = countRows(t, conn, "accounts")
		})

		session := db.NewSession()
		accounts := loadAccounts(t, db, session)
		accounts["ann"].Balance = 1
		_ = session.Add(&account{Owner: "cid"})

		// act
		err := session.SaveChanges(context.Background())

		// assert
		if err != nil || len(kinds) != 2 || kinds[0] != linq.ChangeInsert || kinds[1] != linq.ChangeUpdate || rowsThen != 3 {
			t.Errorf("got %v, %v and %d rows, want an insert and an update after the commit", err, kinds, rowsThen)
		}
	})
}
