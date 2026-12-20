package linq

import "reflect"

// ManyToOne is a navigation property: the one row of another table that this
// row belongs to. Declare it as a field of the row that holds the key:
//
//	type Order struct {
//		ID     int
//		UserID int
//		User   linq.ManyToOne[User]
//	}
//
// The field is not a column. Inside a lambda, Row is the row it points to:
//
//	db.Source[Order]().Where(func(o Order) bool { return o.User.Row.Age >= 18 })
//
// The query then joins the other table. It is a LEFT JOIN, so an order whose
// user is missing stays in the result and its columns are NULL. Every use of
// the same field shares one join, and a Row can lead on to another ManyToOne.
//
// The mapping says which field of Order holds the key of the user, see
// Mapping. By convention it is named after this field and the key of the other
// table, or after the other type and its key: UserID for a User.
//
// Row is nil unless the query asked for the user with Include. It is a pointer
// so that a type can point to itself, like a User with a Manager that is a
// User. Inside a lambda it is never read, because the precompiler turns the
// lambda into SQL.
type ManyToOne[T any] struct {
	Row *T
}

// navigation marks the type for the mapping, which skips these fields.
func (ManyToOne[T]) navigation() {}

// referenceTarget is the type of the row that Row points to.
func (ManyToOne[T]) referenceTarget() reflect.Type { return reflect.TypeFor[T]() }

type reference interface{ referenceTarget() reflect.Type }

var referenceInterface = reflect.TypeFor[reference]()

// referenceTarget returns the type a ManyToOne field points to.
func referenceTarget(fieldType reflect.Type) (reflect.Type, bool) {
	if !fieldType.Implements(referenceInterface) {
		return nil, false
	}

	return reflect.Zero(fieldType).Interface().(reference).referenceTarget(), true
}
