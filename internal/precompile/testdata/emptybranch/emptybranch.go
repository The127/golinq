package emptybranch

import "github.com/The127/golinq/linq"

type User struct{ Age int }

func EmptyIfBody(q linq.Query[User]) linq.Query[int] {
	return linq.Query[User](q).Select(func(u User) int {
		if u.Age > 3 {
		}

		return 2
	})
}
