package main

import "testing"

func TestTestWithCoverRunsThePrecompiledSources(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}

	t.Chdir("../..")

	code, stdout, stderr := runCommand(t, "test", "-count=1", "-cover", "-run", "TestMappingToSQL", "./example")
	if code != 0 {
		t.Errorf("exit code %d:\n%s%s", code, stdout, stderr)
	}
}
