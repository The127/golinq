package linq

import (
	"fmt"
	"reflect"
)

// ForeignKeyMap is a foreign key that a configuration declares without a navigation property.
type ForeignKeyMap struct {
	// Field is the field of the entity that holds the key of the principal.
	Field string
	// Principal is the struct that the foreign key points to.
	Principal reflect.Type
	// PrincipalKey is the field of the principal that the foreign key points to. Without one, it is the key.
	PrincipalKey string
	// Name is the name of the constraint. Without one, the NamingStrategy chooses.
	Name string
	// Err is the error that a violation of the foreign key becomes.
	Err error
}

// ForeignKeyBuilder configures a foreign key of T that points to a row of R.
type ForeignKeyBuilder[T, R any] struct {
	pendingLambdas
	builder *EntityBuilder[T]
	// position is the index in entity.ForeignKeys, or -1 if the field is wrong.
	position int
}

// HasForeignKey says that a field of T holds the key of a row of R, for a struct
// that has no navigation property for it:
//
//	builder.HasForeignKey[Author](func(b Book) any { return b.AuthorID })
//
// Migrations create the constraint, and SaveChanges writes the rows in the order that it needs.
func (builder *EntityBuilder[T]) HasForeignKey[R any](_ func(T) any) *ForeignKeyBuilder[T, R] {
	foreignKey := &ForeignKeyBuilder[T, R]{builder: builder, position: -1}

	name := builder.fieldName()
	if builder.mapped(name) {
		foreignKey.position = len(builder.entity.ForeignKeys)
		builder.entity.ForeignKeys = append(builder.entity.ForeignKeys, ForeignKeyMap{Field: name, Principal: reflect.TypeFor[R]()})
	}

	return foreignKey
}

// WithLambda is what the precompiler puts in front of a call that takes a
// function. Don't call it yourself.
func (foreignKey *ForeignKeyBuilder[T, R]) WithLambda(body Node, args func() []any) *ForeignKeyBuilder[T, R] {
	foreignKey.addLambda(body, args)
	return foreignKey
}

// HasPrincipalKey names the field of R that the foreign key points to. It has to
// be the key or an alternate key of R. Without it, the foreign key points to the key.
func (foreignKey *ForeignKeyBuilder[T, R]) HasPrincipalKey(_ func(R) any) *ForeignKeyBuilder[T, R] {
	principal := namedField(&foreignKey.pendingLambdas, reflect.TypeFor[R](), &foreignKey.builder.problems)
	foreignKey.change(func(mapped *ForeignKeyMap) { mapped.PrincipalKey = principal })

	return foreignKey
}

// WithError makes SaveChanges return err when this foreign key is violated. The
// error still matches ErrForeignKeyViolation, and errors.As finds the *DatabaseError.
func (foreignKey *ForeignKeyBuilder[T, R]) WithError(err error) *ForeignKeyBuilder[T, R] {
	foreignKey.change(func(mapped *ForeignKeyMap) { mapped.Err = err })
	return foreignKey
}

// HasConstraintName names the foreign key constraint in the database.
func (foreignKey *ForeignKeyBuilder[T, R]) HasConstraintName(name string) *ForeignKeyBuilder[T, R] {
	foreignKey.change(func(mapped *ForeignKeyMap) { mapped.Name = name })
	return foreignKey
}

func (foreignKey *ForeignKeyBuilder[T, R]) change(apply func(*ForeignKeyMap)) {
	if foreignKey.position >= 0 {
		apply(&foreignKey.builder.entity.ForeignKeys[foreignKey.position])
	}
}

// foreignKeyReference is a foreign key of the model, however it was declared.
type foreignKeyReference struct {
	// holder is the struct with the foreign key, and principal is the one that it points to.
	holder, principal reflect.Type
	// foreign is a field of the holder, and principalKey is a field of the principal.
	foreign, principalKey FieldMap
	constraintName        string
	violationError        error
}

// foreignKeysOf returns the foreign keys that the navigation properties of a struct
// imply, and then the ones that its configuration declares. A OneToMany gives a
// foreign key of the other struct.
func (mapping *Mapping) foreignKeysOf(ownerType reflect.Type) ([]foreignKeyReference, error) {
	var references []foreignKeyReference

	owner := mapping.forType(ownerType)

	for index := range ownerType.NumField() {
		field := ownerType.Field(index)
		if !field.IsExported() || !fieldIsNavigation(field.Type) {
			continue
		}

		reference, err := mapping.foreignKeyOfNavigation(ownerType, field)
		if err != nil {
			return nil, err
		}

		reference.constraintName, reference.violationError = owner.ForeignKeyNames[field.Name], owner.ForeignKeyErrors[field.Name]
		references = append(references, reference)
	}

	for _, declared := range owner.ForeignKeys {
		reference, err := mapping.declaredForeignKey(ownerType, declared)
		if err != nil {
			return nil, err
		}

		references = append(references, reference)
	}

	return references, nil
}

func (mapping *Mapping) foreignKeyOfNavigation(ownerType reflect.Type, field reflect.StructField) (foreignKeyReference, error) {
	target, err := mapping.navigationTarget(ownerType, field.Name)
	if err != nil {
		return foreignKeyReference{}, err
	}

	// A ManyToOne holds the foreign key itself, a OneToMany finds it on the other struct.
	reference := foreignKeyReference{holder: ownerType, principal: target}
	if _, isMany := collectionTarget(field.Type); isMany {
		reference.holder, reference.principal = target, ownerType
	}

	if _, err := mapping.foreignKeyColumn(ownerType, field.Name); err != nil {
		return foreignKeyReference{}, err
	}

	if _, err := mapping.principalColumn(ownerType, field.Name); err != nil {
		return foreignKeyReference{}, err
	}

	foreignName, err := mapping.foreignKey(ownerType, field.Name)
	if err != nil {
		return foreignKeyReference{}, err
	}

	_, principalName, err := mapping.principalKey(ownerType, field.Name)
	if err != nil {
		return foreignKeyReference{}, err
	}

	reference.foreign, _ = mapping.forType(reference.holder).fieldNamed(foreignName)
	reference.principalKey, _ = mapping.forType(reference.principal).fieldNamed(principalName)

	return reference, nil
}

func (mapping *Mapping) declaredForeignKey(holderType reflect.Type, declared ForeignKeyMap) (foreignKeyReference, error) {
	label := holderType.Name() + "." + declared.Field

	if declared.Principal.Kind() != reflect.Struct {
		return foreignKeyReference{}, fmt.Errorf("the foreign key %s points to %s, which is not a struct", label, declared.Principal)
	}

	foreign, mapped := mapping.forType(holderType).fieldNamed(declared.Field)
	if !mapped {
		return foreignKeyReference{}, fmt.Errorf("the foreign key %s is not a mapped field", label)
	}

	principal := mapping.forType(declared.Principal)
	if _, err := principal.keyColumn(declared.Principal.Name()); err != nil {
		return foreignKeyReference{}, err
	}

	principalName := declared.PrincipalKey
	if principalName == "" {
		principalName = principal.Key
	}

	principalKey, mapped := principal.fieldNamed(principalName)
	if !mapped || (principalName != principal.Key && !principal.isAlternateKey(principalName)) {
		return foreignKeyReference{}, fmt.Errorf("the foreign key %s points to %s.%s, which is not the key or an alternate key of %s. Declare it with HasAlternateKey or the tag `altkey:\"\"`",
			label, declared.Principal.Name(), principalName, declared.Principal.Name())
	}

	return foreignKeyReference{
		holder: holderType, principal: declared.Principal, foreign: foreign, principalKey: principalKey,
		constraintName: declared.Name, violationError: declared.Err,
	}, nil
}
