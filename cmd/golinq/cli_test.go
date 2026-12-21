package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/The127/golinq/internal/dbtest"
)

// runCommand runs golinq in process and returns what it printed.
func runCommand(t *testing.T, arguments ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = execute(context.Background(), append([]string{"golinq"}, arguments...), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestGoCommandsPassTheirFlagsAndExitCodesOn(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}

	t.Run("a command that works", func(t *testing.T) {
		if code, _, stderr := runCommand(t, "vet", "."); code != 0 {
			t.Errorf("exit code %d: %s", code, stderr)
		}
	})

	t.Run("a flag of go", func(t *testing.T) {
		code, stdout, stderr := runCommand(t, "build", "-n", ".")
		if code != 0 || !strings.Contains(stdout+stderr, "compile") {
			t.Errorf("exit code %d, the -n flag should print the commands:\n%s%s", code, stdout, stderr)
		}
	})

	t.Run("a command that fails", func(t *testing.T) {
		if code, _, _ := runCommand(t, "build", "./does-not-exist"); code == 0 {
			t.Error("the exit code should not be 0")
		}
	})
}

func TestMigrationsAddNeedsAName(t *testing.T) {
	code, _, stderr := runCommand(t, "migrations", "add")

	if code == 0 || !strings.Contains(stderr, "name the migration") {
		t.Errorf("got %d, %s", code, stderr)
	}
}

func TestMigrationName(t *testing.T) {
	for raw, want := range map[string]string{"Add Phone": "add_phone", "create-shop": "create_shop", "  x  ": "x", "!!": ""} {
		if got := migrationName(raw); got != want {
			t.Errorf("%q: got %q, want %q", raw, got, want)
		}
	}
}

// The model of example/shop has two migrations. They are what the command wrote.
const shopMigrations = "../../example/shop/migrations"

func TestMigrationsAddFindsNothingToDoForAModelThatMatches(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	before := listDirectory(t, shopMigrations)

	code, stdout, stderr := runCommand(t, "migrations", "add", "nothing", "--dir", "example/shop/migrations")

	if code != 0 || !strings.Contains(stdout, "nothing to add") {
		t.Fatalf("exit code %d: %s%s", code, stdout, stderr)
	}
	if after := listDirectory(t, shopMigrations); strings.Join(after, ",") != strings.Join(before, ",") {
		t.Errorf("the files changed from %v to %v", before, after)
	}
}

// Writing the migrations again from nothing must lead to the schema that the committed ones lead to.
func TestMigrationsAddWritesTheSnapshotOfTheModel(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	directory := t.TempDir()

	code, stdout, stderr := runCommand(t, "migrations", "add", "all", "--dir", directory, "--model", "github.com/The127/golinq/example/shop")

	if code != 0 {
		t.Fatalf("exit code %d: %s%s", code, stdout, stderr)
	}
	written := snapshotsIn(t, directory)
	committed := snapshotsIn(t, shopMigrations)
	if len(written) != 1 || written[0] != committed[len(committed)-1] {
		t.Errorf("the snapshot of the model differs from the last committed one:\n%s\n---\n%s", strings.Join(written, ""), committed[len(committed)-1])
	}
}

func listDirectory(t *testing.T, directory string) []string {
	t.Helper()
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func snapshotsIn(t *testing.T, directory string) []string {
	t.Helper()
	var snapshots []string
	for _, name := range listDirectory(t, directory) {
		if strings.HasSuffix(name, snapshotSuffix) {
			content, err := os.ReadFile(filepath.Join(directory, name))
			if err != nil {
				t.Fatal(err)
			}
			snapshots = append(snapshots, string(content))
		}
	}
	return snapshots
}

func TestDatabaseUpdateAppliesAndRevertsTheMigrations(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	for _, provider := range dbtest.Providers {
		t.Run(provider, func(t *testing.T) {
			database := dbtest.Isolated(t, provider, "golinq_cli")
			conn := database.Open(t)
			update := func(arguments ...string) string {
				t.Helper()
				all := append([]string{"database", "update"}, arguments...)
				all = append(all, "--dir", "example/shop/migrations", "--provider", provider, "--connection", database.Connection)
				code, stdout, stderr := runCommand(t, all...)
				if code != 0 {
					t.Fatalf("exit code %d: %s%s", code, stdout, stderr)
				}
				return stdout
			}
			phoneExists := func() bool {
				_, err := conn.Exec("SELECT phone FROM customers WHERE id = 0")
				return err == nil
			}

			if out := update(); strings.Count(out, "Applying") != 2 {
				t.Errorf("both migrations should apply:\n%s", out)
			}
			if !phoneExists() {
				t.Error("the second migration should have added customers.phone")
			}
			if out := update(); strings.Contains(out, "Applying") {
				t.Errorf("a second update should do nothing:\n%s", out)
			}

			code, listing, stderr := runCommand(t, "migrations", "list", "--dir", "example/shop/migrations", "--provider", provider, "--connection", database.Connection)
			if code != 0 || strings.Count(listing, "applied ") != 2 || strings.Contains(listing, "pending") {
				t.Errorf("exit code %d, got:\n%s%s", code, listing, stderr)
			}

			if out := update("create_shop"); !strings.Contains(out, "Reverting") || phoneExists() {
				t.Errorf("going back to the first should revert the second:\n%s", out)
			}
			update("0")
			if _, err := conn.Exec("SELECT 1 FROM customers"); err == nil {
				t.Error("reverting everything should drop the tables")
			}
			update()
			if !phoneExists() {
				t.Error("applying again should bring the column back")
			}
		})
	}
}

func TestDatabaseUpdateNeedsADatabase(t *testing.T) {
	code, _, stderr := runCommand(t, "database", "update", "--dir", "example/shop/migrations")

	if code == 0 || !strings.Contains(stderr, "--provider and --connection") {
		t.Errorf("got %d, %s", code, stderr)
	}
}

func TestVersionFlagPrintsTheVersion(t *testing.T) {
	// act
	code, stdout, stderr := runCommand(t, "--version")

	// assert
	if code != 0 || !strings.Contains(stdout, "golinq version "+buildVersion()) {
		t.Errorf("got exit code %d, %q and %q", code, stdout, stderr)
	}
}

func TestBuildVersionPrefersTheOneOfTheReleaseBuild(t *testing.T) {
	// arrange
	previous := version
	t.Cleanup(func() { version = previous })

	version = "v1.2.3"

	// act and assert
	if got := buildVersion(); got != "v1.2.3" {
		t.Errorf("got %q, want v1.2.3", got)
	}

	version = ""

	if got := buildVersion(); got == "" {
		t.Error("a build without a release version still has a name")
	}
}
