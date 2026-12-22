package example

import (
	"context"
	"testing"

	"github.com/The127/golinq/linq"
)

func TestALambdaCanDeclareLocalVariablesBeforeItsReturn(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)
			base := 9

			// act
			fromConstant, constantErr := db.Source[User]().Where(func(u User) bool { limit := 18; return u.Age >= limit }).CountRows(ctx)
			fromChain, chainErr := db.Source[User]().Where(func(u User) bool {
				twice := base * 2
				limit := twice + 2
				return u.Age >= limit
			}).CountRows(ctx)
			rowLocal, rowErr := db.Source[User]().
				OrderBy(func(u User) any { age := u.Age; return age % 7 }).
				ThenBy(func(u User) any { return u.ID }).
				Select(func(u User) UserSummary {
					years := u.Age + 1
					return UserSummary{Label: u.Name, Years: years}
				}).
				First(ctx)
			rowChain, rowChainErr := db.Source[User]().Where(func(u User) bool {
				doubled := u.Age * 2
				older := doubled > 50
				return older && u.Name != ""
			}).CountRows(ctx)
			inSubquery, subqueryErr := db.Source[User]().Where(func(u User) bool {
				return u.Orders.Any(func(o Order) bool { half := o.Total / 2; return half >= 30 })
			}).CountRows(ctx)

			// assert
			for _, failure := range []error{constantErr, chainErr, rowErr, rowChainErr, subqueryErr} {
				if failure != nil {
					t.Fatal(failure)
				}
			}

			if fromConstant != 3 || fromChain != 3 || rowLocal != (UserSummary{"Dee", 23}) || rowChain != 2 || inSubquery != 1 {
				t.Errorf("got %d, %d, %v, %d and %d, want 3, 3, Dee 23, 2 and 1", fromConstant, fromChain, rowLocal, rowChain, inSubquery)
			}
		})
	}
}

func TestAWindowCanBeKeptInALocalVariable(t *testing.T) {
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			// arrange
			ctx := context.Background()
			db := fixture.withDatabase(t)

			// act
			rows, err := db.Source[Order]().
				Select(func(o Order) RankedOrder {
					rank := linq.Over().PartitionBy(o.UserID).OrderByDescending(o.Total).RowNumber()
					return RankedOrder{ID: o.ID, UserID: o.UserID, Rank: rank}
				}).
				OrderBy(func(r RankedOrder) any { return r.ID }).
				ToList(ctx)

			// assert
			if err != nil || len(rows) != 3 || rows[0].Rank != 2 || rows[1].Rank != 1 || rows[2].Rank != 1 {
				t.Errorf("got %v (%v), want the ranks 2, 1 and 1", rows, err)
			}
		})
	}
}
