package badorder

import "github.com/The127/golinq/linq"

type User struct{ ID int }

func OrderWithoutFirstValue(db *linq.DB, q linq.Query[User]) linq.Query[User] {
	return q.Where(func(u User) bool {
		return db.Source[User]().OrderBy(func(x User) any { return x.ID }).Count() > 1
	})
}
