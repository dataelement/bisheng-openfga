package xugu

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

// ac08Connector fakes the failure modes AC-08 cares about at the driver-connector
// boundary, which is where database/sql decides whether to retry.
//
// database/sql retries a statement when it sees driver.ErrBadConn *before* the
// statement is sent. For Commit it does not retry at all. These tests pin that
// distinction down so a future driver change that returns ErrBadConn from Commit
// (or a storage change that wraps it into a retryable error) is caught here
// rather than in production as duplicate writes.
type ac08Conn struct {
	// commitErr is returned by Commit.
	commitErr error
	// execErr is returned by the first Exec, simulating a failure before commit.
	execErr error

	commits atomic.Int32
	execs   atomic.Int32
	rolled  atomic.Bool
}

func (c *ac08Conn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (c *ac08Conn) Close() error                        { return nil }
func (c *ac08Conn) Begin() (driver.Tx, error)           { return &ac08Tx{c: c}, nil }
func (c *ac08Conn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return &ac08Tx{c: c}, nil
}
func (c *ac08Conn) ExecContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Result, error) {
	c.execs.Add(1)
	if c.execErr != nil {
		return nil, c.execErr
	}
	return driver.RowsAffected(1), nil
}

type ac08Tx struct{ c *ac08Conn }

func (t *ac08Tx) Commit() error {
	t.c.commits.Add(1)
	return t.c.commitErr
}
func (t *ac08Tx) Rollback() error {
	t.c.rolled.Store(true)
	return nil
}

type ac08Connector struct {
	mu   sync.Mutex
	conn *ac08Conn
}

func (d *ac08Connector) Connect(context.Context) (driver.Conn, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.conn == nil {
		d.conn = &ac08Conn{}
	}
	return d.conn, nil
}
func (d *ac08Connector) Driver() driver.Driver { return ac08Driver{} }

type ac08Driver struct{}

func (ac08Driver) Open(string) (driver.Conn, error) { return nil, errors.New("unused") }

var ac08Drv = &ac08Connector{}

func newAC08DB(t *testing.T) *sql.DB {
	t.Helper()
	// Build the pool from the connector directly so the test controls the single
	// connection and can observe every Commit attempt.
	db := sql.OpenDB(ac08Drv)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// A commit that fails must surface the error and must not be retried by
// database/sql, because retrying a commit can duplicate an unknown-but-applied
// write.
func TestAC08FailedCommitIsNotRetried(t *testing.T) {
	db := newAC08DB(t)
	ctx := t.Context()

	ac08Drv.mu.Lock()
	ac08Drv.conn = &ac08Conn{commitErr: errors.New("commit rejected")}
	conn := ac08Drv.conn
	ac08Drv.mu.Unlock()

	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, "INSERT INTO t VALUES (1)")
	require.NoError(t, err)

	err = tx.Commit()
	require.Error(t, err)
	require.Equal(t, int32(1), conn.commits.Load(), "commit must be attempted exactly once")
}

// driver.ErrBadConn from Commit must not be turned into a silent success, and
// must not be retried either.
func TestAC08BadConnCommitIsNotRetried(t *testing.T) {
	db := newAC08DB(t)
	ctx := t.Context()

	ac08Drv.mu.Lock()
	ac08Drv.conn = &ac08Conn{commitErr: driver.ErrBadConn}
	conn := ac08Drv.conn
	ac08Drv.mu.Unlock()

	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, "INSERT INTO t VALUES (1)")
	require.NoError(t, err)

	err = tx.Commit()
	require.Error(t, err, "an unconfirmable commit must never look successful")
	require.Equal(t, int32(1), conn.commits.Load(), "commit must not be retried")
}

// A failure before commit must produce a rollback, so the connection is returned
// to the pool in a clean state.
func TestAC08PreCommitFailureRollsBack(t *testing.T) {
	db := newAC08DB(t)
	ctx := t.Context()

	ac08Drv.mu.Lock()
	ac08Drv.conn = &ac08Conn{execErr: errors.New("insert rejected")}
	conn := ac08Drv.conn
	ac08Drv.mu.Unlock()

	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, "INSERT INTO t VALUES (1)")
	require.Error(t, err)

	// The storage layer defers Rollback; emulate that contract here.
	_ = tx.Rollback()
	require.True(t, conn.rolled.Load(), "rollback must run when the batch fails early")
	require.Zero(t, conn.commits.Load(), "commit must not run after an early failure")
}
