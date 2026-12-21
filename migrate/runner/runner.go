// Package runner is what the golinq command runs inside your module. The
// command writes a small main package that calls Main, because only a program
// that is built with your code can read your model and your migrations.
package runner

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/The127/golinq/dialect/sqlite"
	"github.com/The127/golinq/linq"
	"github.com/The127/golinq/migrate"
)

// Main runs one command and returns the exit code of the program. The
// commands are:
//
//	snapshot                      print the schema of the model as JSON
//	list                          print the migrations and whether they are applied
//	update [-target migration]    apply or revert migrations
//
// configure registers the entities and applies the configurations. It is nil
// in a program that doesn't read the model.
//
// The program passes the databases that it can reach, and not all of them: a
// dialect package needs the driver module of its database, and the module of
// the user would need every driver in its go.mod otherwise.
func Main(configure func(*linq.DB) error, providers ...Provider) int {
	return run(os.Args[1:], configure, providers, os.Stdout, os.Stderr)
}

// Provider is a database that the runner can migrate.
type Provider struct {
	// Name is what --provider says, like postgres.
	Name string
	// Dialect writes the SQL of the database.
	Dialect interface {
		linq.Dialect
		migrate.Dialect
	}
	// Driver is the name that the database/sql driver registers, like pgx.
	Driver string
}

func run(arguments []string, configure func(*linq.DB) error, providers []Provider, stdout, stderr io.Writer) int {
	if len(arguments) == 0 {
		fmt.Fprintln(stderr, "golinq runner: a command is missing")
		return 2
	}

	flags := flag.NewFlagSet(arguments[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	// The command passes the connection string in the environment, because
	// the arguments of a process are visible to every user of the machine.
	providerName := flags.String("provider", os.Getenv("GOLINQ_PROVIDER"), "postgres, mysql or sqlite")
	connection := flags.String("connection", os.Getenv("GOLINQ_CONNECTION"), "the connection string")
	driver := flags.String("driver", "", "the name of the database/sql driver, if it isn't the usual one")

	target := flags.String("target", "", "the migration to end with")
	if err := flags.Parse(arguments[1:]); err != nil {
		return 2
	}

	var err error

	switch arguments[0] {
	case "snapshot":
		err = printSnapshot(configure, stdout)
	case "list", "update":
		err = withMigrator(providers, *providerName, *connection, *driver, func(ctx context.Context, migrator *migrate.Migrator) error {
			if arguments[0] == "list" {
				return printMigrations(ctx, migrator, stdout)
			}

			migrator.OnStep = func(direction, id string) {
				verb := map[string]string{"up": "Applying", "down": "Reverting"}[direction]
				fmt.Fprintf(stdout, "%s %s\n", verb, id)
			}

			return migrator.Update(ctx, *target)
		})
	default:
		err = fmt.Errorf("the command %q is not known", arguments[0])
	}

	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}

	return 0
}

func printSnapshot(configure func(*linq.DB) error, stdout io.Writer) error {
	if configure == nil {
		return errors.New("there is no model. Write a function ConfigureModel(db *linq.DB) error")
	}

	// The schema of the model doesn't depend on the database. The dialect of SQLite is the one that
	// needs no driver module, so the program can be built in a module that has no driver at all.
	db := linq.Open(nil, sqlite.Dialect{})
	if err := configure(db); err != nil {
		return err
	}

	snapshot, err := db.Snapshot()
	if err != nil {
		return err
	}

	encoded, err := snapshot.Marshal()
	if err != nil {
		return err
	}

	_, err = stdout.Write(encoded)

	return err
}

func withMigrator(providers []Provider, providerName, connection, driver string, use func(context.Context, *migrate.Migrator) error) error {
	index := slices.IndexFunc(providers, func(candidate Provider) bool { return candidate.Name == providerName })
	if index < 0 {
		return fmt.Errorf("the provider %q is not known, use postgres, mysql or sqlite", providerName)
	}

	chosen := providers[index]

	if connection == "" {
		return errors.New("the connection string is missing")
	}

	if driver == "" {
		driver = chosen.Driver
	}

	conn, err := sql.Open(driver, connection)
	if err != nil {
		return err
	}
	defer conn.Close()

	return use(context.Background(), migrate.NewMigrator(conn, chosen.Dialect, migrate.Registered()))
}

func printMigrations(ctx context.Context, migrator *migrate.Migrator, stdout io.Writer) error {
	applied, err := migrator.Applied(ctx)
	if err != nil {
		return err
	}

	pending, err := migrator.Pending(ctx)
	if err != nil {
		return err
	}

	for _, id := range applied {
		fmt.Fprintf(stdout, "applied  %s\n", id)
	}

	for _, migration := range pending {
		fmt.Fprintf(stdout, "pending  %s\n", migration.ID)
	}

	return nil
}
