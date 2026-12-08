//go:build linux && cgo && xugu && xugu_integration && (amd64 || arm64)

package migrate

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestXuguConcurrentInitialization covers TC-XG-004 (AC-03) against a real
// server: two deployment tasks initialize the same empty schema at once.
//
// The test performs DDL, so it needs an explicit opt-in and a dedicated,
// disposable schema. It refuses to run unless all six reserved objects are
// absent; a pre-migrated schema would otherwise let both tasks pass the
// read-only path and produce a false positive.
//
// Expected observable outcome, independent of which task wins the race:
// exactly one complete baseline and exactly one applied revision record, with
// no partial structure and no manual-inspection failure.
func TestXuguConcurrentInitialization(t *testing.T) {
	if os.Getenv("XUGU_MIGRATION_CONCURRENCY") != "1" {
		t.Skip("requires explicit opt-in: this test creates the OpenFGA baseline")
	}
	require.Equal(t, "1", os.Getenv("XUGU_TEST_DISPOSABLE"),
		"refusing to run: set XUGU_TEST_DISPOSABLE=1 only for a dedicated, disposable schema")
	uri := os.Getenv("XUGU_TEST_DSN")
	require.NotEmpty(t, uri, "missing XUGU_TEST_DSN")

	db := openXuguTestDB(t, uri)

	// Reuse the production probe instead of restating its rules: it fails when an
	// object already exists and on any error that is not the observed
	// missing-object diagnostic, such as a permission or connection failure.
	if err := checkXuguTables(t.Context(), db, false); err != nil {
		t.Fatalf("TC-XG-004 needs a dedicated empty schema: %v", err)
	}

	// Leave the schema alone when the baseline is incomplete, so the failure can
	// be inspected; only a verified baseline is removed to keep reruns possible.
	complete := false
	t.Cleanup(func() {
		if !complete {
			t.Logf("baseline not verified: leaving the schema unchanged for inspection")
			return
		}
		dropXuguBaseline(t, db)
	})

	// Step 1: the real race on a fresh schema. The winner applies the baseline;
	// the loser must either wait and recheck or exit before any DDL.
	t.Log("step 1: two concurrent tasks on an empty schema")
	results := raceXuguMigrations(t, uri, 20*time.Second)
	requireXuguMigrationOutcomes(t, results)
	requireXuguBaseline(t, db)
	complete = true

	// Step 2: a completed baseline stays read-only for concurrent callers. Both
	// tasks must succeed without creating anything or recording a second version.
	t.Log("step 2: two concurrent tasks on the applied baseline")
	results = raceXuguMigrations(t, uri, 0)
	for i, r := range results {
		require.NoError(t, r.err, "task %d must verify the applied baseline without contention", i+1)
	}
	requireXuguBaseline(t, db)

	// Step 3: an abandoned claim is never adopted. Removing the revision row
	// reproduces a task that stopped right after creating the marker; later
	// tasks must fail closed and write nothing.
	t.Log("step 3: an empty version marker is not adopted")
	_, err := db.ExecContext(t.Context(), "DELETE FROM "+xuguVersionTable)
	require.NoError(t, err)
	results = raceXuguMigrations(t, uri, 0)
	for i, r := range results {
		require.ErrorIs(t, r.err, errXuguClaimHeld, "task %d must refuse an unclaimed marker", i+1)
	}

	// Restore the recorded baseline so the test leaves the schema usable.
	_, err = db.ExecContext(t.Context(), "INSERT INTO "+xuguVersionTable+" (version_id) VALUES (5)")
	require.NoError(t, err)
	requireXuguBaseline(t, db)
}

type xuguMigrationResult struct {
	elapsed time.Duration
	err     error
}

// raceXuguMigrations starts two independent migration tasks together. Each task
// opens its own pool and pins its own session, as separate deployment jobs do.
func raceXuguMigrations(t *testing.T, uri string, lockWait time.Duration) []xuguMigrationResult {
	t.Helper()
	start := make(chan struct{})
	done := make(chan xuguMigrationResult, 2)
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			begin := time.Now()
			err := RunMigrations(MigrationConfig{
				Engine:       "xugu",
				URI:          uri,
				Timeout:      30 * time.Second,
				XuguLockWait: lockWait,
			})
			done <- xuguMigrationResult{elapsed: time.Since(begin), err: err}
		}()
	}
	close(start)
	results := make([]xuguMigrationResult, 0, 2)
	for i := 0; i < 2; i++ {
		results = append(results, <-done)
	}
	return results
}

// requireXuguMigrationOutcomes accepts the two outcomes AC-03 allows and rejects
// everything else: at least one task must observe the baseline, and the other
// may only report contention before DDL. A DDL collision surfaces as a
// "manual inspection required" error and is rejected here.
func requireXuguMigrationOutcomes(t *testing.T, results []xuguMigrationResult) {
	t.Helper()
	var applied, contended int
	for i, r := range results {
		t.Logf("task %d: elapsed=%s err=%v", i+1, r.elapsed.Round(time.Millisecond), r.err)
		switch {
		case r.err == nil:
			applied++
		case errors.Is(r.err, errXuguClaimHeld):
			contended++
		default:
			require.NoError(t, r.err, "task %d must apply/verify the baseline or report contention before DDL", i+1)
		}
	}
	require.Positive(t, applied, "at least one task must observe the applied baseline")
	require.Equal(t, len(results), applied+contended)
}

// requireXuguBaseline asserts the single applied baseline AC-03 expects.
func requireXuguBaseline(t *testing.T, db *sql.DB) {
	t.Helper()
	exists, count, revision, err := xuguRevision(t.Context(), db)
	require.NoError(t, err)
	require.True(t, exists, "version marker must exist")
	require.Equal(t, 1, count, "exactly one applied baseline record")
	require.Equal(t, 5, revision)
	// Project every required column; a missing object or column fails here.
	require.NoError(t, checkXuguTables(t.Context(), db, true))
}

func openXuguTestDB(t *testing.T, uri string) *sql.DB {
	t.Helper()
	db, err := sql.Open("xugu", uri)
	require.NoError(t, err)
	require.NoError(t, db.PingContext(t.Context()), "cannot reach the test schema")
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// dropXuguBaseline removes only the reserved objects this test created; the
// empty-schema precondition proved none of them pre-existed. Cleanup failures
// are logged rather than replacing the primary result.
func dropXuguBaseline(t *testing.T, db *sql.DB) {
	t.Helper()
	names := make([]string, 0, len(xuguBusinessTables)+1)
	for _, table := range xuguBusinessTables {
		names = append(names, table.name)
	}
	names = append(names, xuguVersionTable)
	for i := len(names) - 1; i >= 0; i-- {
		if _, err := db.ExecContext(context.Background(), "DROP TABLE "+names[i]); err != nil {
			t.Logf("cleanup: drop %s failed, the schema needs manual cleanup: %v", names[i], err)
		}
	}
}
