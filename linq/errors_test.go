package linq_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/The127/golinq/linq"
)

type room struct {
	ID    int
	Name  string
	Seats linq.OneToMany[seat] `fk:"RoomID"`
}

type seat struct {
	ID     int
	Label  string
	Note   *string
	RoomID int
	Room   linq.ManyToOne[room]
}

var (
	errLabelTaken  = errors.New("the label is taken")
	errSeatExists  = errors.New("the seat exists")
	errNoSuchRoom  = errors.New("there is no such room")
	errNoteMissing = errors.New("the note is missing")
)

type seatConfiguration struct{}

func (seatConfiguration) Configure(builder *linq.EntityBuilder[seat]) {
	builder.HasIndex(func(s seat) any { return s.Label }).IsUnique().WithError(errLabelTaken)
	builder.WithPrimaryKeyError(errSeatExists)
	builder.HasOne(func(s seat) linq.ManyToOne[room] { return s.Room }).WithError(errNoSuchRoom)
	builder.Property(func(s seat) any { return s.Note }).WithNotNullError(errNoteMissing)
}

func openWithSeatErrors(t *testing.T, db *linq.DB) *linq.DB {
	t.Helper()

	if err := db.Apply(seatConfiguration{}); err != nil {
		t.Fatal(err)
	}

	return db
}

func saveSeat(t *testing.T, db *linq.DB, entity *seat) error {
	t.Helper()

	session := db.NewSession()
	if err := session.Add(entity); err != nil {
		t.Fatal(err)
	}

	return session.SaveChanges(context.Background())
}

func withRoom(t *testing.T, conn *sql.DB) {
	t.Helper()

	if _, err := conn.Exec(`INSERT INTO rooms (id, name) VALUES (1, 'blue')`); err != nil {
		t.Fatal(err)
	}
}

func note(text string) *string { return &text }

func TestSaveChangesReturnsTheErrorOfAUniqueIndex(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		db = openWithSeatErrors(t, db)
		withRoom(t, conn)

		if err := saveSeat(t, db, &seat{Label: "a1", Note: note("x"), RoomID: 1}); err != nil {
			t.Fatal(err)
		}

		// act
		err := saveSeat(t, db, &seat{Label: "a1", Note: note("y"), RoomID: 1})

		// assert
		var database *linq.DatabaseError

		if !errors.Is(err, errLabelTaken) || !errors.Is(err, linq.ErrUniqueViolation) || !errors.As(err, &database) || database.Constraint != "ix_seats_label" || database.Table != "seats" {
			t.Errorf("got %v and %+v, want the chosen error, a unique violation of ix_seats_label on seats", err, database)
		}

		if err.Error() != errLabelTaken.Error() {
			t.Errorf("got %q, want the message of the chosen error", err.Error())
		}
	})
}

func TestSaveChangesReturnsTheErrorOfAPrimaryKey(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		db = openWithSeatErrors(t, db)
		withRoom(t, conn)

		if err := saveSeat(t, db, &seat{ID: 7, Label: "a1", Note: note("x"), RoomID: 1}); err != nil {
			t.Fatal(err)
		}

		// act
		err := saveSeat(t, db, &seat{ID: 7, Label: "b2", Note: note("y"), RoomID: 1})

		// assert
		if !errors.Is(err, errSeatExists) || errors.Is(err, errLabelTaken) || !errors.Is(err, linq.ErrUniqueViolation) {
			t.Errorf("got %v, want the error of the primary key", err)
		}
	})
}

func TestSaveChangesReturnsTheErrorOfAForeignKey(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		skipOnSQLite(t, "it doesn't say which foreign key failed")

		// arrange
		db = openWithSeatErrors(t, db)

		// act
		err := saveSeat(t, db, &seat{Label: "a1", Note: note("x"), RoomID: 99})

		// assert
		if !errors.Is(err, errNoSuchRoom) || !errors.Is(err, linq.ErrForeignKeyViolation) {
			t.Errorf("got %v, want the error of the foreign key", err)
		}
	})
}

func TestSaveChangesReturnsTheErrorOfANotNullColumn(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		db = openWithSeatErrors(t, db)
		withRoom(t, conn)

		// act
		err := saveSeat(t, db, &seat{Label: "a1", RoomID: 1})

		// assert
		if !errors.Is(err, errNoteMissing) || !errors.Is(err, linq.ErrNotNullViolation) {
			t.Errorf("got %v, want the error of the column", err)
		}
	})
}

func TestWithoutAChosenErrorTheDatabaseErrorIsReturned(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		skipOnSQLite(t, "it names the columns of a unique index, and the model of this test doesn't know the index")

		// arrange
		withRoom(t, conn)

		if err := saveSeat(t, db, &seat{Label: "a1", Note: note("x"), RoomID: 1}); err != nil {
			t.Fatal(err)
		}

		// act
		err := saveSeat(t, db, &seat{Label: "a1", Note: note("y"), RoomID: 1})

		// assert
		var database *linq.DatabaseError

		if !errors.Is(err, linq.ErrUniqueViolation) || errors.Is(err, errLabelTaken) || !errors.As(err, &database) || database.Constraint != "ix_seats_label" {
			t.Errorf("got %v, want a unique violation of ix_seats_label", err)
		}
	})
}

func TestTranslateErrorTurnsTheErrorOfYourOwnStatement(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		db = openWithSeatErrors(t, db)
		withRoom(t, conn)
		_, _ = conn.Exec(`INSERT INTO seats (label, note, room_id) VALUES ('a1', 'x', 1)`)

		// act
		_, raw := conn.Exec(`INSERT INTO seats (label, note, room_id) VALUES ('a1', 'x', 1)`)
		err := db.TranslateError(raw)

		// assert
		if !errors.Is(err, errLabelTaken) {
			t.Errorf("got %v, want the chosen error of the index", err)
		}
	})
}

func TestTranslateErrorKeepsAnErrorThatItDoesNotKnow(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// act
		err := db.TranslateError(sql.ErrNoRows)

		// assert
		if err != sql.ErrNoRows || db.TranslateError(nil) != nil {
			t.Errorf("got %v, want the same error, and nil for nil", err)
		}
	})
}

type ticket struct {
	ID    int
	Price int
}

var errNegativePrice = errors.New("the price is negative")

type ticketConfiguration struct{}

func (ticketConfiguration) Configure(builder *linq.EntityBuilder[ticket]) {
	builder.HasCheckConstraint("ck_tickets_price", func(t ticket) bool { return t.Price >= 0 }).WithError(errNegativePrice)
}

func TestSaveChangesReturnsTheErrorOfACheck(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		if err := db.Apply(ticketConfiguration{}); err != nil {
			t.Fatal(err)
		}

		session := db.NewSession()
		_ = session.Add(&ticket{Price: -5})

		// act
		err := session.SaveChanges(context.Background())

		// assert
		var database *linq.DatabaseError

		if !errors.Is(err, errNegativePrice) || !errors.Is(err, linq.ErrCheckViolation) || !errors.As(err, &database) || database.Constraint != "ck_tickets_price" {
			t.Errorf("got %v, want the error of the check", err)
		}
	})
}

func TestWithoutAChosenErrorACheckViolationIsADatabaseError(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		session := db.NewSession()
		_ = session.Add(&ticket{Price: -5})

		// act
		err := session.SaveChanges(context.Background())

		// assert
		if !errors.Is(err, linq.ErrCheckViolation) || errors.Is(err, errNegativePrice) {
			t.Errorf("got %v, want a check violation", err)
		}
	})
}
