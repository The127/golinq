package linq

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// Include loads a navigation property with the rows. The function returns the
// field, like u.Orders for a OneToMany or o.User for a ManyToOne:
//
//	users, err := db.Source[User]().
//		Include(func(u User) any { return u.Orders }).
//		ToList(ctx)
//	// users[0].Orders.Rows are the orders of the first user.
//
// For a ManyToOne field the row is in Row, which stays nil if nothing matched.
// Call Include more than once to load more fields.
//
// A second query loads the related rows, with one IN list of the keys of the
// rows that the first one found. The rows are not multiplied by their relations.
// The related rows are in the order of their ID. The query doesn't run in a
// transaction, so a row that changes between the two reads can be missing.
//
// Include works on ToList and First of a query of entities. It does not work
// after Select or Join, because there is no entity to fill.
func (q Query[T]) Include(_ func(T) any) Query[T] {
	q.includes = append(slices.Clone(q.includes), includeStep{lambda: q.nextLambda()})
	return q
}

// ThenInclude loads a navigation property of the rows that the Include or
// ThenInclude before it loaded. Say which type those rows have, so the compiler
// can check the field:
//
//	db.Source[User]().
//		Include(func(u User) any { return u.Orders }).
//		ThenInclude(func(o Order) any { return o.Lines })
//
// Each ThenInclude goes one level deeper than the one before it. To load a
// second field of the same level, repeat the Include, like
// Include(u.Orders).ThenInclude(o.User). Includes of the same field are one load.
//
// If the type is not the one that the call before loads, ToList returns an
// error.
func (q Query[T]) ThenInclude[P any](_ func(P) any) Query[T] {
	lambda := q.takeLambda()
	lambda.rowType = reflect.TypeFor[P]()
	q.includes = append(slices.Clone(q.includes), includeStep{lambda: lambda, deeper: true})

	return q
}

// includeStep is one call of Include or ThenInclude.
type includeStep struct {
	lambda bound
	deeper bool
}

// includeLoad says how to load one navigation property, and what to load from its rows.
type includeLoad struct {
	field     reflect.StructField
	target    reflect.Type
	toMany    bool
	foreign   string
	ownerType reflect.Type
	// ownerKey and targetKey are the names of the key fields of both structs.
	ownerKey, targetKey string
	deeper              []*includeLoad
	// ignoreFilters leaves out the query filter of the target.
	ignoreFilters bool
}

func (q Query[T]) planIncludes() ([]*includeLoad, error) {
	if len(q.includes) == 0 {
		return nil, nil
	}

	if _, _, isPair := pairTypes(q.entityType); isPair {
		return nil, errors.New("linq: Include doesn't work on joined rows")
	}

	var (
		roots []*includeLoad
		last  *includeLoad
	)

	for _, step := range q.includes {
		field, isField := step.lambda.body.(Field)
		if !isField || field.Source != 0 || len(field.Path) > 0 {
			return nil, errors.New("linq: Include takes a function that returns a navigation field of its parameter, like func(u User) any { return u.Orders }")
		}

		ownerType, siblings := q.entityType, &roots

		if step.deeper {
			if last == nil {
				return nil, errors.New("linq: ThenInclude has to follow an Include")
			}

			if step.lambda.rowType != last.target {
				return nil, fmt.Errorf("linq: ThenInclude reads %s, but the Include before it loads %s", step.lambda.rowType.Name(), last.target.Name())
			}

			ownerType, siblings = last.target, &last.deeper
		}

		load, err := planInclude(q.db.mapping, ownerType, field.Name)
		if err != nil {
			return nil, err
		}

		if existing := slices.IndexFunc(*siblings, func(other *includeLoad) bool { return other.field.Name == field.Name }); existing >= 0 {
			load = (*siblings)[existing]
		} else {
			*siblings = append(*siblings, load)
		}

		load.ignoreFilters = q.ignoreFilters
		last = load
	}

	return roots, nil
}

func planInclude(mapping *Mapping, ownerType reflect.Type, fieldName string) (*includeLoad, error) {
	field, found := ownerType.FieldByName(fieldName)
	if !found {
		return nil, fmt.Errorf("linq: %s has no field %s to include", ownerType.Name(), fieldName)
	}

	target, err := mapping.navigationTarget(ownerType, fieldName)
	if err != nil {
		return nil, fmt.Errorf("linq: %s.%s is not a OneToMany or ManyToOne field, so Include can't load it", ownerType.Name(), fieldName)
	}

	foreign, err := mapping.foreignKey(ownerType, fieldName)
	if err != nil {
		return nil, fmt.Errorf("linq: %w", err)
	}

	_, toMany := collectionTarget(field.Type)

	_, principalField, err := mapping.principalKey(ownerType, fieldName)
	if err != nil {
		return nil, fmt.Errorf("linq: %w", err)
	}

	load := &includeLoad{field: field, ownerType: ownerType, target: target, toMany: toMany, foreign: foreign}
	if load.ownerKey = mapping.forType(ownerType).Key; load.ownerKey == "" {
		return nil, fmt.Errorf("linq: %s has no key, so Include can't load %s", ownerType.Name(), fieldName)
	}

	if load.targetKey = mapping.forType(target).Key; load.targetKey == "" {
		return nil, fmt.Errorf("linq: %s has no key, so Include can't load it for %s", target.Name(), ownerType.Name())
	}

	// The rows meet at the principal key, which is the key unless an alternate key was chosen.
	if toMany {
		load.ownerKey = principalField
	} else {
		load.targetKey = principalField
	}

	return load, nil
}

const includeChunkSize = 500

// tracker puts the rows that Include loads into a Session. A query without a
// Session doesn't have one, and keeps the rows as they are.
type tracker interface {
	// track turns a freshly read row into the pointer that the Session tracks for its key.
	track(row reflect.Value) (reflect.Value, error)
	// loaded tells that Include filled a navigation field of a tracked owner.
	loaded(owner reflect.Value, fieldName string)
}

// loadIncludes fills the navigation fields of the owners, a slice of pointers.
func (db *DB) loadIncludes(ctx context.Context, owners reflect.Value, loads []*includeLoad, track tracker) error {
	if owners.Len() == 0 {
		return nil
	}

	for _, load := range loads {
		var err error
		if load.toMany {
			err = db.loadCollection(ctx, owners, load, track)
		} else {
			err = db.loadReference(ctx, owners, load, track)
		}

		if err != nil {
			return fmt.Errorf("linq: including %s.%s: %w", load.ownerType.Name(), load.field.Name, err)
		}
	}

	return nil
}

// loadCollection loads the rows that point to the owners with their foreign key.
func (db *DB) loadCollection(ctx context.Context, owners reflect.Value, load *includeLoad, track tracker) error {
	keys, err := distinctKeys(owners, load.ownerKey)
	if err != nil {
		return err
	}

	related, err := db.readRelated(ctx, load, load.foreign, keys, track)
	if err != nil {
		return err
	}

	// The rows get what is below them before they are copied into their owners.
	if err := db.loadIncludes(ctx, related, load.deeper, track); err != nil {
		return err
	}

	byOwner := map[string][]reflect.Value{}

	for index := range related.Len() {
		row := related.Index(index)

		key, present := keyOf(row.Elem().FieldByName(load.foreign))
		if present {
			byOwner[key] = append(byOwner[key], row)
		}
	}

	for index := range owners.Len() {
		owner := owners.Index(index).Elem()
		key, _ := keyOf(owner.FieldByName(load.ownerKey))

		rows := reflect.MakeSlice(reflect.SliceOf(reflect.PointerTo(load.target)), 0, len(byOwner[key]))
		for _, row := range byOwner[key] {
			rows = reflect.Append(rows, row)
		}

		owner.FieldByName(load.field.Name).FieldByName("Rows").Set(rows)

		if track != nil {
			track.loaded(owners.Index(index), load.field.Name)
		}
	}

	return nil
}

// loadReference loads the row that each owner points to, once for every key.
func (db *DB) loadReference(ctx context.Context, owners reflect.Value, load *includeLoad, track tracker) error {
	keys, err := distinctKeys(owners, load.foreign)
	if err != nil {
		return err
	}

	if len(keys) == 0 {
		return nil
	}

	related, err := db.readRelated(ctx, load, load.targetKey, keys, track)
	if err != nil {
		return err
	}

	if err := db.loadIncludes(ctx, related, load.deeper, track); err != nil {
		return err
	}

	byKey := map[string]reflect.Value{}

	for index := range related.Len() {
		row := related.Index(index)
		key, _ := keyOf(row.Elem().FieldByName(load.targetKey))
		byKey[key] = row
	}

	for index := range owners.Len() {
		owner := owners.Index(index).Elem()
		if key, present := keyOf(owner.FieldByName(load.foreign)); present {
			if row, found := byKey[key]; found {
				owner.FieldByName(load.field.Name).FieldByName("Row").Set(row)
			}
		}

		if track != nil {
			track.loaded(owners.Index(index), load.field.Name)
		}
	}

	return nil
}

// distinctKeys reads a field of every row. A NULL key has no related rows, so it is left out.
func distinctKeys(rows reflect.Value, fieldName string) ([]any, error) {
	if _, found := rows.Type().Elem().Elem().FieldByName(fieldName); !found {
		return nil, fmt.Errorf("%s needs a field %s", rows.Type().Elem().Elem().Name(), fieldName)
	}

	seen := map[string]bool{}

	var keys []any

	for index := range rows.Len() {
		value := rows.Index(index).Elem().FieldByName(fieldName)

		key, present := keyOf(value)
		if !present || seen[key] {
			continue
		}

		seen[key] = true

		if value.Kind() == reflect.Pointer {
			value = value.Elem()
		}

		keys = append(keys, value.Interface())
	}

	return keys, nil
}

// keyOf turns a key into text, so keys of different Go types, like int and
// int64, still match. A nil pointer is a NULL.
func keyOf(value reflect.Value) (string, bool) {
	if value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return "", false
		}

		value = value.Elem()
	}

	return fmt.Sprint(value.Interface()), true
}

// readRelated reads the rows of an entity whose column has one of the keys, in
// chunks that keep the number of arguments small. It returns a slice of pointers to the entity.
func (db *DB) readRelated(ctx context.Context, load *includeLoad, fieldName string, keys []any, track tracker) (reflect.Value, error) {
	entityType := load.target
	entity := db.mapping.forType(entityType)

	column, found := entity.column(fieldName)
	if !found {
		return reflect.Value{}, fmt.Errorf("%s needs the mapped field %s. Add it, or name another one with the tag `fk:\"...\"`", entityType.Name(), fieldName)
	}

	quote := db.dialect.QuoteIdentifier

	columns := make([]string, len(entity.Fields))
	for index, field := range entity.Fields {
		columns[index] = quote(field.Column)
	}

	orderBy := ""
	if idColumn, hasKey := entity.column(entity.Key); hasKey {
		orderBy = " ORDER BY " + quote(idColumn)
	}

	result := reflect.MakeSlice(reflect.SliceOf(reflect.PointerTo(entityType)), 0, len(keys))
	for chunk := range slices.Chunk(keys, includeChunkSize) {
		placeholders := make([]string, len(chunk))
		for index := range chunk {
			placeholders[index] = db.dialect.Placeholder(index + 1)
		}

		arguments := argumentsFor(db.dialect, chunk)
		condition, alias := quote(column)+" IN ("+strings.Join(placeholders, ", ")+")", ""

		if entity.QueryFilter != nil && !load.ignoreFilters {
			filter := newRenderer(db.dialect, db.mapping, entity)
			filter.args = arguments

			rendered, err := filter.renderBodyAt(*entity.QueryFilter, 0)
			if err != nil {
				return reflect.Value{}, err
			}

			// The filter writes its columns with the alias of the table.
			condition, arguments, alias = condition+" AND "+rendered, filter.args, " AS "+quote(filter.rows[0].alias)
		}

		statement := "SELECT " + strings.Join(columns, ", ") + " FROM " + quote(entity.Table) +
			alias + " WHERE " + condition + orderBy
		if err := db.scanEntities(ctx, entity, entityType, statement, arguments, track, &result); err != nil {
			return reflect.Value{}, err
		}
	}

	return result, nil
}

func (db *DB) scanEntities(ctx context.Context, entity *EntityMap, entityType reflect.Type, statement string, args []any, track tracker, result *reflect.Value) error {
	rows, err := db.executor().QueryContext(ctx, statement, args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		row := reflect.New(entityType)

		destinations := make([]any, len(entity.Fields))
		for index, field := range entity.Fields {
			destinations[index] = field.destination(row.Elem().Field(field.Index).Addr().Interface())
		}

		if err := rows.Scan(destinationsFor(db.dialect, destinations)...); err != nil {
			return err
		}

		if track != nil {
			var err error
			if row, err = track.track(row); err != nil {
				return err
			}
		}

		*result = reflect.Append(*result, row)
	}

	return rows.Err()
}
