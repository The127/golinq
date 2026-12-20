package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// HistoryTable holds the IDs of the migrations that were applied.
const HistoryTable = "__golinq_migrations"

// Migrator applies and reverts migrations.
type Migrator struct {
	conn       *sql.DB
	dialect    Dialect
	migrations []Migration
	// OnStep is called before each migration runs, with "up" or "down".
	OnStep func(direction, id string)
}

// NewMigrator makes a Migrator for the given migrations, in the order of their IDs.
func NewMigrator(conn *sql.DB, dialect Dialect, migrations []Migration) *Migrator {
	sorted := slices.Clone(migrations)
	slices.SortFunc(sorted, func(a, b Migration) int { return strings.Compare(a.ID, b.ID) })

	return &Migrator{conn: conn, dialect: dialect, migrations: sorted}
}

// Applied returns the IDs of the applied migrations in the order they ran.
func (migrator *Migrator) Applied(ctx context.Context) ([]string, error) {
	if err := migrator.ensureHistory(ctx, migrator.conn); err != nil {
		return nil, err
	}

	return readHistory(ctx, migrator.conn, migrator.dialect)
}

// Pending returns the migrations that are not applied yet.
func (migrator *Migrator) Pending(ctx context.Context) ([]Migration, error) {
	applied, err := migrator.Applied(ctx)
	if err != nil {
		return nil, err
	}

	var pending []Migration

	for _, migration := range migrator.migrations {
		if !slices.Contains(applied, migration.ID) {
			pending = append(pending, migration)
		}
	}

	return pending, nil
}

// Update brings the database to the given migration. It applies the migrations
// up to it, or reverts the ones after it if it is already behind. An empty
// target means the latest migration, and "0" means none. A target is an ID, or
// the name after the time of an ID.
//
// Only one process migrates at a time. The others wait, and then find the
// work done.
func (migrator *Migrator) Update(ctx context.Context, target string) error {
	conn, err := migrator.conn.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	release, err := migrator.dialect.Lock(ctx, conn)
	if err != nil {
		return fmt.Errorf("migrate: waiting for the migration lock: %w", err)
	}

	defer func() { _ = release(context.WithoutCancel(ctx)) }()

	if err := migrator.ensureHistory(ctx, conn); err != nil {
		return err
	}

	applied, err := readHistory(ctx, conn, migrator.dialect)
	if err != nil {
		return err
	}

	if err := migrator.checkHistory(applied); err != nil {
		return err
	}

	last, err := migrator.resolve(target)
	if err != nil {
		return err
	}

	for index := len(applied); index <= last; index++ {
		if err := migrator.run(ctx, conn, "up", migrator.migrations[index]); err != nil {
			return err
		}
	}

	for index := len(applied) - 1; index > last; index-- {
		if err := migrator.run(ctx, conn, "down", migrator.migrations[index]); err != nil {
			return err
		}
	}

	return nil
}

// checkHistory makes sure that what ran is what this program knows, in the same order.
func (migrator *Migrator) checkHistory(applied []string) error {
	for index, id := range applied {
		if index >= len(migrator.migrations) || migrator.migrations[index].ID != id {
			if !slices.ContainsFunc(migrator.migrations, func(migration Migration) bool { return migration.ID == id }) {
				return fmt.Errorf("migrate: the database has applied %s, which this program doesn't know. Is it built from an older version?", id)
			}

			return fmt.Errorf("migrate: the migrations that ran don't match the migrations of this program at %s. A migration was added before one that ran", id)
		}
	}

	return nil
}

// resolve returns the index of the migration that the database should end with, or -1 for none.
func (migrator *Migrator) resolve(target string) (int, error) {
	switch target {
	case "":
		return len(migrator.migrations) - 1, nil
	case "0":
		return -1, nil
	}

	found := -1

	for index, migration := range migrator.migrations {
		_, name, _ := strings.Cut(migration.ID, "_")
		if migration.ID == target || name == target {
			if found >= 0 {
				return 0, fmt.Errorf("migrate: %q matches more than one migration, use the whole ID", target)
			}

			found = index
		}
	}

	if found < 0 {
		return 0, fmt.Errorf("migrate: there is no migration %q", target)
	}

	return found, nil
}

func (migrator *Migrator) run(ctx context.Context, conn *sql.Conn, direction string, migration Migration) error {
	var builder Builder

	switch direction {
	case "up":
		migration.Up(&builder)
	default:
		migration.Down(&builder)
	}

	statements, err := Statements(migrator.dialect, builder.Operations())
	if err != nil {
		return fmt.Errorf("migrate: %s %s: %w", direction, migration.ID, err)
	}

	if migrator.OnStep != nil {
		migrator.OnStep(direction, migration.ID)
	}

	var (
		executor interface {
			ExecContext(context.Context, string, ...any) (sql.Result, error)
		} = conn
		transaction *sql.Tx
	)
	if migrator.dialect.TransactionalDDL() {
		if transaction, err = conn.BeginTx(ctx, nil); err != nil {
			return err
		}

		executor = transaction
		defer transaction.Rollback()
	}

	for _, statement := range statements {
		if _, err := executor.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("migrate: %s %s failed on\n%s\n%w", direction, migration.ID, statement, err)
		}
	}

	history := migrator.dialect.QuoteIdentifier(HistoryTable)
	if direction == "up" {
		_, err = executor.ExecContext(ctx, "INSERT INTO "+history+" (id, applied_at) VALUES ("+
			migrator.dialect.Placeholder(1)+", "+migrator.dialect.Placeholder(2)+")", migration.ID, time.Now().UTC())
	} else {
		_, err = executor.ExecContext(ctx, "DELETE FROM "+history+" WHERE id = "+migrator.dialect.Placeholder(1), migration.ID)
	}

	if err != nil {
		return fmt.Errorf("migrate: recording %s %s: %w", direction, migration.ID, err)
	}

	if transaction != nil {
		return transaction.Commit()
	}

	return nil
}

type execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func (migrator *Migrator) ensureHistory(ctx context.Context, executor execer) error {
	statements, err := createTableStatement(migrator.dialect, &CreateTable{
		Name: HistoryTable,
		Columns: []Column{
			{Name: "id", Type: String, MaxLength: 255},
			{Name: "applied_at", Type: Time},
		},
		PrimaryKey: []string{"id"},
	}, true)
	if err != nil {
		return err
	}

	for _, statement := range statements {
		if _, err := executor.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("migrate: creating the history table: %w", err)
		}
	}

	return nil
}

type querier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func readHistory(ctx context.Context, conn querier, dialect Dialect) ([]string, error) {
	rows, err := conn.QueryContext(ctx, "SELECT id FROM "+dialect.QuoteIdentifier(HistoryTable)+" ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []string

	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}

		ids = append(ids, id)
	}

	return ids, errors.Join(rows.Err())
}
