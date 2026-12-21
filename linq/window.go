package linq

// Window is the OVER of a window function. A window function works on the
// rows around the current row, like its position in a group or a running
// total, and keeps all the rows. Use it in a Select:
//
//	Select(func(o Order) Ranked {
//		return Ranked{ID: o.ID, Rank: linq.Over().PartitionBy(o.UserID).OrderByDescending(o.Total).RowNumber()}
//	})
//
// PartitionBy splits the rows into groups, and the function starts again in
// each. OrderBy and OrderByDescending sort the rows of a group. Without them
// the group is not sorted. Then one function ends the chain.
//
// SQL doesn't allow a window function in a condition. To keep the rows with
// the first position of each group, Where after the Select:
//
//	Select(...).Where(func(r Ranked) bool { return r.Rank == 1 })
//
// Like the other methods that only make sense in a lambda, the precompiler
// turns these calls into SQL, and they panic if they run.
type Window struct{}

// Over starts a window. Without PartitionBy it is one group of all the rows.
func Over() Window { return Window{} }

// PartitionBy splits the rows into groups by the values. Calling it again adds more.
func (Window) PartitionBy(_ ...any) Window { panic(outsideLambda) }

// OrderBy sorts the rows of a group. Call it again to sort rows that are equal by one more key.
func (Window) OrderBy(_ any) Window { panic(outsideLambda) }

// OrderByDescending sorts the rows of a group from the highest to the lowest key.
func (Window) OrderByDescending(_ any) Window { panic(outsideLambda) }

// FrameBound is one end of the frame of a window, see Rows.
type FrameBound struct{ _ int }

// The ends of a frame that don't need a number.
var (
	UnboundedPreceding = FrameBound{}
	CurrentRow         = FrameBound{}
	UnboundedFollowing = FrameBound{}
)

// Preceding is the row that is count rows before the current one.
func Preceding(_ int) FrameBound { return FrameBound{} }

// Following is the row that is count rows after the current one.
func Following(_ int) FrameBound { return FrameBound{} }

// Range sets the rows that an aggregate or FirstValue and LastValue read, like Rows does, but the
// ends count the value of the order key and not rows. Rows with an equal key are peers, and
// CurrentRow includes all of them. Preceding(20) of OrderBy(o.Total) reaches the rows with a total up to
// 20 less. A number needs one order key that is a number, and a whole number as the offset.
func (Window) Range(_, _ FrameBound) Window { panic(outsideLambda) }

// Groups sets the rows that an aggregate or FirstValue and LastValue read, like Rows does, but the
// ends count groups of peers, which are rows with an equal order key. MySQL doesn't have it.
func (Window) Groups(_, _ FrameBound) Window { panic(outsideLambda) }

// Rows sets the rows that an aggregate or FirstValue and LastValue read, from
// one end to the other, like Rows(linq.UnboundedPreceding, linq.CurrentRow) for
// a running total. Without Rows, a window with an order reads from the first
// row of the group to the current one, and without an order the whole group.
// Note that this means LastValue returns the current row, unless you set a frame
// that goes to UnboundedFollowing.
func (Window) Rows(_, _ FrameBound) Window { panic(outsideLambda) }

// RowNumber is the position of the row in its group, from 1.
func (Window) RowNumber() int { panic(outsideLambda) }

// Rank is the position of the row. Rows with equal keys share it, and the next position is skipped.
func (Window) Rank() int { panic(outsideLambda) }

// DenseRank is like Rank, but no position is skipped.
func (Window) DenseRank() int { panic(outsideLambda) }

// PercentRank is the position of the row from 0 for the first to 1 for the last.
func (Window) PercentRank() float64 { panic(outsideLambda) }

// Ntile splits the group into buckets of equal size, and returns the number of the bucket of the row, from 1.
func (Window) Ntile(_ int) int { panic(outsideLambda) }

// Count is the number of rows of the frame.
func (Window) Count() int { panic(outsideLambda) }

// Sum adds up the value over the frame.
func (Window) Sum[V Number](_ V) V { panic(outsideLambda) }

// Avg is the average of the value over the frame.
func (Window) Avg[V Number](_ V) float64 { panic(outsideLambda) }

// Min is the smallest value of the frame.
func (Window) Min[V any](_ V) V { panic(outsideLambda) }

// Max is the largest value of the frame.
func (Window) Max[V any](_ V) V { panic(outsideLambda) }

// Lag is the value of the row that is offset rows before this one in the group. It
// is nil if there is none, so the field that takes it is a pointer.
func (Window) Lag[V any](_ V, _ int) *V { panic(outsideLambda) }

// Lead is the value of the row that is offset rows after this one in the group. It
// is nil if there is none, so the field that takes it is a pointer.
func (Window) Lead[V any](_ V, _ int) *V { panic(outsideLambda) }

// FirstValue is the value of the first row of the frame.
func (Window) FirstValue[V any](_ V) V { panic(outsideLambda) }

// LastValue is the value of the last row of the frame.
func (Window) LastValue[V any](_ V) V { panic(outsideLambda) }
