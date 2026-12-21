package example

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/The127/golinq/linq"
)

// The orders of the test data are 1 (user 1, total 50), 2 (user 1, total 70) and 3 (user 3, total 10).

type RankedOrder struct {
	ID     int
	UserID int
	Rank   int
}

type RunningOrder struct {
	ID      int
	Running int
}

type PreviousOrder struct {
	ID       int
	Previous *int
	Next     *int
}

type OrderStatistics struct {
	ID      int
	Count   int
	Average float64
	Lowest  int
	Highest int
	First   int
	Last    int
}

type OrderPosition struct {
	ID         int
	Rank       int
	DenseRank  int
	Bucket     int
	Percentile float64
}

func TestRowNumberCountsInsideEachPartition(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			ranked, err := db.Source[Order]().
				Select(func(o Order) RankedOrder {
					return RankedOrder{ID: o.ID, UserID: o.UserID, Rank: linq.Over().PartitionBy(o.UserID).OrderByDescending(o.Total).RowNumber()}
				}).
				OrderBy(func(r RankedOrder) any { return r.ID }).
				ToList(ctx)

			// assert
			got := make([]int, len(ranked))
			for index, row := range ranked {
				got[index] = row.Rank
			}

			if err != nil || !slices.Equal(got, []int{2, 1, 1}) {
				t.Errorf("got %v and %v, want the ranks 2, 1, 1", got, err)
			}
		})
	}
}

func TestTheFirstOrderOfEachUserIsAWhereAfterTheWindow(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			top, err := db.Source[Order]().
				Select(func(o Order) RankedOrder {
					return RankedOrder{ID: o.ID, UserID: o.UserID, Rank: linq.Over().PartitionBy(o.UserID).OrderByDescending(o.Total).RowNumber()}
				}).
				Where(func(r RankedOrder) bool { return r.Rank == 1 }).
				OrderBy(func(r RankedOrder) any { return r.ID }).
				ToList(ctx)

			// assert
			if err != nil || len(top) != 2 || top[0].ID != 2 || top[1].ID != 3 {
				t.Errorf("got %v and %v, want the orders 2 and 3", top, err)
			}
		})
	}
}

func TestARunningTotalAndAMovingSum(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			running, runningError := db.Source[Order]().
				Select(func(o Order) RunningOrder {
					return RunningOrder{ID: o.ID, Running: linq.Over().PartitionBy(o.UserID).OrderBy(o.ID).Rows(linq.UnboundedPreceding, linq.CurrentRow).Sum(o.Total)}
				}).
				OrderBy(func(r RunningOrder) any { return r.ID }).
				ToList(ctx)
			moving, movingError := db.Source[Order]().
				Select(func(o Order) RunningOrder {
					return RunningOrder{ID: o.ID, Running: linq.Over().OrderBy(o.ID).Rows(linq.Preceding(1), linq.CurrentRow).Sum(o.Total)}
				}).
				OrderBy(func(r RunningOrder) any { return r.ID }).
				ToList(ctx)

			// assert
			if runningError != nil || movingError != nil {
				t.Fatal(runningError, movingError)
			}

			totals := func(rows []RunningOrder) []int {
				result := make([]int, len(rows))
				for index, row := range rows {
					result[index] = row.Running
				}

				return result
			}

			if !slices.Equal(totals(running), []int{50, 120, 10}) || !slices.Equal(totals(moving), []int{50, 120, 80}) {
				t.Errorf("got %v and %v, want 50, 120, 10 and 50, 120, 80", totals(running), totals(moving))
			}
		})
	}
}

func TestLagAndLeadGiveNilAtTheEdge(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			rows, err := db.Source[Order]().
				Select(func(o Order) PreviousOrder {
					return PreviousOrder{
						ID:       o.ID,
						Previous: linq.Over().PartitionBy(o.UserID).OrderBy(o.ID).Lag(o.Total, 1),
						Next:     linq.Over().PartitionBy(o.UserID).OrderBy(o.ID).Lead(o.Total, 1),
					}
				}).
				OrderBy(func(r PreviousOrder) any { return r.ID }).
				ToList(ctx)

			// assert
			if err != nil || len(rows) != 3 {
				t.Fatal(err, rows)
			}

			if rows[0].Previous != nil || rows[0].Next == nil || *rows[0].Next != 70 || rows[1].Previous == nil || *rows[1].Previous != 50 || rows[1].Next != nil || rows[2].Previous != nil || rows[2].Next != nil {
				t.Errorf("got %+v", rows)
			}
		})
	}
}

func TestAggregatesAndValuesOverAPartition(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			rows, err := db.Source[Order]().
				Select(func(o Order) OrderStatistics {
					return OrderStatistics{
						ID:      o.ID,
						Count:   linq.Over().PartitionBy(o.UserID).Count(),
						Average: linq.Over().PartitionBy(o.UserID).Avg(o.Total),
						Lowest:  linq.Over().PartitionBy(o.UserID).Min(o.Total),
						Highest: linq.Over().PartitionBy(o.UserID).Max(o.Total),
						First:   linq.Over().PartitionBy(o.UserID).OrderBy(o.Total).Rows(linq.UnboundedPreceding, linq.UnboundedFollowing).FirstValue(o.ID),
						Last:    linq.Over().PartitionBy(o.UserID).OrderBy(o.Total).Rows(linq.UnboundedPreceding, linq.UnboundedFollowing).LastValue(o.ID),
					}
				}).
				OrderBy(func(r OrderStatistics) any { return r.ID }).
				ToList(ctx)

			// assert
			want := []OrderStatistics{
				{ID: 1, Count: 2, Average: 60, Lowest: 50, Highest: 70, First: 1, Last: 2},
				{ID: 2, Count: 2, Average: 60, Lowest: 50, Highest: 70, First: 1, Last: 2},
				{ID: 3, Count: 1, Average: 10, Lowest: 10, Highest: 10, First: 3, Last: 3},
			}
			if err != nil || !slices.Equal(rows, want) {
				t.Errorf("got %+v and %v, want %+v", rows, err, want)
			}
		})
	}
}

func TestRankingFunctions(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			rows, err := db.Source[Order]().
				Select(func(o Order) OrderPosition {
					return OrderPosition{
						ID:         o.ID,
						Rank:       linq.Over().OrderByDescending(o.Total).Rank(),
						DenseRank:  linq.Over().OrderByDescending(o.Total).DenseRank(),
						Bucket:     linq.Over().OrderByDescending(o.Total).Ntile(2),
						Percentile: linq.Over().OrderByDescending(o.Total).PercentRank(),
					}
				}).
				OrderBy(func(r OrderPosition) any { return r.ID }).
				ToList(ctx)

			// assert
			want := []OrderPosition{{ID: 1, Rank: 2, DenseRank: 2, Bucket: 1, Percentile: 0.5}, {ID: 2, Rank: 1, DenseRank: 1, Bucket: 1, Percentile: 0}, {ID: 3, Rank: 3, DenseRank: 3, Bucket: 2, Percentile: 1}}
			if err != nil || !slices.Equal(rows, want) {
				t.Errorf("got %+v and %v, want %+v", rows, err, want)
			}
		})
	}
}

func TestAWindowWritesOverWithItsPartitionOrderAndFrame(t *testing.T) {
	for _, fixture := range fixtures {
		quote := fixture.dialect.QuoteIdentifier

		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			db := fixture.withoutConnection()

			// act
			statement, arguments, err := db.Source[Order]().
				Select(func(o Order) RunningOrder {
					return RunningOrder{ID: o.ID, Running: linq.Over().PartitionBy(o.UserID).OrderByDescending(o.Total).Rows(linq.Preceding(2), linq.CurrentRow).Sum(o.Total)}
				}).
				ToSQL()

			// assert
			if err != nil {
				t.Fatal(err)
			}

			want := "SELECT " + quote("t0") + "." + quote("id") + ", SUM(" + quote("t0") + "." + quote("total") + ") OVER (PARTITION BY " + quote("t0") + "." + quote("user_id") +
				" ORDER BY " + quote("t0") + "." + quote("total") + " DESC ROWS BETWEEN 2 PRECEDING AND CURRENT ROW) FROM " + quote("orders") + " AS " + quote("t0")
			if statement != want || len(arguments) != 0 {
				t.Errorf("got:  %s %v\nwant: %s", statement, arguments, want)
			}
		})
	}
}

func TestAWindowIsRefusedInAWhere(t *testing.T) {
	db := fixtures[0].withoutConnection()

	_, _, err := db.Source[Order]().
		Where(func(o Order) bool { return linq.Over().OrderBy(o.Total).RowNumber() == 1 }).
		ToSQL()

	if err == nil || !strings.Contains(err.Error(), "window function") {
		t.Errorf("got %v, want an error that says a window function can't be in a Where", err)
	}
}

func countsOf(rows []RunningOrder) []int {
	result := make([]int, len(rows))
	for index, row := range rows {
		result[index] = row.Running
	}

	return result
}

func TestARangeFrameReadsTheRowsWithinTheValueOfTheOrder(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			within, withinErr := db.Source[Order]().
				Select(func(o Order) RunningOrder {
					return RunningOrder{ID: o.ID, Running: linq.Over().OrderBy(o.Total).Range(linq.Preceding(20), linq.CurrentRow).Sum(o.Total)}
				}).
				OrderBy(func(r RunningOrder) any { return r.ID }).
				ToList(ctx)
			peers, peersErr := db.Source[Order]().
				Select(func(o Order) RunningOrder {
					return RunningOrder{ID: o.ID, Running: linq.Over().OrderBy(o.UserID).Range(linq.UnboundedPreceding, linq.CurrentRow).Count()}
				}).
				OrderBy(func(r RunningOrder) any { return r.ID }).
				ToList(ctx)

			// assert
			if withinErr != nil || peersErr != nil {
				t.Fatal(withinErr, peersErr)
			}

			if !slices.Equal(countsOf(within), []int{50, 120, 10}) || !slices.Equal(countsOf(peers), []int{2, 2, 3}) {
				t.Errorf("got %v and %v, want 50, 120, 10 and 2, 2, 3, where equal keys are peers", countsOf(within), countsOf(peers))
			}
		})
	}
}

func TestAGroupsFrameReadsWholeGroupsOfEqualKeys(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			groups, err := db.Source[Order]().
				Select(func(o Order) RunningOrder {
					return RunningOrder{ID: o.ID, Running: linq.Over().OrderBy(o.UserID).Groups(linq.Preceding(1), linq.CurrentRow).Count()}
				}).
				OrderBy(func(r RunningOrder) any { return r.ID }).
				ToList(ctx)

			// assert
			if fixture.name == "mysql" {
				if err == nil || !strings.Contains(err.Error(), "GROUPS") {
					t.Errorf("got %v, want an error that says MySQL has no GROUPS frame", err)
				}

				return
			}

			if err != nil || !slices.Equal(countsOf(groups), []int{2, 2, 3}) {
				t.Errorf("got %v (%v), want 2, 2, 3", countsOf(groups), err)
			}
		})
	}
}
