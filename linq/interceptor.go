package linq

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"sync"
)

// ChangeKind says what SaveChanges does to an entity.
type ChangeKind int

// The kinds of change.
const (
	// ChangeInsert is an entity that was added.
	ChangeInsert ChangeKind = iota + 1
	// ChangeUpdate is an entity that was read or attached, and then changed.
	ChangeUpdate
	// ChangeDelete is an entity that was removed.
	ChangeDelete
	// ChangeUpsert is a row that Session.Upsert inserts or changes.
	ChangeUpsert
	// ChangeInsertIgnore is a row that Session.InsertIgnore inserts, unless it exists.
	ChangeInsertIgnore
)

func (kind ChangeKind) String() string {
	switch kind {
	case ChangeInsert:
		return "insert"
	case ChangeUpdate:
		return "update"
	case ChangeDelete:
		return "delete"
	case ChangeUpsert:
		return "upsert"
	case ChangeInsertIgnore:
		return "insert ignore"
	}

	return fmt.Sprintf("ChangeKind(%d)", int(kind))
}

// Change is one entity that SaveChanges writes.
type Change struct {
	Kind ChangeKind
	// Table is the table of the entity.
	Table string
	// Entity is the pointer that the Session tracks, like a *User. For an upsert it is the pointer
	// that you passed, which the Session doesn't track.
	Entity any
	// Old is a copy of the entity as the Session read it, and nil for an insert, an upsert and an insert ignore.
	// Only the mapped fields are filled. Use it to see what an update changed.
	Old any
}

// Changed tells whether a field is different from what the Session read. For an
// insert, every field counts as changed. It is false for a name that is not a field.
func (change Change) Changed(fieldName string) bool {
	entity := reflect.ValueOf(change.Entity).Elem().FieldByName(fieldName)
	if !entity.IsValid() {
		return false
	}

	if change.Old == nil {
		return true
	}

	return !reflect.DeepEqual(entity.Interface(), reflect.ValueOf(change.Old).Elem().FieldByName(fieldName).Interface())
}

// As returns the entity of a change as a *T, and the old copy of it, if the
// change is about a T. The copy is nil for an insert.
//
//	if user, old, isUser := linq.As[User](change); isUser { ... }
func As[T any](change Change) (entity, old *T, matches bool) {
	entity, matches = change.Entity.(*T)
	if !matches {
		return nil, nil, false
	}

	old, _ = change.Old.(*T)

	return entity, old, true
}

// Executor runs statements in the transaction of SaveChanges. A *sql.Tx is one.
type Executor interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// SaveContext is what an interceptor gets from SaveChanges.
type SaveContext struct {
	// Session is the Session that saves. A SavingInterceptor can change its
	// entities, and Add and Remove more of them.
	Session *Session
	// Tx is the transaction, for SavedInterceptor, so it can run more statements.
	// It is nil for the other phases. On a database that sends a batch, like rqlite, a statement
	// joins the batch, so a query and the counts of a result return an error.
	Tx Executor
	// Changes are the entities to write, or that were written. For a
	// SavingInterceptor they are the ones that it has not seen yet in this SaveChanges.
	Changes []Change
	// Round counts the calls of a SavingInterceptor in this SaveChanges, from 1.
	Round int
}

// SavingInterceptor runs before SaveChanges writes. It can change the
// entities, and Add and Remove more with the Session, which are written in the
// same transaction. If it returns an error, nothing is written.
//
// It can run more than once in a SaveChanges. After a round, the changes that
// it made are new changes, and the next round has only those. It stops when
// a round finds nothing new.
type SavingInterceptor interface {
	Saving(ctx context.Context, save *SaveContext) error
}

// SavedInterceptor runs in the transaction after the statements, and before the
// commit. The entities have their generated keys, versions and defaults. It can
// run statements with save.Tx. If it returns an error, the transaction is rolled back.
type SavedInterceptor interface {
	Saved(ctx context.Context, save *SaveContext) error
}

// CommittedInterceptor runs after the commit, for things that must only happen
// if the changes are in the database, like sending an event. It can't fail the save.
type CommittedInterceptor interface {
	Committed(ctx context.Context, save *SaveContext)
}

type interceptors struct {
	mu        sync.Mutex
	saving    []SavingInterceptor
	saved     []SavedInterceptor
	committed []CommittedInterceptor
}

// Intercept adds an interceptor. It implements one or more of
// SavingInterceptor, SavedInterceptor and CommittedInterceptor. They run in the
// order that they were added, in every Session of the DB.
func (db *DB) Intercept(interceptor any) error {
	db = db.root()
	db.interceptors.mu.Lock()
	defer db.interceptors.mu.Unlock()

	known := false

	if saving, is := interceptor.(SavingInterceptor); is {
		db.interceptors.saving, known = append(db.interceptors.saving, saving), true
	}

	if saved, is := interceptor.(SavedInterceptor); is {
		db.interceptors.saved, known = append(db.interceptors.saved, saved), true
	}

	if committed, is := interceptor.(CommittedInterceptor); is {
		db.interceptors.committed, known = append(db.interceptors.committed, committed), true
	}

	if !known {
		return fmt.Errorf("linq: %T is not an interceptor. It needs a method Saving, Saved or Committed", interceptor)
	}

	return nil
}

// OnSaving adds a function as a SavingInterceptor.
func (db *DB) OnSaving(hook func(ctx context.Context, save *SaveContext) error) {
	_ = db.Intercept(savingFunc(hook))
}

// OnSaved adds a function as a SavedInterceptor.
func (db *DB) OnSaved(hook func(ctx context.Context, save *SaveContext) error) {
	_ = db.Intercept(savedFunc(hook))
}

// OnCommitted adds a function as a CommittedInterceptor.
func (db *DB) OnCommitted(hook func(ctx context.Context, save *SaveContext)) {
	_ = db.Intercept(committedFunc(hook))
}

type (
	savingFunc    func(ctx context.Context, save *SaveContext) error
	savedFunc     func(ctx context.Context, save *SaveContext) error
	committedFunc func(ctx context.Context, save *SaveContext)
)

func (hook savingFunc) Saving(ctx context.Context, save *SaveContext) error { return hook(ctx, save) }

func (hook savedFunc) Saved(ctx context.Context, save *SaveContext) error   { return hook(ctx, save) }
func (hook committedFunc) Committed(ctx context.Context, save *SaveContext) { hook(ctx, save) }

// interceptorsSnapshot copies the lists, so a SaveChanges isn't changed by an Intercept that runs at the same time.
func (db *DB) interceptorsSnapshot() *interceptors {
	db = db.root()
	db.interceptors.mu.Lock()
	defer db.interceptors.mu.Unlock()

	return &interceptors{
		saving:    append([]SavingInterceptor(nil), db.interceptors.saving...),
		saved:     append([]SavedInterceptor(nil), db.interceptors.saved...),
		committed: append([]CommittedInterceptor(nil), db.interceptors.committed...),
	}
}

// maxSavingRounds stops interceptors that keep adding entities that need new rounds.
const maxSavingRounds = 100

// seenChange is a change that a SavingInterceptor was told about.
type seenChange struct {
	entry  *entry
	upsert *queuedUpsert
	kind   ChangeKind
}

// runSavingInterceptors calls them with the changes that they haven't seen,
// until a round has nothing new.
func (s *Session) runSavingInterceptors(ctx context.Context, interceptors []SavingInterceptor) error {
	if len(interceptors) == 0 {
		return nil
	}

	seen := map[seenChange]bool{}

	for round := 1; ; round++ {
		if round > maxSavingRounds {
			return fmt.Errorf("linq: the interceptors still found new changes after %d rounds. Do they add an entity each time?", maxSavingRounds)
		}

		operations, err := s.pendingOperations()
		if err != nil {
			return err
		}

		var fresh []pendingOperation

		for _, operation := range operations {
			key := seenChange{operation.entry, operation.upsert, operation.kind}
			if !seen[key] {
				seen[key] = true

				fresh = append(fresh, operation)
			}
		}

		if len(fresh) == 0 {
			return nil
		}

		save := &SaveContext{Session: s, Changes: s.changesOf(fresh), Round: round}
		for _, interceptor := range interceptors {
			if err := interceptor.Saving(ctx, save); err != nil {
				return err
			}
		}
	}
}

// changesOf describes what SaveChanges is going to write.
func (s *Session) changesOf(operations []pendingOperation) []Change {
	changes := make([]Change, len(operations))

	for position, operation := range operations {
		if operation.upsert != nil {
			changes[position] = Change{Kind: operation.kind, Table: operation.upsert.table, Entity: operation.upsert.row}

			continue
		}

		changes[position] = Change{Kind: operation.kind, Table: operation.entry.facts.entity.Table, Entity: operation.entry.pointer.Interface()}
		if operation.kind != ChangeInsert {
			changes[position].Old = operation.entry.facts.originalOf(operation.entry).Interface()
		}
	}

	return changes
}

// originalOf builds a copy of the entity as the Session read it.
func (facts entityFacts) originalOf(tracked *entry) reflect.Value {
	copied := reflect.New(facts.entityType)

	for position, field := range facts.entity.Fields {
		field.restore(copied.Elem().Field(field.Index), tracked.original[position])
	}

	return copied
}
