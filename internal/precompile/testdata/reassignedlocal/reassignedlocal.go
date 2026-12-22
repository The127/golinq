package reassignedlocal

import "github.com/The127/golinq/linq"

type User struct{ Age int }

func Reassigned(q linq.Query[User]) linq.Query[User] {
	return q.Where(func(u User) bool {
		limit := 3
		limit = 4
		return u.Age > limit
	})
}
