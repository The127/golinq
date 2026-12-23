package linq

import (
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
)

// Validate reports everything the mapping of the given entity types can't work
// out, and the mapping of the types their navigation properties lead to. Call
// it once at startup, after you applied the configurations:
//
//	if err := db.Validate(linq.EntityOf[User](), linq.EntityOf[Order]()); err != nil {
//		log.Fatal(err)
//	}
//
// Every query checks the types it reads too, so a mistake never gives wrong
// SQL. Validate finds it before the first query does.
func (db *DB) Validate(entityTypes ...reflect.Type) error {
	var failures []error

	for _, entityType := range entityTypes {
		if err := db.mapping.validate(entityType); err != nil {
			failures = append(failures, err)
		}
	}

	return errors.Join(failures...)
}

// validate checks an entity type and, one after the other, the types its
// navigation properties lead to. The answer is kept until a configuration
// changes the mapping.
func (mapping *Mapping) validate(entityType reflect.Type) error {
	mapping.mu.Lock()
	known, isKnown := mapping.validated[entityType]
	mapping.mu.Unlock()

	if isKnown {
		return known
	}

	var problems []string

	visited := map[reflect.Type]bool{}

	var visit func(reflect.Type)

	visit = func(current reflect.Type) {
		if visited[current] {
			return
		}

		visited[current] = true
		found, targets := mapping.problemsOf(current)
		problems = append(problems, found...)

		for _, target := range targets {
			visit(target)
		}
	}
	visit(entityType)

	var result error
	if len(problems) > 0 {
		result = errors.New("linq: the mapping is not valid:\n  - " + strings.Join(problems, "\n  - "))
	}

	mapping.mu.Lock()
	mapping.validated[entityType] = result
	mapping.mu.Unlock()

	return result
}

// problemsOf lists what is wrong with one entity type. It also returns the
// types that its navigation properties and foreign keys lead to, which have to be checked as well.
func (mapping *Mapping) problemsOf(entityType reflect.Type) (problems []string, targets []reflect.Type) {
	name := entityType.Name()
	if entityType.Kind() != reflect.Struct {
		return []string{fmt.Sprintf("%s is not a struct, so it can't be an entity", entityType)}, nil
	}

	entity := mapping.forType(entityType)

	problems = append(problems, entity.tagProblems...)
	switch {
	case len(entity.taggedKeys) > 1:
		problems = append(problems, fmt.Sprintf("%s marks more than one field as its key (%s), and a composite key is not supported", name, strings.Join(entity.taggedKeys, ", ")))
	case entity.Key == "" && !entity.Keyless:
		problems = append(problems, fmt.Sprintf("%s has no key. Name a field ID or %sID, mark one with the tag `db:\",key\"`, call HasKey in its configuration, or declare it keyless with a Keyless() method or HasNoKey", name, name))
	case entity.Key != "":
		if _, mapped := entity.column(entity.Key); !mapped {
			problems = append(problems, fmt.Sprintf("the key %s of %s is not a mapped field", entity.Key, name))
		}
	}

	columns := map[string]string{}

	var versions []string

	for _, field := range entity.Fields {
		fieldType := entityType.Field(field.Index).Type
		if field.Xmin && fieldType != reflect.TypeFor[uint32]() {
			problems = append(problems, fmt.Sprintf("%s.%s is the xmin of the row, so it must be a uint32, not %s", name, field.Name, fieldType))
		}

		if field.Version {
			versions = append(versions, field.Name)

			if !isIntegerKind(fieldType.Kind()) {
				problems = append(problems, fmt.Sprintf("%s.%s is the version, so it must be an integer, not %s", name, field.Name, fieldType))
			}

			if field.Name == entity.Key {
				problems = append(problems, fmt.Sprintf("%s.%s can't be the key and the version", name, field.Name))
			}
		}

		switch {
		case field.JSON && !isJSONType(fieldType):
			problems = append(problems, fmt.Sprintf("%s.%s of type %s can't be stored as JSON. Use a struct, a map, a slice or a pointer to one", name, field.Name, fieldType))
		case !field.JSON && !isColumnType(fieldType):
			problems = append(problems, fmt.Sprintf("%s.%s of type %s can't be a column. Store it as JSON with the tag `db:\",json\"`, leave it out with the tag `db:\"-\"`, or make it a navigation property", name, field.Name, fieldType))
		}

		if other, taken := columns[field.Column]; taken {
			problems = append(problems, fmt.Sprintf("%s.%s and %s.%s both map to the column %s", name, other, name, field.Name, field.Column))
		}

		columns[field.Column] = field.Name
	}

	if len(versions) > 1 {
		problems = append(problems, fmt.Sprintf("%s has more than one version field (%s)", name, strings.Join(versions, ", ")))
	}

	for index := range entityType.NumField() {
		field := entityType.Field(index)
		if !field.IsExported() || !fieldIsNavigation(field.Type) {
			continue
		}

		target, err := mapping.navigationTarget(entityType, field.Name)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}

		targets = append(targets, target)
		if _, err := mapping.foreignKeyColumn(entityType, field.Name); err != nil {
			problems = append(problems, err.Error())
		}
	}

	for _, declared := range entity.ForeignKeys {
		if _, err := mapping.declaredForeignKey(entityType, declared); err != nil {
			problems = append(problems, err.Error())
		}

		targets = append(targets, declared.Principal)
	}

	return problems, targets
}

func isIntegerKind(kind reflect.Kind) bool {
	switch kind {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	default:
		return false
	}
}

// isColumnType tells whether a Go type can be read from one column.
func isColumnType(fieldType reflect.Type) bool {
	if fieldType.Kind() == reflect.Pointer {
		fieldType = fieldType.Elem()
	}

	switch {
	case reflect.PointerTo(fieldType).Implements(scannerType) || fieldType == reflect.TypeFor[time.Time]():
		return true
	case fieldType.Kind() == reflect.Slice:
		return fieldType.Elem().Kind() == reflect.Uint8
	}

	switch fieldType.Kind() {
	case reflect.Bool, reflect.String, reflect.Float32, reflect.Float64,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	}

	return false
}

// isJSONType tells whether encoding/json can store a Go type as an object, an array or a value.
func isJSONType(fieldType reflect.Type) bool {
	if fieldType.Kind() == reflect.Pointer {
		fieldType = fieldType.Elem()
	}

	switch fieldType.Kind() {
	case reflect.Struct, reflect.Map, reflect.Slice, reflect.Array, reflect.Interface,
		reflect.Bool, reflect.String, reflect.Float32, reflect.Float64,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	}

	return false
}

var scannerType = reflect.TypeFor[sql.Scanner]()

// navigationTarget is the type of the rows that a navigation field leads to.
func (mapping *Mapping) navigationTarget(ownerType reflect.Type, fieldName string) (reflect.Type, error) {
	field, found := ownerType.FieldByName(fieldName)
	if !found {
		return nil, fmt.Errorf("%s has no field %s", ownerType.Name(), fieldName)
	}

	target, isMany := collectionTarget(field.Type)
	if !isMany {
		var isOne bool
		if target, isOne = referenceTarget(field.Type); !isOne {
			return nil, fmt.Errorf("%s.%s is not a OneToMany or ManyToOne field", ownerType.Name(), fieldName)
		}
	}

	if target.Kind() != reflect.Struct {
		return nil, fmt.Errorf("%s.%s leads to %s, which is not a struct", ownerType.Name(), fieldName, target)
	}

	return target, nil
}

// foreignKey is the name of the field that holds the foreign key of a
// navigation field. A tag or a configuration decides. Without one, the
// convention looks for a field on the struct that holds the key, in any
// letter case, and it names the fields it looked for if there is none.
func (mapping *Mapping) foreignKey(ownerType reflect.Type, fieldName string) (string, error) {
	if explicit := mapping.forType(ownerType).Relations[fieldName]; explicit != "" {
		return explicit, nil
	}

	target, err := mapping.navigationTarget(ownerType, fieldName)
	if err != nil {
		return "", err
	}

	_, isMany := collectionTarget(mustField(ownerType, fieldName).Type)
	label := ownerType.Name() + "." + fieldName
	hint := "Add a field with that name, or name the foreign key with the tag `fk:\"...\"` or HasForeignKey"

	if !isMany {
		// The foreign key is a field of this struct. It points to the key of the target.
		targetKey := mapping.forType(target).Key
		if targetKey == "" {
			return "", fmt.Errorf("%s leads to %s, which has no key to point to", label, target.Name())
		}

		candidates := unique(fieldName+targetKey, target.Name()+targetKey)
		if found, ok := fieldNamed(ownerType, candidates); ok {
			return found, nil
		}

		return "", fmt.Errorf("%s needs a foreign key and has none named %s. %s", label, strings.Join(candidates, " or "), hint)
	}

	// The foreign key is a field of the other struct. The ManyToOne field
	// there that points back to this struct says which one.
	ownerKey := mapping.forType(ownerType).Key
	if ownerKey == "" {
		return "", fmt.Errorf("%s leads to rows that point to %s, which has no key to point to", label, ownerType.Name())
	}

	var inverses []string

	for index := range target.NumField() {
		field := target.Field(index)
		if pointed, isOne := referenceTarget(field.Type); isOne && pointed == ownerType && field.IsExported() {
			inverses = append(inverses, field.Name)
		}
	}

	if len(inverses) > 1 {
		return "", fmt.Errorf("%s can't tell which of %s.%s is its other side. Name the foreign key with the tag `fk:\"...\"` or HasForeignKey", label, target.Name(), strings.Join(inverses, " and "))
	}

	candidates := []string{ownerType.Name() + ownerKey}

	if len(inverses) == 1 {
		if explicit := mapping.forType(target).Relations[inverses[0]]; explicit != "" {
			return explicit, nil
		}

		candidates = unique(inverses[0]+ownerKey, ownerType.Name()+ownerKey)
	}

	if found, ok := fieldNamed(target, candidates); ok {
		return found, nil
	}

	return "", fmt.Errorf("%s needs a foreign key on %s and has none named %s. %s", label, target.Name(), strings.Join(candidates, " or "), hint)
}

// principalKey is the name of the field of the principal that the foreign key of a
// navigation field points to, and the type of the principal. A tag or a
// configuration decides. Without one it is the key. It has to be the key or an
// alternate key of one field. A OneToMany can also take it from the ManyToOne on
// the other side.
func (mapping *Mapping) principalKey(ownerType reflect.Type, fieldName string) (principalType reflect.Type, principalField string, err error) {
	target, err := mapping.navigationTarget(ownerType, fieldName)
	if err != nil {
		return nil, "", err
	}

	principalType = target
	explicit := mapping.forType(ownerType).PrincipalKeys[fieldName]

	if _, isMany := collectionTarget(mustField(ownerType, fieldName).Type); isMany {
		principalType = ownerType

		for index := range target.NumField() {
			field := target.Field(index)
			if pointed, isOne := referenceTarget(field.Type); isOne && pointed == ownerType && field.IsExported() && explicit == "" {
				explicit = mapping.forType(target).PrincipalKeys[field.Name]
			}
		}
	}

	principal := mapping.forType(principalType)
	if explicit == "" {
		return principalType, principal.Key, nil
	}

	if explicit != principal.Key && !principal.isAlternateKey(explicit) {
		return nil, "", fmt.Errorf("%s.%s points to %s.%s, which is not the key or an alternate key of %s. Declare it with HasAlternateKey or the tag `altkey:\"\"`", ownerType.Name(), fieldName, principalType.Name(), explicit, principalType.Name())
	}

	return principalType, explicit, nil
}

// principalColumn is the column that the foreign key of a navigation field points to.
func (mapping *Mapping) principalColumn(ownerType reflect.Type, fieldName string) (string, error) {
	principalType, principalField, err := mapping.principalKey(ownerType, fieldName)
	if err != nil {
		return "", err
	}

	principal := mapping.forType(principalType)
	if principalField == "" {
		return principal.keyColumn(principalType.Name())
	}

	column, found := principal.column(principalField)
	if !found {
		return "", fmt.Errorf("%s.%s points to %s.%s, which is not a mapped field", ownerType.Name(), fieldName, principalType.Name(), principalField)
	}

	return column, nil
}

// foreignKeyColumn is foreignKey as a column, and it checks that the field is mapped.
func (mapping *Mapping) foreignKeyColumn(ownerType reflect.Type, fieldName string) (string, error) {
	foreign, err := mapping.foreignKey(ownerType, fieldName)
	if err != nil {
		return "", err
	}

	target, _ := mapping.navigationTarget(ownerType, fieldName)

	holder := ownerType
	if _, isMany := collectionTarget(mustField(ownerType, fieldName).Type); isMany {
		holder = target
	}

	column, mapped := mapping.forType(holder).column(foreign)
	if !mapped {
		return "", fmt.Errorf("%s.%s uses the foreign key %s, which is not a mapped field of %s", ownerType.Name(), fieldName, foreign, holder.Name())
	}

	return column, nil
}

// unique drops the names that repeat, so a message doesn't say "UserID or UserID".
func unique(names ...string) []string {
	var kept []string
	for _, name := range names {
		if !slices.Contains(kept, name) {
			kept = append(kept, name)
		}
	}

	return kept
}

func mustField(entityType reflect.Type, name string) reflect.StructField {
	field, _ := entityType.FieldByName(name)
	return field
}

// fieldNamed finds the first candidate that is a field of the struct, in any letter case.
func fieldNamed(structType reflect.Type, candidates []string) (string, bool) {
	for _, candidate := range candidates {
		for index := range structType.NumField() {
			if field := structType.Field(index); field.IsExported() && strings.EqualFold(field.Name, candidate) {
				return field.Name, true
			}
		}
	}

	return "", false
}
