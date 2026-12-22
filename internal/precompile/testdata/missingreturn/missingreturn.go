package missingreturn

import "github.com/The127/golinq/linq"

type User struct{ Age int }

func NoFinalReturn(q linq.Query[User]) linq.Query[int] {
	return linq.Query[User](q).Select(func(u User) int {
		if u.Age > 3 {
			return 1
		}

		u.Age = 4

		return 2
	})
}
