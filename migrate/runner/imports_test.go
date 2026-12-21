package runner_test

import (
	"os/exec"
	"strings"
	"testing"
)

// A program that only reads the model must build in a module that has no database driver, so
// the runner must not import a dialect that needs one.
func TestTheRunnerNeedsNoDriverModule(t *testing.T) {
	// act
	output, err := exec.Command("go", "list", "-deps", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, output)
	}

	// assert
	for _, driver := range []string{"github.com/go-sql-driver/mysql", "github.com/jackc/pgx", "modernc.org/sqlite"} {
		if strings.Contains(string(output), driver+"\n") || strings.Contains(string(output), driver+"/") {
			t.Errorf("the runner needs %s, so every module that adds a migration needs it too", driver)
		}
	}
}
