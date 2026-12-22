package linq

import (
	"context"
	"reflect"
	"slices"
	"sync"
)

// Event is what a trigger of T gets: one entity that SaveChanges writes.
type Event[T any] struct {
	Kind ChangeKind
	// Entity is the pointer that the Session tracks.
	Entity *T
	// Old is a copy of the entity as the Session read it, and nil for an insert.
	Old *T
	// Session is set in the Before triggers. It can Add and Remove more entities,
	// which are written in the same transaction. It is nil in the other ones.
	Session *Session
	// Tx is set in the After triggers, to run more statements in the transaction.
	// It is nil in the other ones.
	Tx Executor

	change Change
}

// Changed tells whether a field is different from what the Session read. For an
// insert, every field counts as changed.
func (event *Event[T]) Changed(fieldName string) bool { return event.change.Changed(fieldName) }

// Trigger is the function of a trigger. If it returns an error, the save fails.
type Trigger[T any] func(ctx context.Context, event *Event[T]) error

// Committed is the function of a trigger that runs after the commit.
type Committed[T any] func(ctx context.Context, event *Event[T])

// Triggers adds code that runs when SaveChanges writes a T, like a trigger of
// the database, but in your program. Get it with DB.Triggers.
//
//	db.Triggers[User]().
//		BeforeInsert(func(ctx context.Context, event *linq.Event[User]) error {
//			event.Entity.CreatedAt = time.Now()
//			return nil
//		})
//
// A Before trigger runs before anything is written. It can change the entity,
// and Add and Remove more with the Session, and an error stops the save. An
// After trigger runs in the transaction, after the statements. It sees the
// generated key, and it can run statements with Tx. An error rolls back. The
// Committed ones run after the commit.
//
// All of them are interceptors, so read Intercept for the rules about rounds,
// errors and undoing.
type Triggers[T any] struct {
	db *DB
}

// Triggers returns the triggers of T on the DB. Every call returns a value for the same list.
func (db *DB) Triggers[T any]() *Triggers[T] {
	db = db.root()
	db.triggers.install(db)

	return &Triggers[T]{db: db}
}

// BeforeInsert runs before an added T is inserted.
func (triggers *Triggers[T]) BeforeInsert(hook Trigger[T]) *Triggers[T] {
	return triggers.before(ChangeInsert, hook)
}

// BeforeUpdate runs before a changed T is updated.
func (triggers *Triggers[T]) BeforeUpdate(hook Trigger[T]) *Triggers[T] {
	return triggers.before(ChangeUpdate, hook)
}

// BeforeDelete runs before a removed T is deleted.
func (triggers *Triggers[T]) BeforeDelete(hook Trigger[T]) *Triggers[T] {
	return triggers.before(ChangeDelete, hook)
}

// AfterInsert runs after an added T was inserted, in the transaction.
func (triggers *Triggers[T]) AfterInsert(hook Trigger[T]) *Triggers[T] {
	return triggers.after(ChangeInsert, hook)
}

// AfterUpdate runs after a changed T was updated, in the transaction.
func (triggers *Triggers[T]) AfterUpdate(hook Trigger[T]) *Triggers[T] {
	return triggers.after(ChangeUpdate, hook)
}

// AfterDelete runs after a removed T was deleted, in the transaction.
func (triggers *Triggers[T]) AfterDelete(hook Trigger[T]) *Triggers[T] {
	return triggers.after(ChangeDelete, hook)
}

// AfterCommit runs after the transaction was committed, for every kind of change. Check event.Kind.
// It can't fail the save.
func (triggers *Triggers[T]) AfterCommit(hook Committed[T]) *Triggers[T] {
	triggers.db.triggers.add(reflect.TypeFor[T](), func(set *triggerSet) {
		set.committed = append(set.committed, func(ctx context.Context, run triggerRun) {
			hook(ctx, eventOf[T](run))
		})
	})

	return triggers
}

func (triggers *Triggers[T]) before(kind ChangeKind, hook Trigger[T]) *Triggers[T] {
	triggers.db.triggers.add(reflect.TypeFor[T](), func(set *triggerSet) {
		set.before[kind] = append(set.before[kind], func(ctx context.Context, run triggerRun) error {
			return hook(ctx, eventOf[T](run))
		})
	})

	return triggers
}

func (triggers *Triggers[T]) after(kind ChangeKind, hook Trigger[T]) *Triggers[T] {
	triggers.db.triggers.add(reflect.TypeFor[T](), func(set *triggerSet) {
		set.after[kind] = append(set.after[kind], func(ctx context.Context, run triggerRun) error {
			return hook(ctx, eventOf[T](run))
		})
	})

	return triggers
}

// triggerRun is one change on its way to the trigger of its type.
type triggerRun struct {
	change  Change
	session *Session
	tx      Executor
}

func eventOf[T any](run triggerRun) *Event[T] {
	entity, old, _ := As[T](run.change)

	return &Event[T]{Kind: run.change.Kind, Entity: entity, Old: old, Session: run.session, Tx: run.tx, change: run.change}
}

type triggerSet struct {
	before, after map[ChangeKind][]func(ctx context.Context, run triggerRun) error
	committed     []func(ctx context.Context, run triggerRun)
}

// triggerRegistry is the interceptor that runs the triggers of a DB.
type triggerRegistry struct {
	once sync.Once
	mu   sync.Mutex
	sets map[reflect.Type]*triggerSet
}

func (registry *triggerRegistry) install(db *DB) {
	registry.once.Do(func() {
		registry.sets = map[reflect.Type]*triggerSet{}
		_ = db.Intercept(registry)
	})
}

func (registry *triggerRegistry) add(entityType reflect.Type, register func(set *triggerSet)) {
	registry.mu.Lock()
	defer registry.mu.Unlock()

	set := registry.sets[entityType]
	if set == nil {
		set = &triggerSet{before: map[ChangeKind][]func(context.Context, triggerRun) error{}, after: map[ChangeKind][]func(context.Context, triggerRun) error{}}
		registry.sets[entityType] = set
	}

	register(set)
}

// setOf returns a copy of the set of a change, so a trigger added while a save runs doesn't change it.
func (registry *triggerRegistry) setOf(change Change) (triggerSet, bool) {
	registry.mu.Lock()
	defer registry.mu.Unlock()

	set, found := registry.sets[reflect.TypeOf(change.Entity).Elem()]
	if !found {
		return triggerSet{}, false
	}

	return triggerSet{
		before:    map[ChangeKind][]func(context.Context, triggerRun) error{change.Kind: slices.Clone(set.before[change.Kind])},
		after:     map[ChangeKind][]func(context.Context, triggerRun) error{change.Kind: slices.Clone(set.after[change.Kind])},
		committed: slices.Clone(set.committed),
	}, true
}

// Saving runs the Before triggers.
func (registry *triggerRegistry) Saving(ctx context.Context, save *SaveContext) error {
	for _, change := range save.Changes {
		set, found := registry.setOf(change)
		if !found {
			continue
		}

		for _, hook := range set.before[change.Kind] {
			if err := hook(ctx, triggerRun{change: change, session: save.Session}); err != nil {
				return err
			}
		}
	}

	return nil
}

// Saved runs the After triggers.
func (registry *triggerRegistry) Saved(ctx context.Context, save *SaveContext) error {
	for _, change := range save.Changes {
		set, found := registry.setOf(change)
		if !found {
			continue
		}

		for _, hook := range set.after[change.Kind] {
			if err := hook(ctx, triggerRun{change: change, tx: save.Tx}); err != nil {
				return err
			}
		}
	}

	return nil
}

// savesNothingFor tells whether no After trigger runs for these changes.
func (registry *triggerRegistry) savesNothingFor(changes []Change) bool {
	for _, change := range changes {
		if set, found := registry.setOf(change); found && len(set.after[change.Kind]) > 0 {
			return false
		}
	}

	return true
}

// Committed runs the triggers that follow the commit.
func (registry *triggerRegistry) Committed(ctx context.Context, save *SaveContext) {
	for _, change := range save.Changes {
		set, found := registry.setOf(change)
		if !found {
			continue
		}

		for _, hook := range set.committed {
			hook(ctx, triggerRun{change: change})
		}
	}
}
