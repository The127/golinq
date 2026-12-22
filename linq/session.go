package linq

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
)

// ErrConcurrencyConflict is what SaveChanges returns when a row it updates or
// deletes was changed or deleted by someone else after the Session read it.
// Test for it with errors.Is. The error also is a *ConcurrencyError, which
// names the entity and the key.
var ErrConcurrencyConflict = errors.New("linq: the row was changed or deleted by someone else")

// ConcurrencyError says which row caused an ErrConcurrencyConflict.
type ConcurrencyError struct {
	// Entity is the name of the struct, like "Account".
	Entity string
	// Key is the value of its key.
	Key any
}

func (conflict *ConcurrencyError) Error() string {
	return fmt.Sprintf("%s: %s with the key %v", ErrConcurrencyConflict.Error(), conflict.Entity, conflict.Key)
}

// Is makes errors.Is(err, ErrConcurrencyConflict) true.
func (conflict *ConcurrencyError) Is(target error) bool { return target == ErrConcurrencyConflict }

// Session is a unit of work. It remembers the entities that it read, added or
// attached, notices what you changed in them, and writes the changes in one
// transaction when you call SaveChanges.
//
// Read through Source. A Session returns the same pointer for the same row, so a
// change made through one query shows in the others. Queries that don't go
// through a Session, or that call AsNoTracking, return copies and track nothing.
//
// A Session is not safe for concurrent use. Make one for each unit of work,
// like a request, and don't keep it for long.
type Session struct {
	db         *DB
	entries    []*entry
	byIdentity map[identity]*entry
	byPointer  map[any]*entry
	// upserts are the Upsert and InsertIgnore calls that SaveChanges has not run yet.
	upserts []*queuedUpsert
	pendingLambdas
}

// NewSession starts a unit of work on the database.
func (db *DB) NewSession() *Session {
	return &Session{db: db, byIdentity: map[identity]*entry{}, byPointer: map[any]*entry{}}
}

type entityState int

const (
	stateUnchanged entityState = iota
	stateAdded
	stateDeleted
)

// identity is the key of the identity map: one row of one table.
type identity struct {
	entityType reflect.Type
	key        any
}

type entry struct {
	facts   entityFacts
	pointer reflect.Value
	state   entityState
	// original holds a copy of each mapped field as it was when the Session
	// read it, in the order of facts.entity.Fields. It is nil for an added entity.
	original []any
	// navigations holds what each navigation field held when the Session loaded
	// it or last looked at it, to tell what you changed.
	navigations map[string]navigationState
	// links are the keys that an added entity still needs from entities that are added too.
	links []link
	// raiseVersion makes SaveChanges update the row although no column changed, to check and raise its version.
	raiseVersion bool
}

// entityFacts is what the Session needs to know about the mapping of a type.
type entityFacts struct {
	entityType reflect.Type
	entity     *EntityMap
	key        FieldMap
	// version is nil if the entity has no version field.
	version *FieldMap
}

// Add tracks a new entity. SaveChanges inserts it, and then sets its key if the
// database generated it, and its version to 1. The database numbers an integer
// key that you leave empty. Any other key, like a UUID, you set yourself. Add parents before the children
// that refer to them, because SaveChanges inserts in the order you add.
func (s *Session) Add[T any](entity *T) error {
	return s.add(reflect.ValueOf(entity))
}

// Attach tracks an entity that the Session didn't read, like one from a cache.
// It counts as unchanged, so only what you change afterwards is written. Its
// key, and its version if it has one, have to be the ones of the row.
func (s *Session) Attach[T any](entity *T) error {
	return s.attach(reflect.ValueOf(entity))
}

// Remove marks an entity to be deleted by SaveChanges. An entity that the
// Session doesn't track yet is attached first, so its key has to be set. Removing
// an entity that was added and not saved yet forgets it.
func (s *Session) Remove[T any](entity *T) error {
	return s.remove(reflect.ValueOf(entity))
}

// RaiseVersion makes SaveChanges raise the version of the entity's row by one, also if no column
// changed. The save only goes through if the row still has the version that the Session read, so
// it fails if someone changed or removed the row in between, and so does the save of a Session that
// read the row before. Use it when a change depends on a row that it doesn't write, like a message
// that may only be added while its author is as you read it. An entity that the Session doesn't
// track yet is attached first, so its key and version have to be set.
func (s *Session) RaiseVersion[T any](entity *T) error {
	return s.raiseVersionOf(reflect.ValueOf(entity))
}

func (s *Session) raiseVersionOf(pointer reflect.Value) error {
	facts, err := s.entityOf(pointer)
	if err != nil {
		return err
	}

	if facts.version == nil {
		return fmt.Errorf("linq: %s has no version field, so there is no version to raise. Mark one with db:\",version\"", facts.entityType.Name())
	}

	if err := s.attach(pointer); err != nil {
		return err
	}

	tracked := s.byPointer[pointer.Interface()]

	switch tracked.state {
	case stateAdded:
		return fmt.Errorf("linq: the %s was added and has no row yet, so there is no version to raise", facts.entityType.Name())
	case stateDeleted:
		return fmt.Errorf("linq: the %s is removed, so there is no version to raise", facts.entityType.Name())
	}

	tracked.raiseVersion = true

	return nil
}

func (s *Session) factsOf(entityType reflect.Type) (entityFacts, error) {
	return s.db.factsOf(entityType)
}

// factsOf describes how to insert, update and delete the entities of a type, and checks that they have a key.
func (db *DB) factsOf(entityType reflect.Type) (entityFacts, error) {
	if err := db.mapping.validate(entityType); err != nil {
		return entityFacts{}, err
	}

	entity := db.mapping.forType(entityType)
	if entity.Key == "" {
		return entityFacts{}, fmt.Errorf("linq: %s has no key, so a Session can't track it", entityType.Name())
	}

	facts := entityFacts{entityType: entityType, entity: entity}

	for index, field := range entity.Fields {
		switch {
		case field.Name == entity.Key:
			facts.key = field
		case field.Version:
			facts.version = &entity.Fields[index]
		}
	}

	if facts.version != nil && facts.version.Xmin {
		if xmin, hasXmin := db.dialect.(xminDialect); !hasXmin || !xmin.UsesXmin() {
			return entityFacts{}, fmt.Errorf("linq: %s.%s uses xmin as its version, which only PostgreSQL has", entityType.Name(), facts.version.Name)
		}
	}

	if !entityType.FieldByIndex([]int{facts.key.Index}).Type.Comparable() {
		return entityFacts{}, fmt.Errorf("linq: the key %s of %s can't be compared, so a Session can't track it", entity.Key, entityType.Name())
	}

	return facts, nil
}

func (s *Session) entityOf(pointer reflect.Value) (entityFacts, error) {
	if pointer.Kind() != reflect.Pointer || pointer.IsNil() {
		return entityFacts{}, errors.New("linq: a Session needs a pointer to an entity, not nil")
	}

	return s.factsOf(pointer.Type().Elem())
}

func (facts entityFacts) keyOf(pointer reflect.Value) any {
	return pointer.Elem().Field(facts.key.Index).Interface()
}

// trackRead returns the entry of a row that a query read. If the Session has
// the row already, the entry is the old one.
func (s *Session) trackRead(facts entityFacts, pointer reflect.Value) *entry {
	rowIdentity := identity{facts.entityType, facts.keyOf(pointer)}
	if known, found := s.byIdentity[rowIdentity]; found {
		return known
	}

	tracked := &entry{facts: facts, pointer: pointer, original: facts.snapshot(pointer)}
	s.track(tracked, &rowIdentity)

	return tracked
}

func (s *Session) track(tracked *entry, rowIdentity *identity) {
	s.entries = append(s.entries, tracked)
	s.byPointer[tracked.pointer.Interface()] = tracked

	if rowIdentity != nil {
		s.byIdentity[*rowIdentity] = tracked
	}
}

// captureState remembers what the Session tracks, and returns the function that puts it back.
func (s *Session) captureState() func() {
	entries := slices.Clone(s.entries)
	byIdentity := maps.Clone(s.byIdentity)
	byPointer := maps.Clone(s.byPointer)
	upserts := slices.Clone(s.upserts)
	values := make([]entry, len(entries))

	for index, tracked := range entries {
		values[index] = *tracked
		values[index].navigations = maps.Clone(tracked.navigations)
	}

	return func() {
		s.entries, s.byIdentity, s.byPointer, s.upserts = entries, byIdentity, byPointer, upserts

		for index, tracked := range entries {
			*tracked = values[index]
		}
	}
}

func (s *Session) forget(tracked *entry) {
	delete(s.byPointer, tracked.pointer.Interface())

	for rowIdentity, other := range s.byIdentity {
		if other == tracked {
			delete(s.byIdentity, rowIdentity)
		}
	}

	for index, other := range s.entries {
		if other == tracked {
			s.entries = append(s.entries[:index], s.entries[index+1:]...)
			break
		}
	}
}

func (s *Session) attach(pointer reflect.Value) error {
	facts, err := s.entityOf(pointer)
	if err != nil {
		return err
	}

	if _, tracked := s.byPointer[pointer.Interface()]; tracked {
		return nil
	}

	key := facts.keyOf(pointer)
	if reflect.ValueOf(key).IsZero() {
		return fmt.Errorf("linq: an attached %s needs its key, and %s is empty", facts.entityType.Name(), facts.entity.Key)
	}

	rowIdentity := identity{facts.entityType, key}
	if _, taken := s.byIdentity[rowIdentity]; taken {
		return fmt.Errorf("linq: the Session tracks another %s with the key %v already", facts.entityType.Name(), key)
	}

	s.track(&entry{facts: facts, pointer: pointer, original: facts.snapshot(pointer)}, &rowIdentity)

	return nil
}

func (s *Session) add(pointer reflect.Value) error {
	facts, err := s.entityOf(pointer)
	if err != nil {
		return err
	}

	if _, tracked := s.byPointer[pointer.Interface()]; tracked {
		return fmt.Errorf("linq: the Session tracks this %s already", facts.entityType.Name())
	}

	var rowIdentity *identity

	key := facts.keyOf(pointer)
	if reflect.ValueOf(key).IsZero() && !facts.generatesKey(pointer.Elem()) && facts.key.DefaultSQL == "" {
		return fmt.Errorf("linq: a new %s needs its key, and %s is empty. The database only numbers integer keys and keys that have a default", facts.entityType.Name(), facts.entity.Key)
	}

	if !reflect.ValueOf(key).IsZero() {
		rowIdentity = &identity{facts.entityType, key}
		if _, taken := s.byIdentity[*rowIdentity]; taken {
			return fmt.Errorf("linq: the Session tracks another %s with the key %v already", facts.entityType.Name(), key)
		}
	}

	s.track(&entry{facts: facts, pointer: pointer, state: stateAdded}, rowIdentity)

	return nil
}

func (s *Session) remove(pointer reflect.Value) error {
	if _, err := s.entityOf(pointer); err != nil {
		return err
	}

	if _, tracked := s.byPointer[pointer.Interface()]; !tracked {
		if err := s.attach(pointer); err != nil {
			return err
		}
	}

	tracked := s.byPointer[pointer.Interface()]
	if tracked.state == stateAdded {
		s.forget(tracked)
		return nil
	}

	tracked.state = stateDeleted

	return nil
}

// snapshot copies the mapped fields of an entity. A pointer field is copied
// with what it points to, because you can change the value through the pointer.
func (facts entityFacts) snapshot(pointer reflect.Value) []any {
	row := pointer.Elem()
	copied := make([]any, len(facts.entity.Fields))

	for index, field := range facts.entity.Fields {
		copied[index] = field.snapshotOf(row.Field(field.Index))
	}

	return copied
}

func copyOf(value reflect.Value) any {
	switch value.Kind() {
	case reflect.Pointer:
		if value.IsNil() {
			return reflect.Zero(value.Type()).Interface()
		}

		target := reflect.New(value.Type().Elem())
		target.Elem().Set(reflect.ValueOf(copyOf(value.Elem())))

		return target.Interface()
	case reflect.Slice:
		if value.IsNil() {
			return reflect.Zero(value.Type()).Interface()
		}

		target := reflect.MakeSlice(value.Type(), value.Len(), value.Len())
		reflect.Copy(target, value)

		return target.Interface()
	case reflect.Map:
		if value.IsNil() {
			return reflect.Zero(value.Type()).Interface()
		}

		target := reflect.MakeMapWithSize(value.Type(), value.Len())
		for _, key := range value.MapKeys() {
			target.SetMapIndex(key, value.MapIndex(key))
		}

		return target.Interface()
	default:
		return value.Interface()
	}
}
