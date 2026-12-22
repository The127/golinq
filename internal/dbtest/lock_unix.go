//go:build unix

package dbtest

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// lockNode makes the tests of every package that use the one rqlite node take turns, because
// the node has no schemas to keep them apart, and `go test ./...` runs packages at the same time.
func lockNode(t *testing.T) {
	t.Helper()

	file, err := os.OpenFile(filepath.Join(os.TempDir(), "golinq-rqlite.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil { //nolint:gosec // a file descriptor fits in an int
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN) //nolint:gosec // a file descriptor fits in an int
		_ = file.Close()
	})
}
