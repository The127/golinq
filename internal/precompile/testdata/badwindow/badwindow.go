package badwindow

import "github.com/The127/golinq/linq"

type Order struct{ ID, UserID, Total int }

type Ranked struct{ ID, Rank int }

func InTheMiddle(q linq.Query[Order]) linq.Query[Ranked] {
	return q.Select(func(o Order) Ranked {
		return Ranked{ID: o.ID, Rank: linq.Over().PartitionBy(o.UserID).OrderBy(o.Total).Rank()}
	})
}

func WithAVariable(q linq.Query[Order]) linq.Query[Ranked] {
	window := linq.Over().OrderBy(0)

	return q.Select(func(o Order) Ranked {
		return Ranked{ID: o.ID, Rank: window.Rank()}
	})
}
