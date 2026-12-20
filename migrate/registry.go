package migrate

import (
	"fmt"
	"slices"
	"strings"
	"sync"
)

// Migration is one change of the schema. ID starts with the time it was
// created, like 20261220101500_init, so migrations sort in the order they
// were made.
type Migration struct {
	ID   string
	Up   func(*Builder)
	Down func(*Builder)
}

var (
	registryMutex sync.Mutex
	registered    []Migration
)

// Register adds a migration. The files that golinq writes call it from init,
// so importing their package is enough.
func Register(migration Migration) {
	registryMutex.Lock()
	defer registryMutex.Unlock()

	if slices.ContainsFunc(registered, func(other Migration) bool { return other.ID == migration.ID }) {
		panic(fmt.Sprintf("migrate: the migration %s is registered twice", migration.ID))
	}

	registered = append(registered, migration)
}

// Registered returns the registered migrations in the order of their IDs.
func Registered() []Migration {
	registryMutex.Lock()
	defer registryMutex.Unlock()

	migrations := slices.Clone(registered)
	slices.SortFunc(migrations, func(a, b Migration) int { return strings.Compare(a.ID, b.ID) })

	return migrations
}
