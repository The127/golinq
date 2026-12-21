package linq

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sync"
)

// transaction is what a DB of Transaction shares: the open transaction and the
// code to run once it commits.
type transaction struct {
	tx *sql.Tx
	// saving makes the SaveChanges of the transaction take turns, because a
	// savepoint can't be released while a later one is open.
	saving sync.Mutex
	// mu guards what follows.
	mu          sync.Mutex
	afterCommit []func()
	// reverts put the sessions back after a save that a rollback undid, oldest first.
	reverts    []func()
	savepoints int
}

// TransactionOption changes how Transaction starts the transaction.
type TransactionOption func(*sql.TxOptions)

// WithIsolation sets the isolation level of the transaction, like sql.LevelSerializable.
// The database has to know the level.
func WithIsolation(level sql.IsolationLevel) TransactionOption {
	return func(options *sql.TxOptions) { options.Isolation = level }
}

// ReadOnly makes the database refuse every write in the transaction.
func ReadOnly() TransactionOption {
	return func(options *sql.TxOptions) { options.ReadOnly = true }
}

// Transaction runs work in one database transaction. The DB it gets reads and
// writes inside that transaction, so every query, bulk operation and
// SaveChanges of its sessions belongs to it:
//
//	err := db.Transaction(ctx, func(ctx context.Context, tx *linq.DB) error {
//		session := tx.NewSession()
//		...
//		return session.SaveChanges(ctx)
//	})
//
// If work returns nil, the transaction commits. If it returns an error or panics,
// the transaction rolls back, and Transaction returns the error.
//
// Each SaveChanges inside a transaction runs in a savepoint, so one that fails
// leaves the transaction usable and its earlier writes in place. The
// SavedInterceptors of a SaveChanges run inside the transaction, and the
// CommittedInterceptors run after it commits. Calling Transaction on the DB of a
// transaction starts a nested one, which is a savepoint.
//
// A session that saved in a part that rolls back goes back to what it had
// before that SaveChanges: the rows it inserted are added again, with the keys
// the database gave them taken away, and the changes it wrote are pending again.
//
// Sessions of one transaction can save from several goroutines, one SaveChanges
// at a time. Don't use the DB of a transaction after work returned, and don't run
// queries on it from several goroutines unless your driver allows it.
//
// The options set the isolation level and read only. A nested transaction takes none.
func (db *DB) Transaction(ctx context.Context, work func(ctx context.Context, tx *DB) error, options ...TransactionOption) error {
	if db.scope != nil {
		if len(options) > 0 {
			return errors.New("linq: a nested transaction uses the settings of the transaction it is in, so it takes no options")
		}

		return db.nestedTransaction(ctx, work)
	}

	var txOptions sql.TxOptions

	for _, option := range options {
		option(&txOptions)
	}

	tx, err := db.conn.BeginTx(ctx, &txOptions)
	if err != nil {
		return err
	}

	scope := &transaction{tx: tx}
	transactionDB := &DB{conn: db.conn, dialect: db.dialect, mapping: db.mapping, functions: db.functions, scope: scope, parent: db}
	finished := false

	// A panic leaves work without a result, and the transaction has to end.
	defer func() {
		if !finished {
			scope.revertFrom(0)

			_ = rollback(tx)
		}
	}()

	if err := work(ctx, transactionDB); err != nil {
		finished = true

		scope.revertFrom(0)

		return joinRollback(err, rollback(tx))
	}

	finished = true

	if err := tx.Commit(); err != nil {
		return db.TranslateError(err)
	}

	for _, callback := range scope.afterCommit {
		callback()
	}

	return nil
}

func (db *DB) nestedTransaction(ctx context.Context, work func(ctx context.Context, tx *DB) error) error {
	unit, err := db.begin(ctx, false)
	if err != nil {
		return err
	}

	finished := false

	defer func() {
		if !finished {
			_ = unit.rollback()
		}
	}()

	if err := work(ctx, db); err != nil {
		finished = true

		return joinRollback(err, unit.rollback())
	}

	finished = true

	return unit.commit()
}

func joinRollback(err, rollbackError error) error {
	if rollbackError == nil {
		return err
	}

	return errors.Join(err, rollbackError)
}

// unitOfWork is what SaveChanges writes in: a transaction of its own, or a
// savepoint of the transaction it runs in.
type unitOfWork struct {
	tx       *sql.Tx
	commit   func() error
	rollback func() error
}

// revertFrom puts the sessions back to before the saves that came after the first n, newest first.
func (scope *transaction) revertFrom(first int) {
	scope.mu.Lock()
	reverts := slices.Clone(scope.reverts[first:])
	scope.reverts = scope.reverts[:first]
	scope.mu.Unlock()

	for _, revert := range slices.Backward(reverts) {
		revert()
	}
}

// begin starts the transaction of a SaveChanges, or a savepoint if the DB is in a
// transaction. A SaveChanges takes turns with the others of the transaction, so it
// asks for serialized.
func (db *DB) begin(ctx context.Context, serialized bool) (unitOfWork, error) {
	if db.scope == nil {
		tx, err := db.conn.BeginTx(ctx, nil)
		if err != nil {
			return unitOfWork{}, err
		}

		return unitOfWork{
			tx:       tx,
			commit:   func() error { return db.TranslateError(tx.Commit()) },
			rollback: func() error { return rollback(tx) },
		}, nil
	}

	scope := db.scope

	if serialized {
		scope.saving.Lock()
	}

	release := func() {
		if serialized {
			scope.saving.Unlock()
		}
	}

	scope.mu.Lock()
	name := fmt.Sprintf("linq_savepoint_%d", scope.savepoints)
	scope.savepoints++
	callbacks, reverts := len(scope.afterCommit), len(scope.reverts)
	scope.mu.Unlock()

	if _, err := scope.tx.ExecContext(ctx, "SAVEPOINT "+name); err != nil {
		release()

		return unitOfWork{}, db.translate(err, "")
	}

	return unitOfWork{
		tx: scope.tx,
		commit: func() error {
			defer release()

			_, err := scope.tx.ExecContext(ctx, "RELEASE SAVEPOINT "+name)

			return db.translate(err, "")
		},
		rollback: func() error {
			defer release()

			// What the unit queued for after the commit didn't happen, and the sessions go back.
			scope.mu.Lock()
			scope.afterCommit = scope.afterCommit[:callbacks]
			scope.mu.Unlock()
			scope.revertFrom(reverts)

			if _, err := scope.tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT "+name); err != nil {
				return err
			}

			_, err := scope.tx.ExecContext(ctx, "RELEASE SAVEPOINT "+name)

			return err
		},
	}, nil
}

// afterCommit runs callback once what the DB writes is committed: now, or when its transaction commits.
func (db *DB) afterCommit(callback func()) {
	if db.scope == nil {
		callback()
		return
	}

	db.scope.mu.Lock()
	defer db.scope.mu.Unlock()

	db.scope.afterCommit = append(db.scope.afterCommit, callback)
}

// onRollback registers how to put a session back if the transaction rolls back what was saved. Outside a transaction there is nothing to do.
func (db *DB) onRollback(revert func()) {
	if db.scope == nil {
		return
	}

	db.scope.mu.Lock()
	defer db.scope.mu.Unlock()

	db.scope.reverts = append(db.scope.reverts, revert)
}
