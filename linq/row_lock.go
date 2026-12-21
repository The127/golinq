package linq

import "errors"

// LockMode is how a query locks the rows that it reads.
type LockMode int

// The lock modes.
const (
	// LockForUpdate stops other transactions from changing or locking the rows until this one ends.
	LockForUpdate LockMode = iota + 1
	// LockForShare lets other transactions read and share-lock the rows, and stops them from changing them.
	LockForShare
)

// LockWait is what a query does with a row that another transaction locked already.
type LockWait int

// The ways to wait.
const (
	// LockWaitForever waits until the other transaction ends. It is the default.
	LockWaitForever LockWait = iota
	// LockNoWait fails right away with ErrLockTimeout.
	LockNoWait
	// LockSkipLocked leaves the row out of the result.
	LockSkipLocked
)

// LockDialect is a dialect with row locks, which SQLite doesn't have.
type LockDialect interface {
	// LockClause writes the clause at the end of a SELECT, with its leading space.
	LockClause(mode LockMode, wait LockWait) string
}

type rowLock struct {
	mode LockMode
	wait LockWait
}

// ForUpdate locks the rows that the query reads until the transaction ends, like SELECT ... FOR UPDATE.
// A lock only lasts as long as a transaction, so use it inside db.Transaction. Outside one, the
// database releases it when the query ends. The lock needs rows of a table, so it doesn't work with
// a set operation, and the database refuses it with Distinct, GroupBy and aggregates.
// CountRows, Exists and the aggregates leave it out.
func (q Query[T]) ForUpdate() Query[T] {
	q = q.over()
	q.lock = &rowLock{mode: LockForUpdate}

	return q
}

// ForShare locks the rows so that other transactions can read them and can't change them, like
// SELECT ... FOR SHARE. See ForUpdate.
func (q Query[T]) ForShare() Query[T] {
	q = q.over()
	q.lock = &rowLock{mode: LockForShare}

	return q
}

// NoWait makes a locked query fail with ErrLockTimeout if another transaction holds a row, and not wait for it.
// It goes after ForUpdate or ForShare.
func (q Query[T]) NoWait() Query[T] { return q.waiting(LockNoWait, "NoWait") }

// SkipLocked leaves out the rows that another transaction holds. A job queue uses it, so that several
// workers each take other rows. It goes after ForUpdate or ForShare.
func (q Query[T]) SkipLocked() Query[T] { return q.waiting(LockSkipLocked, "SkipLocked") }

func (q Query[T]) waiting(wait LockWait, method string) Query[T] {
	if q.lock == nil {
		q.problem = method + " needs ForUpdate or ForShare before it"
		return q
	}

	q.lock = &rowLock{mode: q.lock.mode, wait: wait}

	return q
}

// lockClause writes the lock of the query, or nothing if it has none.
func (state queryState) lockClause() (string, error) {
	if state.lock == nil {
		return "", nil
	}

	dialect, hasLocks := state.db.dialect.(LockDialect)
	if !hasLocks {
		return "", errors.New("linq: this database has no row locks, so ForUpdate and ForShare don't work")
	}

	return dialect.LockClause(state.lock.mode, state.lock.wait), nil
}

// ForUpdate locks the rows that the query reads. See Query.ForUpdate.
func (set Set[T]) ForUpdate() Set[T] {
	set.query = set.query.ForUpdate()
	return set
}

// ForShare locks the rows so that others can't change them. See Query.ForShare.
func (set Set[T]) ForShare() Set[T] {
	set.query = set.query.ForShare()
	return set
}

// NoWait fails if another transaction holds a row. See Query.NoWait.
func (set Set[T]) NoWait() Set[T] {
	set.query = set.query.NoWait()
	return set
}

// SkipLocked leaves out the rows that another transaction holds. See Query.SkipLocked.
func (set Set[T]) SkipLocked() Set[T] {
	set.query = set.query.SkipLocked()
	return set
}
