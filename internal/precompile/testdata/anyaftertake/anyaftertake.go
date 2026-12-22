package anyaftertake

import "github.com/The127/golinq/linq"

type User struct{ ID int }

func ConditionAfterTake(db *linq.DB, q linq.Query[User]) linq.Query[User] {
	return q.Where(func(u User) bool {
		return db.Source[User]().OrderBy(func(x User) any { return x.ID }).Take(2).Any(func(x User) bool { return x.ID > 1 })
	})
}
