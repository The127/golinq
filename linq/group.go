package linq

import "slices"

// Group is the rows of a query that have the same key. A function that takes
// a Group, like the one of Select after GroupBy, reads its key and adds up its
// rows:
//
//	db.Source[Order]().
//		GroupBy(func(o Order) int { return o.UserID }).
//		Select(func(g linq.Group[int, Order]) UserTotals {
//			return UserTotals{UserID: g.Key, Orders: g.Count(), Total: g.Sum(func(o Order) int { return o.Total })}
//		})
//
// A Group only exists inside such a function, so its methods panic anywhere else.
type Group[K, T any] struct {
	// Key is what GroupBy returned for the rows. If GroupBy returned a struct
	// literal, read one of its fields, like g.Key.UserID.
	Key K
}

// Count is the number of rows of the group.
func (Group[K, T]) Count() int { panic(outsideLambda) }

// Sum adds up the selected values of the rows.
func (Group[K, T]) Sum[V Number](_ func(T) V) V { panic(outsideLambda) }

// Avg is the average of the selected values of the rows.
func (Group[K, T]) Avg[V Number](_ func(T) V) float64 { panic(outsideLambda) }

// Min is the smallest selected value of the rows.
func (Group[K, T]) Min[V any](_ func(T) V) V { panic(outsideLambda) }

// Max is the largest selected value of the rows.
func (Group[K, T]) Max[V any](_ func(T) V) V { panic(outsideLambda) }

// Grouped is a query after GroupBy. Where filters the groups and Select reads them.
type Grouped[K, T any] struct {
	queryState
	pendingLambdas
}

// GroupBy puts the rows that have the same key in a group. The key is one value,
// like o.UserID, or a struct literal with keyed fields for more than one column,
// like UserAndStatus{UserID: o.UserID, Status: o.Status}.
//
// Besides columns, a key can hold numbers, like o.Total % 40. They are written into
// the SQL, because the database only treats the key in the column list and in
// GROUP BY as one expression if they are not arguments.
func (q Query[T]) GroupBy[K any](_ func(T) K) Grouped[K, T] {
	keyBody := q.nextLambda()
	q = q.over()

	grouped := Grouped[K, T]{queryState: q.queryState}
	if len(q.orders) > 0 || q.skip != nil || q.take != nil {
		// The sort and the paging of rows before the grouping would be lost or
		// applied to the groups, which means something else.
		grouped.problem = "OrderBy, Skip and Take must come after GroupBy, where they sort and page the groups"
	}

	grouped.groupKey = &keyBody

	return grouped
}

// WithLambda is what the precompiler puts in front of a call that takes a
// lambda. Don't call it yourself.
func (g Grouped[K, T]) WithLambda(body Node, args func() []any) Grouped[K, T] {
	g.addLambda(body, args)
	return g
}

// Where keeps the groups that match. It becomes HAVING, so it can use the
// aggregates of the group, like g.Count() > 1.
func (g Grouped[K, T]) Where(_ func(Group[K, T]) bool) Grouped[K, T] {
	taken := g.nextLambda()
	g.havings = append(slices.Clone(g.havings), taken)

	return g
}

// OrderBy sorts the groups. Like Where, its function can read the key and the
// aggregates of the group. It replaces an earlier sort, and ThenBy adds to it.
func (g Grouped[K, T]) OrderBy(key func(Group[K, T]) any) Grouped[K, T] {
	g.orders = []order{{key: g.nextLambda()}}
	return g
}

// OrderByDescending sorts the groups from the highest to the lowest key.
func (g Grouped[K, T]) OrderByDescending(key func(Group[K, T]) any) Grouped[K, T] {
	g.orders = []order{{key: g.nextLambda(), descending: true}}
	return g
}

// ThenBy sorts the groups that are equal so far by one more key.
func (g Grouped[K, T]) ThenBy(key func(Group[K, T]) any) Grouped[K, T] {
	g.orders = append(slices.Clone(g.orders), order{key: g.nextLambda()})
	return g
}

// ThenByDescending sorts the groups that are equal so far by one more key, from the highest to the lowest.
func (g Grouped[K, T]) ThenByDescending(key func(Group[K, T]) any) Grouped[K, T] {
	g.orders = append(slices.Clone(g.orders), order{key: g.nextLambda(), descending: true})
	return g
}

// Skip leaves out the first groups. Use it after a sort.
func (g Grouped[K, T]) Skip(count int) Grouped[K, T] {
	g.skip = &count
	return g
}

// Take keeps the first groups. Use it after a sort.
func (g Grouped[K, T]) Take(count int) Grouped[K, T] {
	g.take = &count
	return g
}

// nextLambda takes the next function, which reads a group of rows of T.
func (g *Grouped[K, T]) nextLambda() bound {
	taken := g.takeLambda()
	taken.rowType = g.entityType

	return taken
}

// Select maps each group to R. Like Query.Select, the function returns a struct
// literal with keyed fields, or a single value.
func (g Grouped[K, T]) Select[R any](_ func(Group[K, T]) R) Query[R] {
	taken := g.nextLambda()
	state := g.queryState
	state.projection = &taken

	return Query[R]{queryState: state}
}
