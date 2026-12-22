package ifstatement

import "github.com/The127/golinq/linq"

type User struct{ Age int }

func WithIf(q linq.Query[User]) linq.Query[User] {
	return q.Where(func(u User) bool {
		if u.Age > 3 {
			return true
		}

		return false
	})
}
