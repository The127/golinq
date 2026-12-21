package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"

	"github.com/The127/golinq/internal/precompile"

	"github.com/urfave/cli/v3"
)

// goCommand is `golinq <name> [go flags] [packages]`. It runs `go <name>` on
// the precompiled sources, and every argument after the name belongs to go.
func goCommand(name string) *cli.Command {
	return &cli.Command{
		Name:            name,
		Usage:           "precompile, then run go " + name,
		ArgsUsage:       "[go flags] [packages]",
		SkipFlagParsing: true,
		Action: func(ctx context.Context, command *cli.Command) error {
			return runGo(ctx, name, command.Args().Slice(), command.Root().Writer, command.Root().ErrWriter)
		},
	}
}

func runGo(ctx context.Context, goCommand string, goArguments []string, stdout, stderr io.Writer) error {
	workDirectory, err := os.MkdirTemp("", "golinq-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(workDirectory)

	overlayPath, err := precompile.Overlay(".", workDirectory)
	if err != nil {
		return err
	}

	return runGoWithOverlay(ctx, overlayPath, goCommand, goArguments, stdout, stderr)
}

// runGoWithOverlay runs go with the precompiled sources, and returns the exit code of go as an error.
func runGoWithOverlay(ctx context.Context, overlayPath, goCommand string, goArguments []string, stdout, stderr io.Writer) error {
	goFlags := []string{goCommand, "-overlay=" + overlayPath}
	if collectsCoverage(goArguments) {
		toolexec, err := coverToolexecFlag(overlayPath)
		if err != nil {
			return err
		}

		goFlags = append(goFlags, toolexec)
	}

	command := exec.CommandContext(ctx, "go", append(goFlags, goArguments...)...) //nolint:gosec // golinq runs the go tool with the flags the user gave it

	command.Stdin, command.Stdout, command.Stderr = os.Stdin, stdout, stderr
	if err := command.Run(); err != nil {
		var exitError *exec.ExitError
		if errors.As(err, &exitError) {
			return cli.Exit("", exitError.ExitCode())
		}

		return err
	}

	return nil
}
