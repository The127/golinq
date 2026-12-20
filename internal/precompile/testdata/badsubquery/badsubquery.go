package badsubquery

import "golinq/linq"

type User struct{ ID int }

func Elsewhere(q linq.Query[User], other linq.Query[User]) linq.Query[User] {
	return q.Where(func(u User) bool { return other.Any() })
}
