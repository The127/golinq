package linq

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// saveOrder finds the order in which the database accepts the changes of one
// SaveChanges. Changes that don't depend on each other keep the order they came in.
type saveOrder struct {
	mapping    *Mapping
	operations []pendingOperation
	byType     map[reflect.Type][]int
	// predecessors hold, for each step, the steps that have to come before it. The first steps
	// are the operations. The ones after them are gates, which only tie other steps together.
	predecessors [][]int
	// preferences are predecessors that may not be needed, so a circle can ignore them.
	preferences [][]int
}

// inDependencyOrder sorts the changes by the foreign keys and the unique indexes of the model:
//
//   - A row is written before the rows that start to refer to it.
//   - A row stops referring to another one before that one is deleted.
//   - A unique value is given up before another row takes it.
//
// The order of the changes that it gets decides everything else.
func (s *Session) inDependencyOrder(operations []pendingOperation) ([]pendingOperation, error) {
	if len(operations) < 2 {
		return operations, nil
	}

	order := &saveOrder{
		mapping: s.db.mapping, operations: operations, byType: map[reflect.Type][]int{},
		predecessors: make([][]int, len(operations)), preferences: make([][]int, len(operations)),
	}

	// The types are in the order they appear, so the same changes always get the same order.
	var entityTypes []reflect.Type

	for position, operation := range operations {
		entityType := operation.facts().entityType
		if len(order.byType[entityType]) == 0 {
			entityTypes = append(entityTypes, entityType)
		}

		order.byType[entityType] = append(order.byType[entityType], position)
	}

	order.addLinks()

	for _, entityType := range entityTypes {
		references, err := s.db.mapping.foreignKeysOf(entityType)
		if err != nil {
			return nil, fmt.Errorf("linq: %w", err)
		}

		for _, reference := range references {
			order.addForeignKey(reference)
		}

		for _, index := range s.db.mapping.forType(entityType).Indexes {
			if index.Unique {
				order.addUniqueIndex(entityType, index)
			}
		}
	}

	withPreferences := make([][]int, len(order.predecessors))
	for step := range withPreferences {
		slices.Sort(order.predecessors[step])
		withPreferences[step] = slices.Concat(order.predecessors[step], order.preferences[step])
	}

	if sorted, circle := order.sort(withPreferences); circle == nil {
		return sorted, nil
	}

	sorted, circle := order.sort(order.predecessors)
	if circle != nil {
		return nil, order.circleError(circle)
	}

	return sorted, nil
}

func (order *saveOrder) require(first, then int) {
	if first != then {
		order.predecessors[then] = append(order.predecessors[then], first)
	}
}

// tie requires that one operation comes before the other. Around an upsert it only prefers it,
// because the database decides which values an upsert writes.
func (order *saveOrder) tie(first, then int) {
	if order.operations[first].upsert != nil || order.operations[then].upsert != nil {
		order.prefer(first, then)
	} else {
		order.require(first, then)
	}
}

func (order *saveOrder) prefer(first, then int) {
	if first != then {
		order.preferences[then] = append(order.preferences[then], first)
	}
}

func (order *saveOrder) addGate() int {
	order.predecessors = append(order.predecessors, nil)
	order.preferences = append(order.preferences, nil)

	return len(order.predecessors) - 1
}

// addLinks puts new parents first whose children wait for the key that the database gives them.
func (order *saveOrder) addLinks() {
	inserts := map[*entry]int{}

	for position, operation := range order.operations {
		if operation.kind == ChangeInsert {
			inserts[operation.entry] = position
		}
	}

	for position, operation := range order.operations {
		if operation.entry == nil || operation.kind == ChangeDelete {
			continue
		}

		// The last link of a foreign key is the one that applyLinks leaves in it.
		parents := map[string]*entry{}
		for _, link := range operation.entry.links {
			parents[link.foreign] = link.parent
		}

		for _, parent := range parents {
			if insert, isAdded := inserts[parent]; isAdded {
				order.require(insert, position)
			}
		}
	}
}

func (order *saveOrder) addForeignKey(reference foreignKeyReference) {
	written, givenUp := map[string]int{}, map[string]int{}

	for _, position := range order.byType[reference.principal] {
		before, after := order.operations[position].valuesOf([]FieldMap{reference.principalKey}, false)
		if after != "" {
			written[after] = position
		}

		if before != "" {
			givenUp[before] = position
		}
	}

	for _, position := range order.byType[reference.holder] {
		before, after := order.operations[position].valuesOf([]FieldMap{reference.foreign}, false)
		if parent, isWritten := written[after]; isWritten && after != "" {
			order.tie(parent, position)
		}

		if parent, isGivenUp := givenUp[before]; isGivenUp && before != "" {
			order.tie(position, parent)
		}
	}

	if reference.holder != reference.principal {
		order.preferChildrenDeletedFirst(reference)
	}
}

// preferChildrenDeletedFirst covers the deletes whose foreign key the Session doesn't know,
// because Remove got an entity with nothing but its key.
func (order *saveOrder) preferChildrenDeletedFirst(reference foreignKeyReference) {
	gate := order.addGate()

	for _, position := range order.byType[reference.holder] {
		if order.operations[position].kind == ChangeDelete {
			order.prefer(position, gate)
		}
	}

	for _, position := range order.byType[reference.principal] {
		if order.operations[position].kind == ChangeDelete {
			order.prefer(gate, position)
		}
	}
}

func (order *saveOrder) addUniqueIndex(entityType reflect.Type, index IndexMap) {
	fields := make([]FieldMap, 0, len(index.Fields))

	for _, name := range index.Fields {
		field, mapped := order.mapping.forType(entityType).fieldNamed(name)
		if !mapped {
			return
		}

		fields = append(fields, field)
	}

	givenUp := map[string]int{}

	for _, position := range order.byType[entityType] {
		if before, _ := order.operations[position].valuesOf(fields, index.NullsNotDistinct); before != "" {
			givenUp[before] = position
		}
	}

	for _, position := range order.byType[entityType] {
		_, after := order.operations[position].valuesOf(fields, index.NullsNotDistinct)

		owner, isGivenUp := givenUp[after]
		if after == "" || !isGivenUp {
			continue
		}

		if index.Filter != "" {
			// Only the database knows which rows the filter leaves out.
			order.prefer(owner, position)
		} else {
			order.tie(owner, position)
		}
	}
}

// valuesOf returns what the fields of the row held before the operation and what they hold after
// it, as text to compare. A side is empty if there is no row, if the operation doesn't change
// the fields, if the value isn't known yet, or if one is NULL and nullsCount is false.
func (operation pendingOperation) valuesOf(fields []FieldMap, nullsCount bool) (before, after string) {
	if operation.upsert != nil {
		return "", textOfNewRow(operation.upsert.facts, reflect.ValueOf(operation.upsert.row).Elem(), nil, fields, nullsCount)
	}

	tracked := operation.entry
	facts, row := tracked.facts, tracked.pointer.Elem()

	if operation.kind == ChangeInsert {
		return "", textOfNewRow(facts, row, tracked, fields, nullsCount)
	}

	before = textOf(fields, nullsCount, func(field FieldMap) (reflect.Value, bool) {
		return reflect.ValueOf(tracked.original[facts.position(field.Name)]), true
	})

	if operation.kind == ChangeDelete {
		return before, ""
	}

	after = textOf(fields, nullsCount, func(field FieldMap) (reflect.Value, bool) {
		return row.Field(field.Index), !tracked.waitsForParentIn(field.Name)
	})

	if before == after {
		return "", ""
	}

	return before, after
}

// textOfNewRow is textOf for a row that is inserted. The Session doesn't know the values that the
// database gives it. An upsert has no entry.
func textOfNewRow(facts entityFacts, row reflect.Value, tracked *entry, fields []FieldMap, nullsCount bool) string {
	fromDatabase := facts.leftToDatabase(row, facts.generatesKey(row))

	return textOf(fields, nullsCount, func(field FieldMap) (reflect.Value, bool) {
		leftOut := slices.ContainsFunc(fromDatabase, func(left FieldMap) bool { return left.Name == field.Name })
		waits := tracked != nil && tracked.waitsForParentIn(field.Name)

		return row.Field(field.Index), !leftOut && !waits
	})
}

// facts describe the entity that the operation writes.
func (operation pendingOperation) facts() entityFacts {
	if operation.upsert != nil {
		return operation.upsert.facts
	}

	return operation.entry.facts
}

// waitsForParentIn tells whether a field gets the value of a parent that is not inserted yet.
func (tracked *entry) waitsForParentIn(fieldName string) bool {
	return slices.ContainsFunc(tracked.links, func(waiting link) bool {
		return waiting.foreign == fieldName && waiting.waitsForValue()
	})
}

func textOf(fields []FieldMap, nullsCount bool, valueOf func(FieldMap) (value reflect.Value, known bool)) string {
	var text strings.Builder

	for _, field := range fields {
		value, known := valueOf(field)
		if !known {
			return ""
		}

		valueText, present := presentText(value)
		if !present && !nullsCount {
			return ""
		}

		fmt.Fprintf(&text, "%t%q", present, valueText)
	}

	return text.String()
}

// presentText is a value as text, the same for an int, an *int and a sql.NullInt64. It is not present if it is NULL.
func presentText(value reflect.Value) (string, bool) {
	if !value.IsValid() {
		return "", false
	}

	if _, canBeNull := nullableValue(value.Type()); canBeNull {
		if !value.FieldByName("Valid").Bool() {
			return "", false
		}

		for index := range value.NumField() {
			if value.Type().Field(index).Name != "Valid" {
				return keyOf(value.Field(index))
			}
		}
	}

	return keyOf(value)
}

// sort puts each operation after its predecessors. If that can't be done, it returns the
// operations of a circle.
func (order *saveOrder) sort(predecessors [][]int) (sorted []pendingOperation, circle []int) {
	const (
		unvisited = iota
		open
		done
	)

	states := make([]int, len(predecessors))
	sorted = make([]pendingOperation, 0, len(order.operations))

	var (
		path  []int
		visit func(step int) bool
	)

	visit = func(step int) bool {
		switch states[step] {
		case done:
			return true
		case open:
			circle = slices.Clone(path[slices.Index(path, step):])
			return false
		}

		states[step] = open

		path = append(path, step)
		for _, predecessor := range predecessors[step] {
			if !visit(predecessor) {
				return false
			}
		}

		path = path[:len(path)-1]
		states[step] = done

		if step < len(order.operations) {
			sorted = append(sorted, order.operations[step])
		}

		return true
	}

	for step := range order.operations {
		if !visit(step) {
			return nil, circle
		}
	}

	return sorted, nil
}

func (order *saveOrder) circleError(circle []int) error {
	changes := make([]string, 0, len(circle))

	for _, step := range circle {
		operation := order.operations[step]
		facts := operation.entry.facts
		changes = append(changes, fmt.Sprintf("%s %s %v", operation.kind, facts.entityType.Name(), facts.keyOf(operation.entry.pointer)))
	}

	return fmt.Errorf("linq: these changes need each other in a circle, so no order works: %s. Save them in two steps, with SaveChanges twice in one db.Transaction", strings.Join(changes, ", "))
}
