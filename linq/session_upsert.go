package linq

import (
	"context"
	"database/sql"
	"reflect"
	"slices"
)

// queuedUpsert is an Upsert or InsertIgnore that SaveChanges is going to run.
type queuedUpsert struct {
	kind  ChangeKind
	table string
	facts entityFacts
	row   any
	// build makes the statement from the row as it is now.
	build func() (upsertStatement, error)
	run   operation
}

// WithLambda is called by code that the precompiler wrote. It hands the translation of the next
// function of Upsert or InsertIgnore to the Session.
func (s *Session) WithLambda(body Node, args func() []any) *Session {
	s.addLambda(body, args)

	return s
}

// Upsert queues the insert of the row, or the change of the row that it clashes with, and
// SaveChanges runs it in its transaction. See Query.Upsert for the two functions.
//
// The row can refer to an entity that you added, because SaveChanges inserts that one first. When
// SaveChanges has run it, row holds the row as stored, with its key and the other values that the
// database gave it, also if it was the row that existed. If SaveChanges fails, row is as you passed
// it, and the Session still has the upsert for the next call. The Session doesn't track the row.
// Like ExecuteUpdate, an upsert raises a version field by one, unless the update sets it.
func (s *Session) Upsert[T any](row *T, _ func(T) any, _ func(existing, incoming T) T) error {
	return s.queueUpsert(row, true)
}

// InsertIgnore queues the insert of the row, unless a row with the same values in the fields of the
// function exists. Then SaveChanges leaves that row as it is, and row holds it. See Session.Upsert.
func (s *Session) InsertIgnore[T any](row *T, _ func(T) any) error {
	return s.queueUpsert(row, false)
}

func (s *Session) queueUpsert[T any](row *T, withUpdate bool) error {
	query := s.db.Source[T]()
	// Taken at once, so a call that fails leaves nothing for the next one.
	query.pendingLambdas, s.pendingLambdas = s.pendingLambdas, pendingLambdas{}

	build, err := query.upsertBuilder(row, withUpdate)
	if err != nil {
		return err
	}

	// Built once now, so a call that the database would refuse fails here and not in SaveChanges.
	statement, err := build()
	if err != nil {
		return err
	}

	queued := &queuedUpsert{kind: ChangeInsertIgnore, table: statement.facts.entity.Table, facts: statement.facts, row: row, build: build}
	if withUpdate {
		queued.kind = ChangeUpsert
	}

	queued.run = func(ctx context.Context, tx *sql.Tx) (applied, error) {
		statement, err := build()
		if err != nil {
			return applied{}, err
		}

		target := reflect.ValueOf(row).Elem()
		previous := copyOfValue(target)

		if _, err := statement.run(ctx, tx, s.db, row); err != nil {
			return applied{}, err
		}

		return queued.applied(s, target, previous), nil
	}

	s.upserts = append(s.upserts, queued)

	return nil
}

// applied says how to undo the upsert if the save fails later, and how to forget it once the save is done.
func (queued *queuedUpsert) applied(s *Session, target, previous reflect.Value) applied {
	return applied{
		undo: func() { target.Set(previous) },
		settle: func() {
			s.upserts = slices.DeleteFunc(s.upserts, func(other *queuedUpsert) bool { return other == queued })
		},
	}
}
