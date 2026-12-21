package noimport

import "github.com/The127/golinq/internal/precompile/testdata/supported"

func Adults() any {
	return supported.Everyone().Where(func(u supported.User) bool { return u.Age > 18 })
}
