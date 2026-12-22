package unsupported

import (
	"strings"

	"github.com/The127/golinq/linq"
)

type User struct{ Name string }

func Replaced(q linq.Query[User]) linq.Query[User] {
	return q.Where(func(u User) bool { return strings.Replace(u.Name, "a", "b", -1) == "b" })
}
