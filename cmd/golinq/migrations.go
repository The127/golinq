package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/The127/golinq/migrate"

	"github.com/urfave/cli/v3"
)

// now is the clock that names new migrations. Tests replace it.
var now = time.Now

const (
	snapshotSuffix = ".snapshot.json"
	defaultDir     = "migrations"
)

var (
	dirFlag = &cli.StringFlag{
		Name:  "dir",
		Value: defaultDir,
		Usage: "the directory of the migrations, relative to the root of the module",
	}
	modelFlag = &cli.StringFlag{
		Name:  "model",
		Usage: "the package with `ConfigureModel`, if there is more than one or it should not be searched for",
	}
	providerFlag = &cli.StringFlag{
		Name:    "provider",
		Usage:   "the database: postgres or mysql",
		Sources: cli.EnvVars("GOLINQ_PROVIDER"),
	}
	connectionFlag = &cli.StringFlag{
		Name:    "connection",
		Usage:   "the connection string of the database",
		Sources: cli.EnvVars("GOLINQ_CONNECTION"),
	}
	driverImportFlag = &cli.StringFlag{
		Name:  "driver-import",
		Usage: "the package of the database/sql driver, if it is not pgx for postgres or go-sql-driver for mysql",
	}
	driverNameFlag = &cli.StringFlag{
		Name:  "driver",
		Usage: "the name the driver registers, if it is not pgx for postgres or mysql for mysql",
	}
)

func migrationsCommand() *cli.Command {
	return &cli.Command{
		Name:  "migrations",
		Usage: "create and inspect migrations",
		Commands: []*cli.Command{
			{
				Name:      "add",
				Usage:     "write a migration for the changes of the model since the last one",
				ArgsUsage: "<name>",
				Flags:     []cli.Flag{dirFlag, modelFlag},
				Action:    addMigration,
			},
			{
				Name:   "remove",
				Usage:  "delete the last migration. Revert it first with `database update` if a database has it",
				Flags:  []cli.Flag{dirFlag},
				Action: removeMigration,
			},
			{
				Name:   "list",
				Usage:  "list the migrations, and with a connection whether they are applied",
				Flags:  []cli.Flag{dirFlag, providerFlag, connectionFlag, driverImportFlag, driverNameFlag},
				Action: listMigrations,
			},
		},
	}
}

func databaseCommand() *cli.Command {
	return &cli.Command{
		Name:  "database",
		Usage: "change a database",
		Commands: []*cli.Command{
			{
				Name:      "update",
				Usage:     "apply the migrations, or revert to an earlier one",
				ArgsUsage: "[migration|0]",
				Description: "Without an argument it applies every migration that is missing. With the ID or the name of a\n" +
					"migration it goes to that one, and reverts the ones after it if the database is ahead.\n" +
					"The argument 0 reverts every migration.",
				Flags:  []cli.Flag{dirFlag, providerFlag, connectionFlag, driverImportFlag, driverNameFlag},
				Action: updateDatabase,
			},
		},
	}
}

var nameCharacters = regexp.MustCompile(`[^a-z0-9]+`)

// migrationName turns "Add Books" into add_books.
func migrationName(raw string) string {
	return strings.Trim(nameCharacters.ReplaceAllString(strings.ToLower(raw), "_"), "_")
}

func addMigration(ctx context.Context, command *cli.Command) error {
	name := migrationName(command.Args().First())
	if name == "" {
		return errors.New("name the migration, like `golinq migrations add create_books`")
	}

	p, err := findProject(ctx)
	if err != nil {
		return err
	}

	directory := p.directory(command.String("dir"))

	existing, err := migrationIDs(directory)
	if err != nil {
		return err
	}

	if slices.ContainsFunc(existing, func(id string) bool { return strings.HasSuffix(id, "_"+name) }) {
		return fmt.Errorf("a migration named %s exists already", name)
	}

	previous, err := lastSnapshot(directory, existing)
	if err != nil {
		return err
	}

	current, err := modelSnapshot(ctx, p, command.String("model"))
	if err != nil {
		return err
	}

	up, warnings, err := migrate.Diff(previous, current)
	if err != nil {
		return err
	}

	if len(up) == 0 {
		fmt.Fprintln(command.Root().Writer, "The model has not changed since the last migration, so there is nothing to add.")
		return nil
	}

	down, _, err := migrate.Diff(current, previous)
	if err != nil {
		return err
	}

	id := now().UTC().Format("20060102150405") + "_" + name

	source, err := migrate.GenerateFile(packageName(directory), id, up, down, warnings)
	if err != nil {
		return fmt.Errorf("writing the migration: %w", err)
	}

	encoded, err := current.Marshal()
	if err != nil {
		return err
	}

	if err := writeMigrationFiles(directory, id, source, encoded); err != nil {
		return err
	}

	for _, warning := range warnings {
		fmt.Fprintf(command.Root().ErrWriter, "warning: %s\n", warning)
	}

	fmt.Fprintf(command.Root().Writer, "Added %s\n", filepath.Join(directory, id+".go"))

	return nil
}

// modelSnapshot asks the program that golinq runs inside the module for the
// schema of the model.
func modelSnapshot(ctx context.Context, modelProject project, modelFlag string) (migrate.Snapshot, error) {
	model, err := modelProject.findModel(modelFlag)
	if err != nil {
		return migrate.Snapshot{}, err
	}

	var output bytes.Buffer
	if err := modelProject.run(ctx, tool{Model: model}, []string{"snapshot"}, nil, &output); err != nil {
		return migrate.Snapshot{}, err
	}

	snapshot, err := migrate.ParseSnapshot(output.Bytes())
	if err != nil {
		return migrate.Snapshot{}, fmt.Errorf("reading the model: %w", err)
	}

	return snapshot, nil
}

// writeMigrationFiles writes the Go file of a migration and the snapshot next to it.
func writeMigrationFiles(directory, id string, source, snapshot []byte) error {
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return err
	}

	for path, content := range map[string][]byte{
		filepath.Join(directory, id+".go"):          source,
		filepath.Join(directory, id+snapshotSuffix): snapshot,
	} {
		if err := os.WriteFile(path, content, 0o644); err != nil {
			return err
		}
	}

	return nil
}

func removeMigration(ctx context.Context, command *cli.Command) error {
	p, err := findProject(ctx)
	if err != nil {
		return err
	}

	directory := p.directory(command.String("dir"))

	ids, err := migrationIDs(directory)
	if err != nil {
		return err
	}

	if len(ids) == 0 {
		return errors.New("there is no migration to remove")
	}

	last := ids[len(ids)-1]
	for _, path := range []string{filepath.Join(directory, last+".go"), filepath.Join(directory, last+snapshotSuffix)} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}

	fmt.Fprintf(command.Root().Writer, "Removed %s\n", last)

	return nil
}

func listMigrations(ctx context.Context, command *cli.Command) error {
	p, err := findProject(ctx)
	if err != nil {
		return err
	}

	directory := p.directory(command.String("dir"))

	ids, err := migrationIDs(directory)
	if err != nil {
		return err
	}

	if command.String("connection") == "" {
		for _, id := range ids {
			fmt.Fprintln(command.Root().Writer, id)
		}

		return nil
	}

	return p.runMigrations(ctx, command, directory, "list", nil)
}

func updateDatabase(ctx context.Context, command *cli.Command) error {
	p, err := findProject(ctx)
	if err != nil {
		return err
	}

	directory := p.directory(command.String("dir"))

	var arguments []string
	if target := command.Args().First(); target != "" {
		arguments = []string{"-target", target}
	}

	return p.runMigrations(ctx, command, directory, "update", arguments)
}

// databases are the providers that --provider names. The dialect package is the only one that
// the program imports, so the module needs the driver of this database and not of the others.
var databases = map[string]struct{ dialectImport, driverImport, driver string }{
	"postgres": {"github.com/The127/golinq/dialect/postgres", "github.com/jackc/pgx/v5/stdlib", "pgx"},
	"mysql":    {"github.com/The127/golinq/dialect/mysql", "github.com/go-sql-driver/mysql", "mysql"},
	"sqlite":   {"github.com/The127/golinq/dialect/sqlite", "modernc.org/sqlite", "sqlite"},
}

// runMigrations runs the list or update command of the runner, with the
// migrations and the driver built in.
func (p project) runMigrations(ctx context.Context, command *cli.Command, directory, subcommand string, arguments []string) error {
	providerName, connection := command.String("provider"), command.String("connection")
	if providerName == "" || connection == "" {
		return errors.New("name the database with --provider and --connection, or with GOLINQ_PROVIDER and GOLINQ_CONNECTION")
	}

	database, known := databases[providerName]
	if !known {
		return fmt.Errorf("the provider %q is not known, use postgres, mysql or sqlite", providerName)
	}

	driverImport := command.String("driver-import")
	if driverImport == "" {
		driverImport = database.driverImport
	}

	program := tool{Blank: []string{driverImport}, Provider: &toolProvider{Name: providerName, Import: database.dialectImport, Driver: database.driver}}

	if ids, err := migrationIDs(directory); err != nil {
		return err
	} else if len(ids) > 0 {
		migrations, err := p.importPath(directory)
		if err != nil {
			return err
		}

		program.Blank = append(program.Blank, migrations)
	}

	environment := []string{"GOLINQ_PROVIDER=" + providerName, "GOLINQ_CONNECTION=" + connection}

	if driver := command.String("driver"); driver != "" {
		arguments = append(arguments, "-driver", driver)
	}

	return p.run(ctx, program, append([]string{subcommand}, arguments...), environment, command.Root().Writer)
}

// directory is where the migrations are. A relative path starts at the root of the module.
func (p project) directory(path string) string {
	if filepath.IsAbs(path) {
		return path
	}

	return filepath.Join(p.root, path)
}

// migrationIDs lists the migrations of a directory in the order they were made.
func migrationIDs(directory string) ([]string, error) {
	entries, err := os.ReadDir(directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	var ids []string

	for _, entry := range entries {
		if id, isSnapshot := strings.CutSuffix(entry.Name(), snapshotSuffix); isSnapshot {
			ids = append(ids, id)
		}
	}

	slices.Sort(ids)

	return ids, nil
}

// lastSnapshot is the schema that the migrations lead to, which is empty before the first one.
func lastSnapshot(directory string, ids []string) (migrate.Snapshot, error) {
	if len(ids) == 0 {
		return migrate.Snapshot{}, nil
	}

	encoded, err := os.ReadFile(filepath.Join(directory, ids[len(ids)-1]+snapshotSuffix)) //nolint:gosec // the path is in the user's own project
	if err != nil {
		return migrate.Snapshot{}, err
	}

	return migrate.ParseSnapshot(encoded)
}

var invalidPackageCharacters = regexp.MustCompile(`[^a-z0-9_]`)

// packageName is the package of the migrations: the one the directory already
// has, or else its name.
func packageName(directory string) string {
	entries, _ := os.ReadDir(directory)
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}

		source, err := os.ReadFile(filepath.Join(directory, entry.Name())) //nolint:gosec // the path is in the user's own project
		if err != nil {
			continue
		}

		for _, line := range strings.Split(string(source), "\n") {
			if name, isPackage := strings.CutPrefix(line, "package "); isPackage {
				return strings.TrimSpace(name)
			}
		}
	}

	name := invalidPackageCharacters.ReplaceAllString(strings.ToLower(filepath.Base(directory)), "_")
	if name == "" || (name[0] >= '0' && name[0] <= '9') {
		name = "m" + name
	}

	return name
}
