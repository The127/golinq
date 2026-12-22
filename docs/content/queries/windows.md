# Window functions

A window function looks at the rows around the current row, like its position in a group or the total so far, and keeps every row. `GroupBy` can't do that, because it collapses the rows of a group into one.

You write it in a `Select`, starting with `linq.Over()`:

```go
type Ranked struct{ ID, UserID, Rank int }

ranked, err := db.Source[Order]().
	Select(func(o Order) Ranked {
		return Ranked{
			ID:     o.ID,
			UserID: o.UserID,
			Rank:   linq.Over().PartitionBy(o.UserID).OrderByDescending(o.Total).RowNumber(),
		}
	}).
	ToList(ctx)
```

`PartitionBy` splits the rows into groups, and the function starts again in each. `OrderBy` and `OrderByDescending` sort the rows of a group. Without `PartitionBy` all rows are one group. A window ends with one function:

| Function | Result |
| --- | --- |
| `RowNumber()`, `Rank()`, `DenseRank()` | The position of the row, as an `int`. `Rank` gives equal rows the same position and skips the next one. `DenseRank` doesn't skip |
| `PercentRank()` | The position from 0 to 1, as a `float64` |
| `Ntile(n)` | The number of the bucket of the row, when the group is split into `n` buckets |
| `Count()`, `Sum(v)`, `Avg(v)`, `Min(v)`, `Max(v)` | The aggregate over the frame, see below |
| `Lag(v, n)`, `Lead(v, n)` | The value `n` rows before or after, as a pointer that is nil if there is no such row |
| `FirstValue(v)`, `LastValue(v)` | The value of the first or last row of the frame |

## Filtering by a window

SQL doesn't allow a window function in a condition. A `Where` after the `Select` works, because golinq writes the `Select` as a subquery:

```go
firstOrders, err := db.Source[Order]().
	Select(func(o Order) Ranked {
		return Ranked{ID: o.ID, UserID: o.UserID, Rank: linq.Over().PartitionBy(o.UserID).OrderByDescending(o.Total).RowNumber()}
	}).
	Where(func(r Ranked) bool { return r.Rank == 1 }).
	ToList(ctx)
// The order with the highest total of each user.
```

Use a window in `Select` or `OrderBy`. In a `Where` it gives an error that says so.

## Running totals and the frame

An aggregate reads a frame of rows around the current one. With an order and no frame, it reads from the first row of the group to the current row. Without an order it reads the whole group. Set the frame with `Rows`:

```go
Running: linq.Over().PartitionBy(o.UserID).OrderBy(o.ID).Rows(linq.UnboundedPreceding, linq.CurrentRow).Sum(o.Total),
Moving:  linq.Over().OrderBy(o.ID).Rows(linq.Preceding(2), linq.CurrentRow).Sum(o.Total),
```

The ends are `linq.UnboundedPreceding`, `linq.Preceding(n)`, `linq.CurrentRow`, `linq.Following(n)` and `linq.UnboundedFollowing`.

`Rows` counts rows. `Range` counts the value of the order key instead, and rows with an equal key are peers, so `CurrentRow` includes all of them. `Groups` counts groups of peers. For the totals 10, 50 and 70, `OrderBy(o.Total).Range(linq.Preceding(20), linq.CurrentRow).Sum(o.Total)` adds up the rows with a total of at most 20 less than the current one. A `Range` with a number as its end needs one order key that is a number, and a whole number as the offset. MySQL has no `Groups`, and a window that uses it returns an error. Note that without a frame, `LastValue` returns the current row. For the last row of the group, use `Rows(linq.UnboundedPreceding, linq.UnboundedFollowing)`.

## Limits

- Write the whole window in the lambda. A window can be a local variable of the lambda, like `rank := linq.Over().PartitionBy(o.UserID).RowNumber()`, but not a variable outside it, and each field of the result needs its own `linq.Over()`.
- A window function can't be inside an aggregate or in `Where`, `GroupBy` or a join key.
- Both PostgreSQL and MySQL 8 support all of these. MySQL before 8.0 doesn't have window functions.
