package unsupported

import "github.com/The127/golinq/linq"

type User struct{ Name string }

func Length(q linq.Query[User]) linq.Query[User] {
	return q.Where(func(u User) bool { return len(u.Name) > 3 })
}
