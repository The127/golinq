package linq

import "reflect"

// The methods in this file are for use inside a lambda, where a Query is a
// subquery:
//
//	db.Source[User]().Where(func(u User) bool {
//		return db.Source[Order]().Where(func(o Order) bool { return o.UserID == u.ID }).Any()
//	})
//
// The precompiler translates them to SQL, so they never run. They exist so
// that the compiler checks the types of a subquery like any other Go code.
// At the top level the same names would run the query, so the methods that do
// that have other names: Exists, CountRows, SumOf, AvgOf, MinOf and MaxOf.

const outsideLambda = "linq: subquery methods only work inside a lambda that the golinq command precompiled"

// Number is what Sum can add up.
type Number interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 | ~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~float32 | ~float64
}

// Any is true if the subquery has rows. A function keeps only the rows that match, like a Where before it.
func (Query[T]) Any(_ ...func(T) bool) bool { panic(outsideLambda) }

// Count is the number of rows of the subquery, or of the rows that a function keeps. It only works inside a query function.
func (Query[T]) Count(_ ...func(T) bool) int { panic(outsideLambda) }

// Sum adds up the selected values. Over no rows the result is NULL, so a comparison with it is false.
func (Query[T]) Sum[V Number](_ func(T) V) V { panic(outsideLambda) }

// Avg is the average of the selected values. Over no rows the result is NULL.
func (Query[T]) Avg[V Number](_ func(T) V) float64 { panic(outsideLambda) }

// Min is the smallest selected value. It only works inside a query function.
func (Query[T]) Min[V any](_ func(T) V) V { panic(outsideLambda) }

// Max is the largest selected value. It only works inside a query function.
func (Query[T]) Max[V any](_ func(T) V) V { panic(outsideLambda) }

// FirstValue is the selected value of the first row, in the order of OrderBy and ThenBy and after
// the rows that Skip leaves out. It is NULL if there is no such row, so a comparison with it is
// false. It needs a Select, and an OrderBy before it, because without one the first row is not defined:
//
//	db.Source[Order]().Where(func(o Order) bool { return o.UserID == u.ID }).
//		OrderByDescending(func(o Order) any { return o.CreatedAt }).
//		Select(func(o Order) int { return o.Total }).
//		FirstValue()
func (Query[T]) FirstValue() T { panic(outsideLambda) }

// Contains is true if value is one of the selected values:
// db.Source[Order]().Select(func(o Order) int { return o.UserID }).Contains(u.ID)
func (Query[T]) Contains(_ T) bool { panic(outsideLambda) }

// EntityOf is what the precompiler writes to name the table of a subquery.
func EntityOf[T any]() reflect.Type { return reflect.TypeFor[T]() }
