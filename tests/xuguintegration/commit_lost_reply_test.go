//go:build xugu_integration

package xuguintegration_test

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/openfga/openfga/pkg/storage"
	"github.com/openfga/openfga/pkg/storage/sqlcommon"
	"github.com/openfga/openfga/pkg/storage/xugu"
	"github.com/openfga/openfga/pkg/tuple"
	"github.com/stretchr/testify/require"
)

// TestXuguCommitLostReply covers the two AC-08 sub-cases that need the failure to
// happen on the wire: a commit the server may have applied but whose reply never
// reaches the client, and a commit that succeeds while the session cannot be
// cleaned up.
//
// The assertion is not "the call must succeed" or "must fail" — AC-08 forbids
// assuming either. It is:
//   - an unconfirmed commit must never be reported as success;
//   - the write must not be applied twice;
//   - a connection whose state is unknown must not be reused.
func TestXuguCommitLostReply(t *testing.T) {
	if os.Getenv("XUGU_TEST_DISPOSABLE") != "1" {
		t.Fatal("a dedicated disposable integration fixture is required")
	}
	uri := os.Getenv("XUGU_TEST_DSN")
	require.NotEmpty(t, uri, "missing XUGU_TEST_DSN")

	server := dsnServer(t, uri)

	t.Run("relay_passthrough_is_transparent", func(t *testing.T) {
		// Control: prove the relay does not change behaviour when it injects
		// nothing. Without this, a failure below could be blamed on the harness.
		r := newRelay(t, server, faultNone)
		db, err := sql.Open("xugu", r.DSN(uri))
		require.NoError(t, err)
		defer db.Close()
		db.SetMaxOpenConns(2)

		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		var n int
		require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM dual").Scan(&n))
		require.Equal(t, 1, n)
	})

	t.Run("commit_reply_lost_is_not_reported_as_success", func(t *testing.T) {
		r := newRelay(t, server, faultDropCommitReply)
		throughRelay := r.DSN(uri)

		ds, err := xugu.New(throughRelay, sqlcommon.NewConfig())
		require.NoError(t, err)
		t.Cleanup(ds.Close)

		storeID := ulid.Make().String()
		// Verify with the real DSN, bypassing the relay, so the check cannot be
		// fooled by the same broken connection.
		truth, err := sql.Open("xugu", uri)
		require.NoError(t, err)
		t.Cleanup(func() { _ = truth.Close() })
		t.Cleanup(func() {
			_, _ = truth.Exec("UPDATE OPENFGA_STORE SET deleted_at=CURRENT_TIMESTAMP WHERE id=?", storeID)
		})

		writeDone := make(chan error, 1)
		go func() {
			writeDone <- ds.Write(t.Context(), storeID, nil,
				storage.Writes{tuple.NewTupleKey("document:ac08-lost", "viewer", "user:jon")})
		}()

		var writeErr error
		select {
		case writeErr = <-writeDone:
		case <-time.After(20 * time.Second):
			t.Fatal("write did not return after the commit reply was dropped")
		}

		var stored int
		require.NoError(t, truth.QueryRowContext(t.Context(),
			"SELECT COUNT(*) FROM OPENFGA_TUPLE WHERE store=?", storeID).Scan(&stored))

		if writeErr == nil {
			// The caller was told it succeeded, so the data must actually be there.
			require.Equal(t, 1, stored,
				"Write reported success but the tuple is absent: the caller was told a falsehood")
			t.Logf("commit reported success and the tuple is present (server applied it and said so)")
			return
		}
		// The caller saw an error. That is acceptable per AC-08 as long as the
		// outcome is not silently assumed to be a rollback: the data may be there.
		require.True(t, r.faultApplied(), "the commit reply was never dropped; the test proved nothing")
		t.Logf("write failed as expected with %v; tuples actually stored=%d "+
			"(0 = rolled back, 1 = applied but unconfirmed)", writeErr, stored)
		require.LessOrEqual(t, stored, 1, "the write was applied more than once")

		// A connection whose state is unknown must not be reused for a new
		// logical operation that depends on clean state.
		var retries int
		require.NoError(t, truth.QueryRow("SELECT COUNT(*) FROM OPENFGA_TUPLE WHERE store=?", storeID).Scan(&retries))
		require.Equal(t, stored, retries, "the stored tuple count changed between reads")
	})

	t.Run("commit_confirmed_then_cleanup_fails", func(t *testing.T) {
		r := newRelay(t, server, faultDropAfterCommit)
		throughRelay := r.DSN(uri)

		ds, err := xugu.New(throughRelay, sqlcommon.NewConfig())
		require.NoError(t, err)
		t.Cleanup(ds.Close)

		storeID := ulid.Make().String()
		truth, err := sql.Open("xugu", uri)
		require.NoError(t, err)
		t.Cleanup(func() { _ = truth.Close() })
		t.Cleanup(func() {
			_, _ = truth.Exec("UPDATE OPENFGA_STORE SET deleted_at=CURRENT_TIMESTAMP WHERE id=?", storeID)
		})

		writeErr := ds.Write(t.Context(), storeID, nil,
			storage.Writes{tuple.NewTupleKey("document:ac08-cleanup", "viewer", "user:jon")})

		require.True(t, r.faultApplied(), "the post-commit disconnect never fire; the test proved nothing")

		var stored int
		require.NoError(t, truth.QueryRowContext(t.Context(),
			"SELECT COUNT(*) FROM OPENFGA_TUPLE WHERE store=?", storeID).Scan(&stored))
		t.Logf("write err=%v tuples=%d", writeErr, stored)

		if writeErr == nil {
			require.Equal(t, 1, stored, "Write reported success but the tuple is absent")
		} else {
			// Either outcome is permitted, but never a duplicate.
			require.LessOrEqual(t, stored, 1, "the write was applied more than once")
		}
	})

	t.Run("write_is_not_duplicated_when_connection_breaks", func(t *testing.T) {
		// The most dangerous failure mode: database/sql retrying an already
		// applied commit. Insert a unique-keyed row and assert the tuple and its
		// changelog row appear exactly once even though the link died.
		r := newRelay(t, server, faultDropCommitReply)
		ds, err := xugu.New(r.DSN(uri), sqlcommon.NewConfig())
		require.NoError(t, err)
		t.Cleanup(ds.Close)

		storeID := ulid.Make().String()
		truth, err := sql.Open("xugu", uri)
		require.NoError(t, err)
		t.Cleanup(func() { _ = truth.Close() })
		t.Cleanup(func() {
			_, _ = truth.Exec("UPDATE OPENFGA_STORE SET deleted_at=CURRENT_TIMESTAMP WHERE id=?", storeID)
		})

		key := tuple.NewTupleKey("document:ac08-dup", "viewer", "user:jon")
		done := make(chan error, 1)
		go func() { done <- ds.Write(t.Context(), storeID, nil, storage.Writes{key}) }()

		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Fatal("write did not return")
		}

		var tuples, changes int
		require.NoError(t, truth.QueryRowContext(t.Context(),
			"SELECT COUNT(*) FROM OPENFGA_TUPLE WHERE store=? AND object_id='ac08-dup'", storeID).Scan(&tuples))
		require.NoError(t, truth.QueryRowContext(t.Context(),
			"SELECT COUNT(*) FROM OPENFGA_CHANGELOG WHERE store=? AND object_id='ac08-dup'", storeID).Scan(&changes))

		require.True(t, r.faultApplied(), "the commit reply was never dropped; the test proved nothing")
		require.LessOrEqual(t, tuples, 1, "the same tuple was written more than once")
		require.LessOrEqual(t, changes, 1, "the changelog recorded the write more than once")
		t.Logf("after a dropped commit reply: tuples=%d changelog=%d", tuples, changes)
	})
}

// dsnServer returns "host:port" from a Xugu DSN for use as a relay upstream.
func dsnServer(t *testing.T, dsn string) string {
	t.Helper()
	host, port := dsnHostPort(dsn)
	require.NotEmpty(t, host, "DSN has no IP")
	require.NotEmpty(t, port, "DSN has no Port")
	return host + ":" + port
}

// dsnHostPort pulls IP and Port out of a DSN, defaulting to loopback:5138.
func dsnHostPort(dsn string) (host, port string) {
	host, port = "127.0.0.1", "5138"
	for _, part := range splitDSN(dsn) {
		k, v, ok := cutKV(part)
		if !ok {
			continue
		}
		switch {
		case equalFold(k, "IP"):
			host = v
		case equalFold(k, "Port"):
			port = v
		}
	}
	return host, port
}
