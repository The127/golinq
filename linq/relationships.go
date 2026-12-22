package linq

import (
	"fmt"
	"reflect"
	"slices"
)

// navigationState is what a navigation field held when the Session last looked
// at it: the pointers in Rows, or the pointer in Row.
type navigationState struct {
	rows []reflect.Value
	row  reflect.Value
}

// link says that an entity that is added needs the key of another one in its
// foreign key field, and that the other has to be inserted first.
type link struct {
	parent  *entry
	foreign string
	// principal is the field of the parent that the foreign key holds: its key, or an alternate key.
	principal string
}

// navigationChange is a difference between a navigation field and what the
// Session recorded for it.
type navigationChange struct {
	owner     *entry
	load      *includeLoad
	now       navigationState
	added     []reflect.Value
	removed   []reflect.Value
	rowIsNew  bool
	previousR reflect.Value
}

// sessionTracker lets Include put the rows that it loads into a Session.
type sessionTracker struct{ session *Session }

func (tracker sessionTracker) track(row reflect.Value) (reflect.Value, error) {
	facts, err := tracker.session.factsOf(row.Type().Elem())
	if err != nil {
		return reflect.Value{}, err
	}

	return tracker.session.trackRead(facts, row).pointer, nil
}

// loaded remembers what Include put into a navigation field, so that a later
// change to it can be told from it.
func (tracker sessionTracker) loaded(owner reflect.Value, fieldName string) {
	if tracked, found := tracker.session.byPointer[owner.Interface()]; found {
		tracked.recordNavigation(fieldName, currentNavigation(owner.Elem().FieldByName(fieldName)))
	}
}

func (tracked *entry) recordNavigation(fieldName string, state navigationState) {
	if tracked.navigations == nil {
		tracked.navigations = map[string]navigationState{}
	}

	tracked.navigations[fieldName] = state
}

// currentNavigation copies the pointers, because the field changes when you change Rows.
func currentNavigation(field reflect.Value) navigationState {
	if rows := field.FieldByName("Rows"); rows.IsValid() {
		state := navigationState{rows: make([]reflect.Value, 0, rows.Len())}
		for index := range rows.Len() {
			state.rows = append(state.rows, copyOfValue(rows.Index(index)))
		}

		return state
	}

	return navigationState{row: copyOfValue(field.FieldByName("Row"))}
}

// detectNavigationChanges brings the keys and the rows in line with what you did
// to the navigation fields of tracked entities, like EF Core does:
//
//   - A row that you added to Rows is added to the Session, and gets the key of the owner.
//   - A row that you moved to the Rows of another owner gets the key of that one.
//   - A row that you removed from Rows is deleted, or if its foreign key can be
//     NULL, it keeps living with a NULL.
//   - A Row that you set gets its key into the foreign key, and a Row that you
//     didn't track is added.
//
// It runs until nothing is left, because an added row can have rows of its own.
func (s *Session) detectNavigationChanges() error {
	for range maxSavingRounds {
		changes, err := s.navigationChanges()
		if err != nil {
			return err
		}

		if len(changes) == 0 {
			return nil
		}

		// Additions come first, so a row that moved to another owner isn't
		// taken for one that was removed from the first.
		for _, change := range changes {
			if err := s.applyAdditions(change); err != nil {
				return err
			}
		}

		for _, change := range changes {
			if err := s.applyRemovals(change); err != nil {
				return err
			}

			change.owner.recordNavigation(change.load.field.Name, change.now)
		}
	}

	return fmt.Errorf("linq: the relationships between the entities keep changing, is there a cycle?")
}

func (s *Session) navigationChanges() ([]navigationChange, error) {
	var changes []navigationChange

	for _, owner := range slices.Clone(s.entries) {
		if owner.state == stateDeleted {
			continue
		}

		for index := range owner.facts.entityType.NumField() {
			field := owner.facts.entityType.Field(index)
			if !field.IsExported() {
				continue
			}

			_, isCollection := collectionTarget(field.Type)
			_, isReference := referenceTarget(field.Type)

			if !isCollection && !isReference {
				continue
			}

			now := currentNavigation(owner.pointer.Elem().Field(index))
			before := owner.navigations[field.Name]

			change := navigationChange{owner: owner, now: now}
			if isCollection {
				change.added, change.removed = differenceOf(now.rows, before.rows)
			} else if differs(now.row, before.row) {
				change.rowIsNew, change.previousR = true, before.row
			}

			if len(change.added) == 0 && len(change.removed) == 0 && !change.rowIsNew {
				continue
			}

			load, err := planInclude(s.db.mapping, owner.facts.entityType, field.Name)
			if err != nil {
				return nil, err
			}

			change.load = load
			changes = append(changes, change)
		}
	}

	return changes, nil
}

func differs(now, before reflect.Value) bool {
	nowEmpty, beforeEmpty := !now.IsValid() || now.IsNil(), !before.IsValid() || before.IsNil()
	if nowEmpty || beforeEmpty {
		return nowEmpty != beforeEmpty
	}

	return now.Interface() != before.Interface()
}

// differenceOf returns the pointers that are only in now, and the ones that are only in before.
func differenceOf(now, before []reflect.Value) (added, removed []reflect.Value) {
	has := func(list []reflect.Value, wanted reflect.Value) bool {
		return slices.ContainsFunc(list, func(other reflect.Value) bool { return other.Interface() == wanted.Interface() })
	}

	for _, row := range now {
		if !row.IsNil() && !has(before, row) {
			added = append(added, row)
		}
	}

	for _, row := range before {
		if !has(now, row) {
			removed = append(removed, row)
		}
	}

	return added, removed
}

func (s *Session) applyAdditions(change navigationChange) error {
	load, owner := change.load, change.owner

	if !load.toMany {
		return s.applyRowChange(change)
	}

	for _, child := range change.added {
		childEntry, err := s.trackedOrAdded(child)
		if err != nil {
			return err
		}

		if err := s.pointChildAt(childEntry, load.foreign, owner, load.ownerKey); err != nil {
			return err
		}
	}

	return nil
}

func (s *Session) applyRowChange(change navigationChange) error {
	load, owner := change.load, change.owner
	row := change.now.row

	if row.IsValid() && !row.IsNil() {
		parent, err := s.trackedOrAdded(row)
		if err != nil {
			return err
		}

		return s.pointChildAt(owner, load.foreign, parent, load.targetKey)
	}

	// The Row was cleared.
	if !change.previousR.IsValid() || change.previousR.IsNil() {
		return nil
	}

	foreign := owner.pointer.Elem().FieldByName(load.foreign)
	if foreign.Kind() != reflect.Pointer {
		return fmt.Errorf("linq: %s.%s can't be empty, because %s is not a pointer and can't be NULL. Set it to another row, or remove the %s",
			load.ownerType.Name(), load.field.Name, load.foreign, load.ownerType.Name())
	}

	foreign.SetZero()

	owner.links = slices.DeleteFunc(owner.links, func(other link) bool { return other.foreign == load.foreign })

	return nil
}

func (s *Session) applyRemovals(change navigationChange) error {
	load, owner := change.load, change.owner

	if !load.toMany {
		return nil
	}

	ownerKey := owner.pointer.Elem().FieldByName(load.ownerKey)

	for _, child := range change.removed {
		childEntry, tracked := s.byPointer[child.Interface()]
		if !tracked || childEntry.state == stateDeleted {
			continue
		}

		foreign := child.Elem().FieldByName(load.foreign)
		if ownerText, present := keyOf(foreign); !present || ownerText != fmt.Sprint(ownerKey.Interface()) {
			// It was moved to another owner, or is without one already.
			continue
		}

		if foreign.Kind() == reflect.Pointer {
			foreign.SetZero()

			continue
		}

		if err := s.remove(child); err != nil {
			return err
		}
	}

	return nil
}

// trackedOrAdded returns the entry of a pointer, and adds the entity if the Session doesn't know it.
func (s *Session) trackedOrAdded(pointer reflect.Value) (*entry, error) {
	if known, found := s.byPointer[pointer.Interface()]; found {
		return known, nil
	}

	if err := s.add(pointer); err != nil {
		return nil, err
	}

	return s.byPointer[pointer.Interface()], nil
}

// pointChildAt writes the key of the parent into the foreign key of the child. If the
// parent has no key yet, SaveChanges does it after it inserted the parent.
func (s *Session) pointChildAt(child *entry, foreign string, parent *entry, principal string) error {
	if !slices.ContainsFunc(child.links, func(other link) bool { return other.parent == parent && other.foreign == foreign }) {
		child.links = append(child.links, link{parent: parent, foreign: foreign, principal: principal})
	}

	return child.applyLinks()
}

// applyLinks writes the keys of the parents that have one.
func (tracked *entry) applyLinks() error {
	for _, link := range tracked.links {
		key := link.parent.pointer.Elem().FieldByName(link.principal)
		if key.IsZero() {
			continue
		}

		field := tracked.pointer.Elem().FieldByName(link.foreign)
		if field.Kind() == reflect.Pointer {
			pointed := reflect.New(field.Type().Elem())
			if !key.Type().ConvertibleTo(pointed.Elem().Type()) {
				return tracked.cantHold(link)
			}

			pointed.Elem().Set(key.Convert(pointed.Elem().Type()))
			field.Set(pointed)

			continue
		}

		if !key.Type().ConvertibleTo(field.Type()) {
			return tracked.cantHold(link)
		}

		field.Set(key.Convert(field.Type()))
	}

	return nil
}

// checkLinks refuses a foreign key that can't hold the key of its parent, also while the parent has no key yet.
func (tracked *entry) checkLinks() error {
	for _, link := range tracked.links {
		key := link.parent.pointer.Elem().FieldByName(link.principal)
		target := tracked.pointer.Elem().FieldByName(link.foreign).Type()

		if target.Kind() == reflect.Pointer {
			target = target.Elem()
		}

		if !key.Type().ConvertibleTo(target) {
			return tracked.cantHold(link)
		}
	}

	return nil
}

func (tracked *entry) cantHold(link link) error {
	return fmt.Errorf("linq: %s of %s can't hold the key %s of %s", link.foreign, tracked.facts.entityType.Name(), link.principal, link.parent.facts.entityType.Name())
}

// insertOrder puts the entities that are added after the ones that they depend on.
func insertOrder(added []*entry) []*entry {
	ordered := make([]*entry, 0, len(added))
	visited := map[*entry]bool{}

	var visit func(tracked *entry)

	visit = func(tracked *entry) {
		if visited[tracked] {
			return
		}

		visited[tracked] = true

		for _, link := range tracked.links {
			if link.parent.state == stateAdded {
				visit(link.parent)
			}
		}

		ordered = append(ordered, tracked)
	}

	for _, tracked := range added {
		visit(tracked)
	}

	return ordered
}
