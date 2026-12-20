package main

import (
	"os"
	"testing"
)

// TestMain lets the test binary stand in for the golinq command, because the
// go command runs golinq as its -toolexec program.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "toolexec" {
		main()

		return
	}

	os.Exit(m.Run())
}
