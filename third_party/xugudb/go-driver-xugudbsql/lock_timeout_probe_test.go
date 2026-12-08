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
// afterwards. Production keeps LOCK_TIMEOUT opt-in and disabled until the
// behaviour observed here has been reviewed (see docs/xugu12-operations.md).
//
// Observed bundle: none yet. Compile-verified only; no live server was used.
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

	t.Run("lock_timeout_bounds_wait", func(t *testing.T) {
		const configured = "2"
		bounded, err := sql.Open("xugu", withLockTimeout(dsn, configured))
		if err != nil {
			t.Fatal("open bounded pool failed")
		}
		defer bounded.Close()
		release := holdRowLock(t, db, table)
		defer release()
		type outcome struct {
			err     error
			elapsed time.Duration
		}
		done := make(chan outcome, 1)
		go func() {
			start := time.Now()
			_, execErr := bounded.Exec("UPDATE " + table + " SET v=v+1 WHERE n=1")
			done <- outcome{err: execErr, elapsed: time.Since(start)}
		}()
		select {
		case got := <-done:
			if got.err == nil {
				t.Fatal("the statement succeeded despite a held row lock")
			}
			t.Logf("LOCK_TIMEOUT=%s surfaced after %v: %v", configured, got.elapsed.Round(time.Millisecond), got.err)
			// Record the observed unit instead of assuming one: a value of 2 that
			// fails in milliseconds and one that fails in seconds mean different
			// things for the opt-in documentation.
			if got.elapsed < 100*time.Millisecond {
				t.Log("unit looks sub-second; review before enabling LOCK_TIMEOUT")
			}
			if got.elapsed > 30*time.Second {
				t.Fatalf("the wait was not meaningfully bounded (%v)", got.elapsed)
			}
		case <-time.After(40 * time.Second):
			t.Fatalf("LOCK_TIMEOUT=%s did not bound the wait; it is not a usable timeout", configured)
		}
	})
}

// withLockTimeout appends the opt-in field, tolerating a trailing delimiter.
func withLockTimeout(dsn, value string) string {
	base := strings.TrimSuffix(dsn, ";")
	return base + ";LOCK_TIMEOUT=" + value
}

// holdRowLock opens a dedicated session, locks row 1 and returns a function that
// releases the lock. Callers must call it exactly once per successful lock.
func holdRowLock(t *testing.T, db *sql.DB, table string) func() {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("acquire lock session: %v", err)
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		_ = conn.Close()
		t.Fatalf("begin lock transaction: %v", err)
	}
	if _, err := tx.ExecContext(ctx, "UPDATE "+table+" SET v=v+1 WHERE n=1"); err != nil {
		_ = tx.Rollback()
		_ = conn.Close()
		t.Fatalf("acquire row lock: %v", err)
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
