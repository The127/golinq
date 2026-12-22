package linq

import "reflect"

// OneToMany is a navigation property: the rows of another table that belong to
// this one. Declare it as a field of the owner:
//
//	type User struct {
//		ID     int
//		Orders linq.OneToMany[Order]
//	}
//
// The field is not a column. Rows is empty unless the query asked for the
// orders with Include. Inside a lambda the field reads
// the rows of Order that have the owner's key in their foreign key field:
//
//	db.Source[User]().Where(func(u User) bool { return u.Orders.Any() })
//	db.Source[User]().Where(func(u User) bool { return u.Orders.Where(func(o Order) bool { return o.Total > 60 }).Count() > 1 })
//
// The mapping says which field of Order holds the key of the owner, see
// Mapping. By convention it is named after the ManyToOne field of Order that
// points back, or after the owner, and its key: UserID for a User. The
// precompiler turns these calls into the same subquery you would write with
// db.Source[Order]() and a condition on the key.
type OneToMany[T any] struct {
	// Rows are the related rows that Include loaded. It is nil until then. On a
	// Set, they are the pointers that the Session tracks.
	Rows []*T
}

// navigation marks the type for the mapping, which skips these fields.
func (OneToMany[T]) navigation() {}

// collectionTarget is the type of the rows in Rows.
func (OneToMany[T]) collectionTarget() reflect.Type { return reflect.TypeFor[T]() }

type collection interface{ collectionTarget() reflect.Type }

var collectionInterface = reflect.TypeFor[collection]()

// collectionTarget returns the type a OneToMany field holds.
func collectionTarget(fieldType reflect.Type) (reflect.Type, bool) {
	if !fieldType.Implements(collectionInterface) {
		return nil, false
	}

	return reflect.Zero(fieldType).Interface().(collection).collectionTarget(), true
}

// Where keeps the rows that match. It takes a function or a Predicate.
func (many OneToMany[T]) Where[P ~func(T) bool | Predicate[T]](_ P) OneToMany[T] {
	panic(outsideLambda)
}

// IgnoreQueryFilters leaves out the query filter of the rows, like Query.IgnoreQueryFilters does.
func (many OneToMany[T]) IgnoreQueryFilters() OneToMany[T] { panic(outsideLambda) }

// Any is true if there is at least one row. A function keeps only the rows that match,
// so u.Orders.Any(func(o Order) bool { return o.Total > 60 }) is the same as Where(...).Any().
func (OneToMany[T]) Any(_ ...func(T) bool) bool { panic(outsideLambda) }

// Count is the number of related rows, or of the rows that a function keeps. It only works inside a query function.
func (OneToMany[T]) Count(_ ...func(T) bool) int { panic(outsideLambda) }

// Sum adds up the selected values. Over no rows the result is NULL, so a comparison with it is false.
func (OneToMany[T]) Sum[V Number](_ func(T) V) V { panic(outsideLambda) }

// Min is the smallest selected value. It only works inside a query function.
func (OneToMany[T]) Min[V any](_ func(T) V) V { panic(outsideLambda) }

// Max is the largest selected value. It only works inside a query function.
func (OneToMany[T]) Max[V any](_ func(T) V) V { panic(outsideLambda) }
