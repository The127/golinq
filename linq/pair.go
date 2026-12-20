package linq

import "reflect"

// Pair is the row of a join. Left is the row of the query you joined from and
// Right is the row of the query you joined with. After a left join, Right is a
// pointer that is nil where nothing matched.
//
// A join of more than two queries nests, so the rows of
// db.Source[User]().Join(orders...).Join(lines...) are
// Pair[Pair[User, Order], OrderLine] and the line is p.Right.
type Pair[L, R any] struct {
	Left  L
	Right R
}

// pairTypes lets the renderer take a Pair apart without knowing its type arguments.
func (Pair[L, R]) pairTypes() (reflect.Type, reflect.Type) {
	return reflect.TypeFor[L](), reflect.TypeFor[R]()
}

type pair interface {
	pairTypes() (left, right reflect.Type)
}

var pairInterface = reflect.TypeFor[pair]()

func pairTypes(shape reflect.Type) (left, right reflect.Type, isPair bool) {
	if shape.Kind() == reflect.Pointer {
		shape = shape.Elem()
	}

	if !shape.Implements(pairInterface) {
		return nil, nil, false
	}

	left, right = reflect.Zero(shape).Interface().(pair).pairTypes()

	return left, right, true
}

// rowCount is the number of tables a shape reads.
func rowCount(shape reflect.Type) int {
	left, right, isPair := pairTypes(shape)
	if !isPair {
		return 1
	}

	return rowCount(left) + rowCount(right)
}

// leafTypes are the entity types a shape is made of, in the order of their tables.
func leafTypes(shape reflect.Type) []reflect.Type {
	left, right, isPair := pairTypes(shape)
	if !isPair {
		if shape.Kind() == reflect.Pointer {
			shape = shape.Elem()
		}

		return []reflect.Type{shape}
	}

	return append(leafTypes(left), leafTypes(right)...)
}
