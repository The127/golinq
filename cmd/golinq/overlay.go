package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/The127/golinq/internal/precompile"

	"github.com/urfave/cli/v3"
)

// overlayCommand is for tools that run the go command themselves, like a
// mutation tester. They can't run through golinq, so they take its flags.
func overlayCommand() *cli.Command {
	return &cli.Command{
		Name:      "overlay",
		Usage:     "write the precompiled sources to a directory and print the go flags that use them",
		ArgsUsage: "<directory>",
		Description: "The flags go in GOFLAGS, for a tool that runs the go command itself:\n" +
			"  GOFLAGS=\"$(golinq overlay /tmp/golinq-overlay)\" the-tool",
		Action: writeOverlay,
	}
}

func writeOverlay(_ context.Context, command *cli.Command) error {
	if command.Args().First() == "" {
		return errors.New("name the directory for the precompiled sources, like `golinq overlay /tmp/golinq-overlay`")
	}

	directory, err := filepath.Abs(command.Args().First())
	if err != nil {
		return err
	}

	if err := os.MkdirAll(directory, 0o755); err != nil {
		return err
	}

	overlayPath, err := precompile.Overlay(".", directory)
	if err != nil {
		return err
	}

	executablePath, err := os.Executable()
	if err != nil {
		return err
	}

	// A script, because GOFLAGS can't hold a value with spaces, and -toolexec needs the command and its arguments.
	toolexecPath := filepath.Join(directory, "toolexec")
	script := fmt.Sprintf("#!/bin/sh\nexec '%s' toolexec '%s' \"$@\"\n", executablePath, overlayPath)

	if err := os.WriteFile(toolexecPath, []byte(script), 0o755); err != nil { //nolint:gosec // the go command has to run it
		return err
	}

	_, err = fmt.Fprintf(command.Root().Writer, "-overlay=%s -toolexec=%s\n", overlayPath, toolexecPath)

	return err
}
