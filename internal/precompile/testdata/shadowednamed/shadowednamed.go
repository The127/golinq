package shadowednamed

import "github.com/The127/golinq/linq"

type User struct{ Age int }

var limit = 18

func older(u User) bool { return u.Age > limit }

func Shadowed(q linq.Query[User]) linq.Query[User] {
	limit := 99

	_ = limit

	return q.Where(older)
}
