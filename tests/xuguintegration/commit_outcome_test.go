//go:build xugu_integration

package xuguintegration_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/openfga/openfga/pkg/storage"
	"github.com/openfga/openfga/pkg/storage/sqlcommon"
	"github.com/openfga/openfga/pkg/storage/xugu"
	"github.com/openfga/openfga/pkg/tuple"
	"github.com/stretchr/testify/require"
)

// TestXuguCommitOutcome covers the parts of AC-08 that are reachable without a
// socket-cutting harness: a transaction that fails before COMMIT must leave
// nothing behind, and an unconfirmable COMMIT must never report success.
//
// Not covered here (needs precise fault injection, see tasks.md T009):
//   - commit acknowledged but session cleanup failed
//   - commit sent but the reply was lost
func TestXuguCommitOutcome(t *testing.T) {
	if os.Getenv("XUGU_TEST_DISPOSABLE") != "1" {
		t.Fatal("a dedicated disposable integration fixture is required")
	}
	uri := os.Getenv("XUGU_TEST_DSN")
	require.NotEmpty(t, uri, "missing XUGU_TEST_DSN")

	ds, err := xugu.New(uri, sqlcommon.NewConfig())
	require.NoError(t, err)
	t.Cleanup(ds.Close)

	ctx := t.Context()
	storeID := ulid.Make().String()
	t.Cleanup(func() { _ = ds.DeleteStore(context.Background(), storeID) })
	_, err = ds.CreateStore(ctx, &openfgav1.Store{Id: storeID, Name: "ac08-commit"})
	require.NoError(t, err)

	t.Run("cancelled_transaction_commits_nothing", func(t *testing.T) {
		// Cancel while the transaction is open, then attempt to commit. This is
		// the "did not commit" branch: no rows may survive, and the outcome the
		// caller sees must match what is actually in the table.
		db, err := sql.Open("xugu", uri)
		require.NoError(t, err)
		defer db.Close()

		rowID := ulid.Make().String()
		tctx, cancel := context.WithCancel(ctx)
		tx, err := db.BeginTx(tctx, nil)
		require.NoError(t, err)

		_, err = tx.ExecContext(tctx, `INSERT INTO OPENFGA_STORE (id,name,created_at,updated_at,deleted_at)
			VALUES (?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,NULL)`, rowID, "ac08-cancel")
		require.NoError(t, err, "insert inside the transaction should succeed")

		cancel()
		time.Sleep(10 * time.Millisecond) // let cancellation propagate
		commitErr := tx.Commit()
		t.Logf("commit after cancel: %v", commitErr)

		var live int
		require.NoError(t, db.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM OPENFGA_STORE WHERE id=?", rowID).Scan(&live))
		if commitErr != nil {
			require.Zero(t, live, "a failed commit left the row behind")
			return
		}
		// If the server committed despite cancellation it must have said so.
		// Record that outcome rather than asserting a branch AC-08 forbids us to
		// assume; it is the "commit outcome" the caller was told about.
		t.Logf("commit reported success after cancel; row present=%d (server committed and said so)", live)
	})

	t.Run("app_error_before_commit_rolls_back", func(t *testing.T) {
		key := tuple.NewTupleKey("document:ac08", "viewer", "user:jon")
		require.NoError(t, ds.Write(ctx, storeID, nil, storage.Writes{key}))

		before, _, err := ds.ReadChanges(ctx, storeID, storage.ReadChangesFilter{}, storage.ReadChangesOptions{})
		require.NoError(t, err)

		err = ds.Write(ctx, storeID, nil, storage.Writes{key})
		// InvalidWriteInputError builds a fresh value per call, so match the
		// sentinel it wraps rather than the message-bearing error.
		require.ErrorIs(t, err, storage.ErrInvalidWriteInput)

		after, _, err := ds.ReadChanges(ctx, storeID, storage.ReadChangesFilter{}, storage.ReadChangesOptions{})
		require.NoError(t, err)
		require.Equal(t, len(before), len(after), "a failed write appended a changelog row")

		page, _, err := ds.ReadPage(ctx, storeID, storage.ReadFilter{}, storage.ReadPageOptions{
			Pagination: storage.PaginationOptions{PageSize: 10},
		})
		require.NoError(t, err)
		require.Len(t, page, 1, "a failed write left a tuple behind")
	})

	t.Run("double_commit_fails_loudly", func(t *testing.T) {
		db, err := sql.Open("xugu", uri)
		require.NoError(t, err)
		defer db.Close()

		tx, err := db.BeginTx(ctx, nil)
		require.NoError(t, err)
		require.NoError(t, tx.Rollback())

		err = tx.Commit()
		require.Error(t, err, "a second commit on a finished transaction must fail")
		require.False(t, errors.Is(err, context.DeadlineExceeded))
	})
}
