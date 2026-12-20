package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOverlayWritesTheSourcesAndPrintsTheGoFlags(t *testing.T) {
	if testing.Short() {
		t.Skip("loads the packages of the module")
	}

	// arrange
	t.Chdir("../..")

	directory := filepath.Join(t.TempDir(), "overlay")

	// act
	code, stdout, stderr := runCommand(t, "overlay", directory)

	// assert
	if code != 0 {
		t.Fatalf("exit code %d: %s", code, stderr)
	}

	overlayPath, toolexecPath := filepath.Join(directory, "overlay.json"), filepath.Join(directory, "toolexec")
	if want := "-overlay=" + overlayPath + " -toolexec=" + toolexecPath; strings.TrimSpace(stdout) != want {
		t.Errorf("got %q, want %q", strings.TrimSpace(stdout), want)
	}

	if _, err := os.Stat(overlayPath); err != nil {
		t.Error(err)
	}

	script, err := os.ReadFile(toolexecPath)
	if err != nil || !strings.Contains(string(script), "toolexec '"+overlayPath+"'") {
		t.Errorf("got %q and %v, want a script that runs golinq toolexec with the overlay", script, err)
	}

	if info, _ := os.Stat(toolexecPath); info == nil || info.Mode()&0o100 == 0 {
		t.Error("the toolexec script is not executable")
	}
}

func TestOverlayNeedsADirectory(t *testing.T) {
	if code, _, _ := runCommand(t, "overlay"); code == 0 {
		t.Error("the exit code should not be 0")
	}
}
