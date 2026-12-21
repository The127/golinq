package notliteral

import "github.com/The127/golinq/linq"

type User struct{ Age int }

func Named(q linq.Query[User]) linq.Query[User] {
	adult := func(u User) bool { return u.Age > 18 }
	return q.Where(adult)
}
