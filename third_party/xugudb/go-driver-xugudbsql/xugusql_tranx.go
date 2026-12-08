//go:build linux

package xugusql

import (
	"database/sql/driver"
	"errors"
	"fmt"
)

// ErrCommitOutcomeUnknown means COMMIT was attempted but not acknowledged.
// Retrying the write may duplicate an already committed transaction.
var ErrCommitOutcomeUnknown = errors.New("xugu: commit outcome unknown")

type transactionSession interface {
	exec(string) error
	invalidate()
}

type xugusqlTx struct{ tconn transactionSession }

func beginTransaction(c transactionSession) (driver.Tx, error) {
	if err := c.exec("set auto_commit off;"); err != nil {
		c.invalidate()
		return nil, noReplayError(err)
	}
	return &xugusqlTx{tconn: c}, nil
}

// A transaction-control command may have taken effect despite an error.
// Never expose a replay hint in its error chain.
func noReplayError(err error) error {
	if errors.Is(err, driver.ErrBadConn) {
		return errors.New(err.Error())
	}
	return err
}

func (tx *xugusqlTx) Commit() error   { return tx.finish(true) }
func (tx *xugusqlTx) Rollback() error { return tx.finish(false) }

func (tx *xugusqlTx) finish(commit bool) error {
	c := tx.tconn
	if c == nil {
		return errors.New("xugu: transaction is not active")
	}
	tx.tconn = nil
	command := "rollback;"
	if commit {
		command = "commit;"
	}
	if err := c.exec(command); err != nil {
		c.invalidate()
		if commit {
			// The SDK supplies only an error message; it cannot prove rollback.
			return fmt.Errorf("%w: %w", ErrCommitOutcomeUnknown, noReplayError(err))
		}
		return fmt.Errorf("xugu: rollback not confirmed: %w", noReplayError(err))
	}
	// The transaction outcome is final. Cleanup affects reuse, not that outcome.
	if err := c.exec("set auto_commit on;"); err != nil {
		c.invalidate()
	}
	return nil
}
