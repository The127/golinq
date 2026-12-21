package linq

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// transaction is what a DB of Transaction shares: the open transaction and the
// code to run once it commits.
type transaction struct {
	tx          *sql.Tx
	afterCommit []func()
	savepoints  int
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
// A session that saved in a transaction that rolls back doesn't know about it.
// Make a new session after a rollback. Don't use the DB of a transaction from more
// than one goroutine, or after work returned.
func (db *DB) Transaction(ctx context.Context, work func(ctx context.Context, tx *DB) error) error {
	if db.scope != nil {
		return db.nestedTransaction(ctx, work)
	}

	tx, err := db.conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	scope := &transaction{tx: tx}
	transactionDB := &DB{conn: db.conn, dialect: db.dialect, mapping: db.mapping, functions: db.functions, scope: scope, parent: db}
	finished := false

	// A panic leaves work without a result, and the transaction has to end.
	defer func() {
		if !finished {
			_ = rollback(tx)
		}
	}()

	if err := work(ctx, transactionDB); err != nil {
		finished = true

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
	unit, err := db.begin(ctx)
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

// begin starts the transaction of a SaveChanges, or a savepoint if the DB is in a transaction.
func (db *DB) begin(ctx context.Context) (unitOfWork, error) {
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
	name := fmt.Sprintf("linq_savepoint_%d", scope.savepoints)
	scope.savepoints++
	callbacks := len(scope.afterCommit)

	if _, err := scope.tx.ExecContext(ctx, "SAVEPOINT "+name); err != nil {
		return unitOfWork{}, db.translate(err, "")
	}

	return unitOfWork{
		tx: scope.tx,
		commit: func() error {
			_, err := scope.tx.ExecContext(ctx, "RELEASE SAVEPOINT "+name)
			return db.translate(err, "")
		},
		rollback: func() error {
			// What the unit queued for after the commit didn't happen.
			scope.afterCommit = scope.afterCommit[:callbacks]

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

	db.scope.afterCommit = append(db.scope.afterCommit, callback)
}
