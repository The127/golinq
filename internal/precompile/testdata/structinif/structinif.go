package structinif

import "github.com/The127/golinq/linq"

type User struct{ Age int }
type Row struct{ Age int }

func StructResult(q linq.Query[User]) linq.Query[Row] {
	return q.Select(func(u User) Row {
		if u.Age > 3 {
			return Row{Age: 1}
		}

		return Row{Age: 2}
	})
}
