// Command golinq precompiles the lambdas of the current module and runs the
// go command on the result. It also manages migrations.
//
//	golinq build|test|run|vet [go flags] [packages]
//	golinq migrations add|remove|list
//	golinq database update
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/urfave/cli/v3"
)

func main() {
	os.Exit(execute(context.Background(), os.Args, os.Stdout, os.Stderr))
}

// execute runs the command and returns the exit code.
func execute(ctx context.Context, arguments []string, stdout, stderr io.Writer) int {
	err := newApp(stdout, stderr).Run(ctx, arguments)
	if err == nil {
		return 0
	}

	var exit cli.ExitCoder
	if errors.As(err, &exit) {
		if message := exit.Error(); message != "" {
			fmt.Fprintln(stderr, message)
		}

		return exit.ExitCode()
	}

	fmt.Fprintln(stderr, err)

	return 1
}

func newApp(stdout, stderr io.Writer) *cli.Command {
	commands := []*cli.Command{migrationsCommand(), databaseCommand(), overlayCommand(), toolexecCommand()}
	for _, name := range []string{"build", "test", "run", "vet"} {
		commands = append(commands, goCommand(name))
	}

	return &cli.Command{
		Name:    "golinq",
		Version: buildVersion(),
		Usage:   "precompile typed lambdas to SQL and manage migrations",
		Description: "build, test, run and vet precompile the lambdas of the current module and then run the go command.\n" +
			"They pass every flag on to go, so write them like `golinq test -count=1 ./...`.",
		Commands:  commands,
		Writer:    stdout,
		ErrWriter: stderr,
		// The commands return exit codes, and main turns them into an exit.
		ExitErrHandler: func(context.Context, *cli.Command, error) {},
	}
}
