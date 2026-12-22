package linq_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/The127/golinq/dialect/rqlite"
	"github.com/The127/golinq/linq"
)

// scriptedBatches is a database that answers a batch with what the test says, and keeps the batch.
type scriptedBatches struct {
	answer func(statements []linq.BatchStatement) ([]linq.BatchResult, error)
	sent   [][]linq.BatchStatement
}

func (script *scriptedBatches) Connect(context.Context) (driver.Conn, error) {
	return scriptedConn{script}, nil
}

func (*scriptedBatches) Driver() driver.Driver { return nil }

type scriptedConn struct{ script *scriptedBatches }

func (scriptedConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not scripted") }
func (scriptedConn) Close() error                        { return nil }
func (scriptedConn) Begin() (driver.Tx, error)           { return nil, errors.New("not scripted") }

func (conn scriptedConn) RunBatch(_ context.Context, statements []linq.BatchStatement) ([]linq.BatchResult, error) {
	conn.script.sent = append(conn.script.sent, statements)

	return conn.script.answer(statements)
}

// plainConn is a connection that can't run a batch.
type plainConn struct{ scriptedConn }

func (plainConn) RunBatch() {}

type plainConnector struct{}

func (plainConnector) Connect(context.Context) (driver.Conn, error) { return plainConn{}, nil }
func (plainConnector) Driver() driver.Driver                        { return nil }

func openScripted(answer func([]linq.BatchStatement) ([]linq.BatchResult, error)) (*linq.DB, *scriptedBatches) {
	script := &scriptedBatches{answer: answer}

	return linq.Open(sql.OpenDB(script), rqlite.Dialect{}), script
}

func answerWith(results []linq.BatchResult, err error) func([]linq.BatchStatement) ([]linq.BatchResult, error) {
	return func([]linq.BatchStatement) ([]linq.BatchResult, error) { return results, err }
}

func TestABatchErrorBecomesTheErrorOfTheChangeThatItBelongsTo(t *testing.T) {
	// arrange
	db, _ := openScripted(answerWith(nil, &linq.BatchError{Index: 0, Err: errors.New("UNIQUE constraint failed: tags.label")}))
	session := db.NewSession()
	_ = session.Add(&tag{Label: "a"})

	// act
	err := session.SaveChanges(context.Background())

	// assert
	var failure *linq.DatabaseError
	if !errors.Is(err, linq.ErrUniqueViolation) || !errors.As(err, &failure) || failure.Table != "tags" {
		t.Errorf("got %v, want a unique violation of tags", err)
	}
}

func TestABatchErrorOfAQueuedStatementHasNoTable(t *testing.T) {
	// arrange
	db, _ := openScripted(answerWith(nil, &linq.BatchError{Index: 1, Err: errors.New("UNIQUE constraint failed: audits.id")}))

	db.OnSaved(func(ctx context.Context, save *linq.SaveContext) error {
		_, err := save.Tx.ExecContext(ctx, `INSERT INTO audits (id) VALUES (?)`, 1)

		return err
	})

	session := db.NewSession()
	_ = session.Add(&stamp{ID: "x", Text: "first"})

	// act
	err := session.SaveChanges(context.Background())

	// assert
	var failure *linq.DatabaseError
	if !errors.Is(err, linq.ErrUniqueViolation) || !errors.As(err, &failure) || failure.Table != "audits" {
		t.Errorf("got %v, want a unique violation of audits", err)
	}
}

func TestAnErrorThatIsNotABatchErrorIsReturnedAsItIs(t *testing.T) {
	// arrange
	broken := errors.New("the node is gone")
	db, _ := openScripted(answerWith(nil, broken))
	session := db.NewSession()
	_ = session.Add(&stamp{ID: "x", Text: "first"})

	// act
	err := session.SaveChanges(context.Background())

	// assert
	if !errors.Is(err, broken) {
		t.Errorf("got %v, want %v", err, broken)
	}
}

func TestADriverThatCantRunABatchIsAnError(t *testing.T) {
	// arrange
	db := linq.Open(sql.OpenDB(plainConnector{}), rqlite.Dialect{})
	session := db.NewSession()
	_ = session.Add(&stamp{ID: "x", Text: "first"})

	// act
	err := session.SaveChanges(context.Background())

	// assert
	if err == nil {
		t.Error("want an error")
	}
}

func TestAClosedDatabaseIsAnError(t *testing.T) {
	// arrange
	conn := sql.OpenDB(&scriptedBatches{})
	_ = conn.Close()

	session := linq.Open(conn, rqlite.Dialect{}).NewSession()
	_ = session.Add(&stamp{ID: "x", Text: "first"})

	// act
	err := session.SaveChanges(context.Background())

	// assert
	if err == nil {
		t.Error("want an error")
	}
}

func TestAnAnswerWithoutTheGivenValuesIsAnErrorAndLeavesTheEntityAlone(t *testing.T) {
	// arrange
	db, _ := openScripted(answerWith([]linq.BatchResult{{}}, nil))
	session := db.NewSession()
	created := &tag{Label: "a"}
	_ = session.Add(created)

	// act
	err := session.SaveChanges(context.Background())

	// assert
	if !errors.Is(err, sql.ErrNoRows) || created.ID != 0 {
		t.Errorf("got %v and key %d, want ErrNoRows and no key", err, created.ID)
	}
}

func TestAnErrorOfASavedInterceptorSendsNothing(t *testing.T) {
	// arrange
	db, script := openScripted(answerWith(nil, nil))
	refused := errors.New("not today")

	db.OnSaved(func(context.Context, *linq.SaveContext) error { return refused })

	session := db.NewSession()
	_ = session.Add(&stamp{ID: "x", Text: "first"})

	// act
	err := session.SaveChanges(context.Background())

	// assert
	if !errors.Is(err, refused) || len(script.sent) != 0 {
		t.Errorf("got %v and %d batches, want the error and none", err, len(script.sent))
	}
}

// stamp has a key that the application gives, so the database tells nothing after the insert.
type stamp struct {
	ID   string
	Text string
}

// onlyAKey has nothing to insert but the key that the database gives.
type onlyAKey struct {
	ID int
}

func TestAnEntityWithNothingToInsertIsAnError(t *testing.T) {
	// arrange
	db, script := openScripted(answerWith(nil, nil))
	session := db.NewSession()
	_ = session.Add(&onlyAKey{})

	// act
	err := session.SaveChanges(context.Background())

	// assert
	if err == nil || len(script.sent) != 0 {
		t.Errorf("got %v and %d batches, want an error and none", err, len(script.sent))
	}
}

func TestAChangedKeyIsAnErrorBeforeAnythingIsSent(t *testing.T) {
	// arrange
	db, script := openScripted(answerWith(nil, nil))
	session := db.NewSession()
	row := &tag{ID: 1, Label: "a"}
	_ = session.Attach(row)
	row.ID = 2

	// act
	err := session.SaveChanges(context.Background())

	// assert
	if err == nil || len(script.sent) != 0 {
		t.Errorf("got %v and %d batches, want an error and none", err, len(script.sent))
	}
}

// withoutReturning is a batch dialect for a database that can't return the columns of an INSERT.
type withoutReturning struct {
	linq.Dialect
}

func (withoutReturning) FailWithoutChange() string { return rqlite.Dialect{}.FailWithoutChange() }
func (withoutReturning) CreateKeyStore() string    { return rqlite.Dialect{}.CreateKeyStore() }
func (withoutReturning) DropKeyStore() string      { return rqlite.Dialect{}.DropKeyStore() }
func (withoutReturning) StoreRow(slot int) string  { return rqlite.Dialect{}.StoreRow(slot) }
func (withoutReturning) StoredColumn(slot int, table, column string) string {
	return rqlite.Dialect{}.StoredColumn(slot, table, column)
}

func TestADialectThatCantReturnValuesCantInsertAGeneratedKey(t *testing.T) {
	// arrange
	script := &scriptedBatches{answer: answerWith(nil, nil)}
	session := linq.Open(sql.OpenDB(script), withoutReturning{rqlite.Dialect{}}).NewSession()
	_ = session.Add(&tag{Label: "a"})

	// act
	err := session.SaveChanges(context.Background())

	// assert
	if err == nil || len(script.sent) != 0 {
		t.Errorf("got %v and %d batches, want an error and none", err, len(script.sent))
	}
}

func TestAChildOfANewParentReadsTheKeyFromTheBatch(t *testing.T) {
	// arrange
	db, script := openScripted(func(statements []linq.BatchStatement) ([]linq.BatchResult, error) {
		results := make([]linq.BatchResult, len(statements))
		results[1] = linq.BatchResult{Columns: []string{"id"}, Rows: [][]driver.Value{{int64(7)}}}
		results[3] = linq.BatchResult{Columns: []string{"id"}, Rows: [][]driver.Value{{int64(8)}}}

		return results, nil
	})

	session := db.NewSession()
	docs := &folder{Name: "docs"}
	docs.Files.Rows = append(docs.Files.Rows, &file{Name: "a"})
	_ = session.Add(docs)

	// act
	err := session.SaveChanges(context.Background())

	// assert
	if err != nil || docs.ID != 7 || docs.Files.Rows[0].FolderID != 7 || docs.Files.Rows[0].ID != 8 || len(script.sent) != 1 {
		t.Fatalf("got %v, folder %d, child %+v", err, docs.ID, docs.Files.Rows[0])
	}

	sent, dialect := script.sent[0], rqlite.Dialect{}
	if len(sent) != 5 || sent[0].SQL != dialect.CreateKeyStore() || sent[4].SQL != dialect.DropKeyStore() || len(sent[3].Arguments) != 1 {
		t.Errorf("got %d statements: %+v", len(sent), sent)
	}
}

func TestAChangeOfAChildThatWaitsForItsNewParentIsWrittenAfterTheParent(t *testing.T) {
	// arrange
	db, script := openScripted(func(statements []linq.BatchStatement) ([]linq.BatchResult, error) {
		results := make([]linq.BatchResult, len(statements))
		results[1] = linq.BatchResult{Columns: []string{"id"}, Rows: [][]driver.Value{{int64(9)}}}

		return results, nil
	})

	session := db.NewSession()
	moved := &file{ID: 5, Name: "a", FolderID: 1}
	_ = session.Attach(moved)

	fresh := &folder{Name: "fresh"}
	fresh.Files.Rows = append(fresh.Files.Rows, moved)
	_ = session.Add(fresh)

	// act
	err := session.SaveChanges(context.Background())

	// assert
	if err != nil || fresh.ID != 9 || moved.FolderID != 9 || len(script.sent) != 1 {
		t.Fatalf("got %v, folder %d and the file in folder %d", err, fresh.ID, moved.FolderID)
	}
}

func TestAnEntityThatFailsToSettleGivesBackWhatTheEarlierOnesGot(t *testing.T) {
	// arrange
	db, _ := openScripted(answerWith([]linq.BatchResult{{Columns: []string{"id"}, Rows: [][]driver.Value{{int64(4)}}}, {}}, nil))
	session := db.NewSession()
	first, second := &tag{Label: "a"}, &tag{Label: "b"}
	_ = session.Add(first)
	_ = session.Add(second)

	// act
	err := session.SaveChanges(context.Background())

	// assert
	if !errors.Is(err, sql.ErrNoRows) || first.ID != 0 || second.ID != 0 {
		t.Errorf("got %v and keys %d and %d, want ErrNoRows and no keys", err, first.ID, second.ID)
	}
}

// bin can't hold the key of its shelf, so nothing that links them can be saved.
type shelf struct {
	ID   int
	Name string
	Bins linq.OneToMany[bin]
}

type bin struct {
	ID      int
	ShelfID time.Time
	Shelf   linq.ManyToOne[shelf]
}

func TestAForeignKeyThatCantHoldTheKeyOfANewParentIsRefusedBeforeAnythingIsSent(t *testing.T) {
	// arrange
	db, script := openScripted(answerWith(nil, nil))
	session := db.NewSession()
	rack := &shelf{}
	rack.Bins.Rows = append(rack.Bins.Rows, &bin{})

	if err := session.Add(rack); err != nil {
		t.Fatal(err)
	}

	// act
	err := session.SaveChanges(context.Background())

	// assert
	if err == nil || len(script.sent) != 0 {
		t.Errorf("got %v and %d batches, want an error and none", err, len(script.sent))
	}
}

func TestAForeignKeyThatCantHoldTheKeyOfANewParentIsRefusedForAnAttachedChild(t *testing.T) {
	// arrange
	db, script := openScripted(answerWith(nil, nil))
	session := db.NewSession()
	moved := &bin{ID: 3}

	if err := session.Attach(moved); err != nil {
		t.Fatal(err)
	}

	rack := &shelf{Name: "new"}
	rack.Bins.Rows = append(rack.Bins.Rows, moved)

	if err := session.Add(rack); err != nil {
		t.Fatal(err)
	}

	// act
	err := session.SaveChanges(context.Background())

	// assert
	if err == nil || len(script.sent) != 0 {
		t.Errorf("got %v and %d batches, want an error and none", err, len(script.sent))
	}
}

func TestAnAfterTriggerQueuesItsStatementsInTheBatch(t *testing.T) {
	// arrange
	db, script := openScripted(answerWith(make([]linq.BatchResult, 2), nil))

	db.Triggers[stamp]().AfterInsert(func(ctx context.Context, event *linq.Event[stamp]) error {
		_, err := event.Tx.ExecContext(ctx, `INSERT INTO audits (stamp) VALUES (?)`, event.Entity.ID)

		return err
	})

	session := db.NewSession()
	_ = session.Add(&stamp{ID: "x", Text: "first"})

	// act
	err := session.SaveChanges(context.Background())

	// assert
	if err != nil || len(script.sent) != 1 || len(script.sent[0]) != 2 || script.sent[0][1].SQL != `INSERT INTO audits (stamp) VALUES (?)` || script.sent[0][1].Arguments[0] != "x" {
		t.Errorf("got %v and %+v, want the insert of the audit after the insert of the stamp", err, script.sent)
	}
}

func TestAChildThatAlreadyHoldsTheAlternateKeyOfItsNewParentSendsNoEmptyStatement(t *testing.T) {
	// arrange
	db, script := openScripted(func(statements []linq.BatchStatement) ([]linq.BatchResult, error) {
		results := make([]linq.BatchResult, len(statements))
		results[0] = linq.BatchResult{Columns: []string{"id"}, Rows: [][]driver.Value{{int64(4)}}}

		return results, nil
	})

	if err := db.Apply(laneConfiguration{}); err != nil {
		t.Fatal(err)
	}

	if err := db.Apply(parcelConfiguration{}); err != nil {
		t.Fatal(err)
	}

	session := db.NewSession()
	attached := &parcel{ID: 3, LaneNumber: "A1"}
	_ = session.Attach(attached)

	fresh := &lane{Number: "A1"}
	fresh.Parcels.Rows = append(fresh.Parcels.Rows, attached)
	_ = session.Add(fresh)

	// act
	err := session.SaveChanges(context.Background())

	// assert
	if err != nil || len(script.sent) != 1 {
		t.Fatalf("got %v and %d batches", err, len(script.sent))
	}

	for _, statement := range script.sent[0] {
		if strings.TrimSpace(statement.SQL) == "" {
			t.Errorf("got an empty statement in %+v", script.sent[0])
		}
	}
}
