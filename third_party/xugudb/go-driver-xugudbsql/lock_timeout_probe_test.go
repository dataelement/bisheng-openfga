//go:build linux && cgo && xugu_probe

package xugusql

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"os"
	"strings"
	"testing"
	"time"
)

// TestLockTimeoutBoundsRowLockWait establishes whether the SDK's LOCK_TIMEOUT
// connection-string field bounds a row-lock wait, and what its unit is.
//
// This is a probe, not acceptance evidence: it requires an explicit opt-in,
// creates a uniquely named table in the configured schema, and drops it
// afterwards. It is the reproducible evidence behind the finding that
// LOCK_TIMEOUT does nothing on XuguDB 12.0.0; no production code reads that
// field (see docs/xugu12-operations.md).
//
// Observed bundle: XuguDB 12.0.0, Linux ARM64. The control case blocks without
// bound while nothing is configured; none of the candidate spellings
// (`LOCK_TIMEOUT`, `LOCKTIMEOUT`, `lock_timeout` in the DSN; `SET lock_timeout
// TO 2`) bounded a row-lock wait within 10s. `SET lock_timeout=2` is a syntax
// error ("expecting ON or TO or OFF"). The field is therefore ineffective; use
// the server parameter def_lock_timeout instead.
func TestLockTimeoutBoundsRowLockWait(t *testing.T) {
	if os.Getenv("XUGU_TEST_CREATE_PROBE") != "1" {
		t.Skip("requires isolated OpenFGA probe table")
	}
	dsn := os.Getenv("XUGU_TEST_DSN")
	if dsn == "" {
		t.Fatal("missing XUGU_TEST_DSN")
	}

	db, err := sql.Open("xugu", dsn)
	if err != nil {
		t.Fatal("open failed")
	}
	defer db.Close()

	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	table := "OPENFGA_LOCK_" + hex.EncodeToString(nonce[:])
	setupCtx, cancelSetup := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelSetup()
	if _, err := db.ExecContext(setupCtx, "CREATE TABLE "+table+" (n INTEGER PRIMARY KEY, v INTEGER)"); err != nil {
		t.Fatalf("create probe table: %v", err)
	}
	t.Log("created", table)
	defer func() {
		if _, err := db.Exec("DROP TABLE " + table); err != nil {
			t.Errorf("cleanup %s: %v", table, err)
		} else {
			t.Log("removed", table)
		}
	}()
	if _, err := db.ExecContext(setupCtx, "INSERT INTO "+table+" (n,v) VALUES (1,0)"); err != nil {
		t.Fatalf("seed probe row: %v", err)
	}

	// Control: an unconfigured session must wait without bound while the row is
	// locked. This is the behaviour LOCK_TIMEOUT is meant to replace.
	t.Run("control_unbounded_wait", func(t *testing.T) {
		release := holdRowLock(t, db, table)
		defer release()
		other, err := sql.Open("xugu", dsn)
		if err != nil {
			t.Fatal("open second pool failed")
		}
		defer other.Close()
		done := make(chan error, 1)
		go func() {
			_, execErr := other.Exec("UPDATE " + table + " SET v=v+1 WHERE n=1")
			done <- execErr
		}()
		select {
		case execErr := <-done:
			t.Fatalf("unconfigured session returned while the row was locked (%v); the control case needs a genuinely held lock", execErr)
		case <-time.After(2 * time.Second):
			t.Log("confirmed: unconfigured session waits without bound")
		}
		// Release the lock so the blocked statement can finish instead of leaking.
		release()
		select {
		case execErr := <-done:
			t.Logf("the blocked statement finished after the lock was released: %v", execErr)
		case <-time.After(30 * time.Second):
			t.Fatal("the blocked statement did not finish even after the lock was released")
		}
	})

	// Try every plausible spelling plus the SQL forms, so "LOCK_TIMEOUT did not
	// work" cannot be explained away by a key-name mistake. Each candidate gets
	// its own bounded observation window; a candidate that does not bound the
	// wait is released and reported rather than aborting the run.
	//
	// Observed on XuguDB 12.0.0: the control blocks without bound while nothing
	// is configured, and none of the candidates below bounded the wait within
	// 10s. "=" is a syntax error in SET ("expecting ON or TO or OFF"); "TO" is
	// accepted but had no effect. Record the outcome before concluding that the
	// field is unusable.
	for _, candidate := range []struct {
		name   string
		dsn    string
		setSQL string
	}{
		{name: "LOCK_TIMEOUT=2", dsn: withLockTimeout(dsn, "LOCK_TIMEOUT", "2")},
		{name: "LOCKTIMEOUT=2", dsn: withLockTimeout(dsn, "LOCKTIMEOUT", "2")},
		{name: "lock_timeout=2", dsn: withLockTimeout(dsn, "lock_timeout", "2")},
		{name: "SET lock_timeout=2", dsn: dsn, setSQL: "SET lock_timeout=2"},
		// The "=" form was rejected with "expecting ON or TO or OFF", which
		// suggests this spelling is the supported one.
		{name: "SET lock_timeout TO 2", dsn: dsn, setSQL: "SET lock_timeout TO 2"},
	} {
		t.Run(candidate.name, func(t *testing.T) {
			bounded, err := sql.Open("xugu", candidate.dsn)
			if err != nil {
				t.Fatalf("open bounded pool failed: %v", err)
			}
			defer bounded.Close()
			if candidate.setSQL != "" {
				conn, err := bounded.Conn(context.Background())
				if err != nil {
					t.Fatalf("pin session: %v", err)
				}
				defer conn.Close()
				if _, err := conn.ExecContext(context.Background(), candidate.setSQL); err != nil {
					t.Logf("%s rejected: %v", candidate.setSQL, err)
					return
				}
				release := holdRowLock(t, db, table)
				defer release()
				observeBlockedWait(t, conn, table, candidate.name)
				return
			}
			release := holdRowLock(t, db, table)
			defer release()
			observeBlockedWaitExec(t, bounded, table, candidate.name)
		})
	}
}

// observeBlockedWait reports whether an UPDATE on a held row returns within the
// observation window. A statement that returns early is the only proof that the
// candidate setting bounded the wait; a clean timeout proves it did not.
func observeBlockedWait(t *testing.T, conn *sql.Conn, table, name string) {
	t.Helper()
	type outcome struct {
		err     error
		elapsed time.Duration
	}
	done := make(chan outcome, 1)
	go func() {
		start := time.Now()
		_, execErr := conn.ExecContext(context.Background(), "UPDATE "+table+" SET v=v+1 WHERE n=1")
		done <- outcome{err: execErr, elapsed: time.Since(start)}
	}()
	select {
	case got := <-done:
		t.Logf("%s bounded the wait after %v: %v", name, got.elapsed.Round(time.Millisecond), got.err)
	case <-time.After(10 * time.Second):
		t.Logf("%s did NOT bound the wait within 10s", name)
	}
}

// observeBlockedWaitExec is observeBlockedWait for a pool rather than a pinned
// session. The abandoned statement finishes once the caller releases the lock.
func observeBlockedWaitExec(t *testing.T, db *sql.DB, table, name string) {
	t.Helper()
	type outcome struct {
		err     error
		elapsed time.Duration
	}
	done := make(chan outcome, 1)
	go func() {
		start := time.Now()
		_, execErr := db.Exec("UPDATE " + table + " SET v=v+1 WHERE n=1")
		done <- outcome{err: execErr, elapsed: time.Since(start)}
	}()
	select {
	case got := <-done:
		t.Logf("%s bounded the wait after %v: %v", name, got.elapsed.Round(time.Millisecond), got.err)
		if got.err == nil {
			t.Logf("%s: the statement succeeded despite a held row lock", name)
		}
	case <-time.After(10 * time.Second):
		t.Logf("%s did NOT bound the wait within 10s", name)
	}
}

// withLockTimeout appends a candidate field, tolerating a trailing delimiter.
func withLockTimeout(dsn, key, value string) string {
	base := strings.TrimSuffix(dsn, ";")
	return base + ";" + key + "=" + value
}

// holdRowLock opens a dedicated session, locks row 1 and returns a function that
// releases the lock. Callers must call it exactly once per successful lock.
//
// The transaction deliberately uses context.Background() rather than a
// short-lived context: cancelling the context would roll the transaction back
// and silently release the lock, which would make every blocked-wait assertion
// pass for the wrong reason.
func holdRowLock(t *testing.T, db *sql.DB, table string) func() {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("acquire lock session: %v", err)
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		_ = conn.Close()
		t.Fatalf("begin lock transaction: %v", err)
	}
	res, err := tx.ExecContext(ctx, "UPDATE "+table+" SET v=v+1 WHERE n=1")
	if err != nil {
		_ = tx.Rollback()
		_ = conn.Close()
		t.Fatalf("acquire row lock: %v", err)
	}
	// Prove the lock is real before any caller relies on it: an autocommitted
	// statement would report a row count but hold nothing.
	if affected, err := res.RowsAffected(); err == nil && affected != 1 {
		_ = tx.Rollback()
		_ = conn.Close()
		t.Fatalf("row lock touched %d rows, want 1", affected)
	}
	var once bool
	return func() {
		if once {
			return
		}
		once = true
		if err := tx.Rollback(); err != nil {
			t.Logf("release row lock: %v", err)
			return
		}
		if err := conn.Close(); err != nil {
			t.Logf("close lock session: %v", err)
		}
	}
}
