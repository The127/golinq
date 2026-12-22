package linq

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
)

// batchPlan is the statements that SaveChanges sends together to a database that runs a batch
// as one transaction. Nothing in memory changes until the batch has succeeded.
type batchPlan struct {
	session    *Session
	dialect    BatchDialect
	statements []BatchStatement
	// slots numbers the entities that are inserted while a child waits for their key. The child
	// reads the key from the row in the batch, because the database tells it only after the batch.
	slots map[*entry]int
	steps []*batchStep
}

// batchStep is the statements of one change, and what to do with its answer.
type batchStep struct {
	// entry is the entity of the change. An upsert has none, and has the table instead.
	entry       *entry
	table       string
	first, last int
	// resultAt is the statement whose rows the entity needs, or -1.
	resultAt int
	// guardAt is the statement that fails if the change matched no row, or -1.
	guardAt int
	finish  func(results []BatchResult) (applied, error)
}

func (plan *batchPlan) add(sql string, arguments []any) int {
	plan.statements = append(plan.statements, BatchStatement{SQL: sql, Arguments: arguments})

	return len(plan.statements) - 1
}

func (s *Session) saveInBatch(ctx context.Context, dialect BatchDialect, interceptors *interceptors, operations []pendingOperation, restoreSession func()) error {
	plan, err := s.planBatch(dialect, operations)
	if err != nil {
		return err
	}

	changes := s.changesOf(operations)

	if saved := interceptorsWithWork(interceptors.saved, changes); len(saved) > 0 {
		if plan.needsGivenValues() {
			return errors.New("linq: a SavedInterceptor or an After trigger needs the keys that the database gives, and this database tells them only after the batch. Set the keys before Add")
		}

		for _, interceptor := range saved {
			if err := interceptor.Saved(ctx, &SaveContext{Session: s, Tx: queuedExecutor{plan}, Changes: changes}); err != nil {
				return err
			}
		}
	}

	if len(plan.slots) > 0 {
		plan.add(dialect.DropKeyStore(), nil)
	}

	results, err := s.db.runBatch(ctx, plan.statements)
	if err != nil {
		return plan.explain(err)
	}

	applications := make([]applied, 0, len(plan.steps))
	undoAll := func() {
		for _, application := range slices.Backward(applications) {
			if application.undo != nil {
				application.undo()
			}
		}
	}

	for _, step := range plan.steps {
		application, err := step.finish(results[step.first:step.last])
		if err != nil {
			undoAll()

			return err
		}

		applications = append(applications, application)
	}

	s.settleSave(ctx, interceptors, changes, applications, undoAll, restoreSession)

	return nil
}

// idleSaved is a SavedInterceptor that can tell that it has nothing to do for some changes, like the
// triggers of a DB when none of them runs after these changes.
type idleSaved interface {
	savesNothingFor(changes []Change) bool
}

// interceptorsWithWork leaves out the interceptors that have nothing to do, so a save that needs no
// Tx isn't refused for the ones that would only look.
func interceptorsWithWork(saved []SavedInterceptor, changes []Change) []SavedInterceptor {
	var working []SavedInterceptor

	for _, interceptor := range saved {
		if idle, canBeIdle := interceptor.(idleSaved); canBeIdle && idle.savesNothingFor(changes) {
			continue
		}

		working = append(working, interceptor)
	}

	return working
}

// copyKnownKeys writes the keys of the parents that have one. checkLinks proved that the fields can hold them.
func copyKnownKeys(tracked *entry) {
	_ = tracked.applyLinks()
}

// planBatch writes the statements of the operations, in their order.
func (s *Session) planBatch(dialect BatchDialect, operations []pendingOperation) (*batchPlan, error) {
	plan := &batchPlan{session: s, dialect: dialect, slots: parentSlots(operations)}

	if len(plan.slots) > 0 {
		plan.add(dialect.CreateKeyStore(), nil)
	}

	for _, operation := range operations {
		step, err := plan.stepOf(operation)
		if err != nil {
			return nil, err
		}

		if step != nil {
			plan.steps = append(plan.steps, step)
		}
	}

	return plan, nil
}

// parentSlots numbers the entities that are inserted, and that a child of the same save needs a generated value of.
func parentSlots(operations []pendingOperation) map[*entry]int {
	slots := map[*entry]int{}

	for _, operation := range operations {
		if operation.entry == nil {
			continue // an upsert has no entity that waits for a parent
		}

		for _, waiting := range operation.entry.links {
			if _, numbered := slots[waiting.parent]; !numbered && waiting.waitsForValue() {
				slots[waiting.parent] = len(slots)
			}
		}
	}

	return slots
}

// waitsForValue tells whether the parent is inserted in this save and doesn't have the value that the foreign key holds yet.
func (waiting link) waitsForValue() bool {
	return waiting.parent.state == stateAdded && waiting.parent.pointer.Elem().FieldByName(waiting.principal).IsZero()
}

// needsGivenValues tells whether an entity gets a value from the database that an interceptor can't see before the batch is sent.
func (plan *batchPlan) needsGivenValues() bool {
	for _, step := range plan.steps {
		if step.resultAt >= 0 {
			return true
		}
	}

	return false
}

func (plan *batchPlan) stepOf(operation pendingOperation) (*batchStep, error) {
	step := &batchStep{entry: operation.entry, first: len(plan.statements), resultAt: -1, guardAt: -1}

	var err error

	switch operation.kind {
	case ChangeInsert:
		err = plan.planInsert(step)
	case ChangeUpdate:
		err = plan.planUpdate(step, operation.waitsForParents)
	case ChangeDelete:
		plan.planDelete(step)
	case ChangeUpsert, ChangeInsertIgnore:
		err = plan.planUpsert(step, operation.upsert)
	}

	step.last = len(plan.statements)

	if err != nil || step.finish == nil {
		return nil, err
	}

	return step, nil
}

// substitutionsOf makes the SQL for the foreign keys that wait for a parent of the same save.
func (plan *batchPlan) substitutionsOf(tracked *entry) map[string]string {
	substitutions := map[string]string{}

	for _, waiting := range tracked.links {
		slot, numbered := plan.slots[waiting.parent]
		if !numbered || !waiting.waitsForValue() {
			continue
		}

		parent := waiting.parent.facts
		column := parent.entity.Fields[parent.position(waiting.principal)].Column
		substitutions[waiting.foreign] = plan.dialect.StoredColumn(slot, plan.session.db.dialect.QuoteIdentifier(parent.entity.Table), plan.session.db.dialect.QuoteIdentifier(column))
	}

	return substitutions
}

func (plan *batchPlan) planInsert(step *batchStep) error {
	s, tracked := plan.session, step.entry
	facts, row := tracked.facts, tracked.pointer.Elem()

	// The keys that are known now are copied. The ones that a parent gets in this batch are read in SQL.
	if err := tracked.checkLinks(); err != nil {
		return err
	}

	copyKnownKeys(tracked)

	generatesKey := facts.generatesKey(row)
	fromDatabase := facts.leftToDatabase(row, generatesKey)

	statement, arguments, err := s.db.insertStatement(facts, row, fromDatabase, plan.substitutionsOf(tracked))
	if err != nil {
		return err
	}

	var (
		given        []reflect.Value
		destinations []any
	)

	if len(fromDatabase) > 0 {
		returning, canReturn := s.db.dialect.(returningDialect)
		if !canReturn {
			return fmt.Errorf("linq: this database can't return the values that it gives a %s", facts.entityType.Name())
		}

		columns := make([]string, len(fromDatabase))
		for position, field := range fromDatabase {
			columns[position] = field.Column
		}

		statement += returning.Returning(columns...)
		given, destinations = s.givenValues(facts, fromDatabase)
	}

	position := plan.add(statement, argumentsFor(s.db.dialect, arguments))
	if len(fromDatabase) > 0 {
		step.resultAt = position
	}

	if slot, numbered := plan.slots[tracked]; numbered {
		plan.add(plan.dialect.StoreRow(slot), nil)
	}

	step.finish = func(results []BatchResult) (applied, error) {
		copyKnownKeys(tracked)

		if len(fromDatabase) > 0 {
			if err := scanBatchRow(results[0], destinations...); err != nil {
				return applied{}, err
			}
		}

		return s.insertedAs(tracked, fromDatabase, elementsOf(given)), nil
	}

	return nil
}

// planUpsert sends the upsert, and for a statement without RETURNING the SELECT of the row that it leaves.
// The row of the upsert is read when the plan is made. A key that an insert of this save gets from the
// database is not in it yet.
func (plan *batchPlan) planUpsert(step *batchStep, queued *queuedUpsert) error {
	s := plan.session

	statement, err := queued.build()
	if err != nil {
		return err
	}

	step.table = queued.table
	target := reflect.ValueOf(queued.row).Elem()
	previous := copyOfValue(target)
	stored := reflect.New(statement.facts.entityType)
	destinations := statement.destinations(s.db, stored.Elem())

	if statement.returning {
		columns := make([]string, len(statement.facts.entity.Fields))
		for index, field := range statement.facts.entity.Fields {
			columns[index] = field.Column
		}

		step.resultAt = plan.add(statement.text+s.db.dialect.(returningDialect).Returning(columns...), argumentsFor(s.db.dialect, statement.args))
	} else {
		plan.add(statement.text, argumentsFor(s.db.dialect, statement.args))

		query, arguments := statement.storedRowQuery(s.db)
		step.resultAt = plan.add(query, argumentsFor(s.db.dialect, arguments))
	}

	step.finish = func(results []BatchResult) (applied, error) {
		if err := scanBatchRow(results[step.resultAt-step.first], destinations...); err != nil {
			return applied{}, err
		}

		target.Set(stored.Elem())

		return queued.applied(s, target, previous), nil
	}

	return nil
}

func (plan *batchPlan) planUpdate(step *batchStep, waitsForParents bool) error {
	s, tracked := plan.session, step.entry

	var substitutions map[string]string

	if waitsForParents {
		if err := tracked.checkLinks(); err != nil {
			return err
		}

		copyKnownKeys(tracked)

		substitutions = plan.substitutionsOf(tracked)
	}

	// pendingOperations checked that the key is the one that the Session read. So there is no error here.
	statement, arguments, newVersion, _ := s.updateStatement(tracked, substitutions)

	// A parent that is inserted can have no key yet and still give the value of the foreign key, like an
	// alternate key that you set. Then the child already holds it, and there is nothing to write.
	if statement == "" {
		return nil
	}

	plan.add(statement, argumentsFor(s.db.dialect, arguments))
	step.guardAt = plan.add(plan.dialect.FailWithoutChange(), nil)

	step.finish = func([]BatchResult) (applied, error) {
		if waitsForParents {
			copyKnownKeys(tracked)
		}

		written := s.updatedAs(tracked, newVersion)

		if waitsForParents {
			settle := written.settle
			written.settle = func() {
				tracked.links = nil

				settle()
			}
		}

		return written, nil
	}

	return nil
}

func (plan *batchPlan) planDelete(step *batchStep) {
	s, tracked := plan.session, step.entry
	where, arguments := s.rowCondition(tracked, nil)

	plan.add("DELETE FROM "+s.db.dialect.QuoteIdentifier(tracked.facts.entity.Table)+" WHERE "+where, argumentsFor(s.db.dialect, arguments))
	step.guardAt = plan.add(plan.dialect.FailWithoutChange(), nil)
	step.finish = func([]BatchResult) (applied, error) {
		return applied{settle: func() { s.forget(tracked) }}, nil
	}
}

// explain turns the failure of a statement into the error of the change that it belongs to.
func (plan *batchPlan) explain(err error) error {
	var failed *BatchError
	if !errors.As(err, &failed) {
		return err
	}

	for _, step := range plan.steps {
		if failed.Index < step.first || failed.Index >= step.last {
			continue
		}

		if step.entry == nil {
			return plan.session.db.translate(failed.Err, step.table)
		}

		facts := step.entry.facts

		if failed.Index == step.guardAt {
			return &ConcurrencyError{Entity: facts.entityType.Name(), Key: step.entry.original[facts.position(facts.key.Name)]}
		}

		return plan.session.db.translate(failed.Err, facts.entity.Table)
	}

	return plan.session.db.translate(failed.Err, "")
}
