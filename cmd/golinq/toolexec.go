package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/The127/golinq/internal/precompile"

	"github.com/urfave/cli/v3"
)

// collectsCoverage tells whether the flags of go ask for coverage.
func collectsCoverage(goArguments []string) bool {
	for _, argument := range goArguments {
		if strings.HasPrefix(argument, "-cover") {
			return true
		}
	}

	return false
}

// coverToolexecFlag returns the -toolexec flag that makes the cover tool read the
// precompiled copies. The go command gives the cover tool the original paths and
// ignores -overlay there, so the instrumented code would have no translated lambdas.
func coverToolexecFlag(overlayPath string) (string, error) {
	executablePath, err := os.Executable()
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("-toolexec='%s' toolexec '%s'", executablePath, overlayPath), nil
}

// toolexecCommand is what the go command runs in place of each of its tools,
// when golinq passes -toolexec. It isn't for people to run.
func toolexecCommand() *cli.Command {
	return &cli.Command{
		Name:            "toolexec",
		Hidden:          true,
		SkipFlagParsing: true,
		Action: func(ctx context.Context, command *cli.Command) error {
			arguments := command.Args().Slice()
			if len(arguments) < 2 {
				return errors.New("toolexec needs the overlay and the tool")
			}

			return runTool(ctx, arguments[0], arguments[1], arguments[2:])
		},
	}
}

// runTool runs the tool, and gives the cover tool the copies in place of the original files.
func runTool(ctx context.Context, overlayPath, tool string, toolArguments []string) error {
	if strings.TrimSuffix(filepath.Base(tool), ".exe") == "cover" {
		if slices.Equal(toolArguments, []string{"-V=full"}) {
			return printMarkedVersion(ctx, tool)
		}

		replacements, err := precompile.Replacements(overlayPath)
		if err != nil {
			return err
		}

		toolArguments = replaceFiles(toolArguments, replacements)
	}

	command := exec.CommandContext(ctx, tool, toolArguments...) //nolint:gosec // the go command names the tool
	command.Stdin, command.Stdout, command.Stderr = os.Stdin, os.Stdout, os.Stderr

	if err := command.Run(); err != nil {
		var exitError *exec.ExitError
		if errors.As(err, &exitError) {
			return cli.Exit("", exitError.ExitCode())
		}

		return err
	}

	return nil
}

func replaceFiles(toolArguments []string, replacements map[string]string) []string {
	replaced := make([]string, len(toolArguments))
	for index, argument := range toolArguments {
		replaced[index] = argument
		if copyPath, found := replacements[argument]; found {
			replaced[index] = copyPath
		}
	}

	return replaced
}

// printMarkedVersion prints the version of the cover tool with the id of this
// golinq. The go command caches what the cover tool writes by the version of the
// tool and the original files. Without the id, a golinq that doesn't swap the
// files, or an older one, leaves entries that a newer one would take.
func printMarkedVersion(ctx context.Context, tool string) error {
	version, err := exec.CommandContext(ctx, tool, "-V=full").Output() //nolint:gosec // the go command names the tool
	if err != nil {
		return err
	}

	executableID, err := executableID()
	if err != nil {
		return err
	}

	_, err = os.Stdout.WriteString(markedVersion(string(version), executableID))

	return err
}

func executableID() (string, error) {
	executablePath, err := os.Executable()
	if err != nil {
		return "", err
	}

	content, err := os.ReadFile(executablePath) //nolint:gosec // it is this program
	if err != nil {
		return "", err
	}

	sum := sha256.Sum256(content)

	return hex.EncodeToString(sum[:8]), nil
}

// markedVersion adds the id to the version of a release toolchain, which the go
// command takes whole as the id of the tool. A development toolchain ends in a
// build id that the go command parses, so its version stays as it is.
func markedVersion(version, id string) string {
	if bytes.Contains([]byte(version), []byte("devel")) {
		return version
	}

	return strings.TrimSuffix(version, "\n") + " golinq=" + id + "\n"
}
