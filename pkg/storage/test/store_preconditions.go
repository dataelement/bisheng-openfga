package test

import (
	"context"
	"testing"

	"github.com/openfga/openfga/pkg/storage"
)

// storeSuiteHeadroom is the number of live stores the suite tolerates before it
// creates its own. ListStores paginates with a page size of 100 and asserts the
// second page is empty, so more than 101 live stores fails for a reason
// unrelated to the backend under test.
const storeSuiteHeadroom = 101

// storeBaseline records the fixture state before the suite writes anything.
type storeBaseline struct {
	liveStores int
	// sharedNameCount is the number of live stores already named like the three
	// this suite creates.
	sharedNameCount int
	err             error
}

// captureStoreBaseline reads the pre-existing store state once per run, before
// any subtest writes.
//
// It is read-only and only runs ListStores. A read error is recorded rather than
// failing here, so the decision stays with the consumer.
func captureStoreBaseline(t *testing.T, ds storage.OpenFGADatastore) storeBaseline {
	t.Helper()

	live, err := countLiveStores(context.Background(), ds)
	if err != nil {
		return storeBaseline{err: err}
	}
	stores, _, err := ds.ListStores(context.Background(), storage.ListStoresOptions{
		Pagination: storage.NewPaginationOptions(storage.DefaultPageSize, ""),
		Name:       "shared",
	})
	if err != nil {
		return storeBaseline{liveStores: live, err: err}
	}
	return storeBaseline{liveStores: live, sharedNameCount: len(stores)}
}

// skipUnlessStoreSuitePreconditions skips StoreTest when the fixture already
// held unrelated live stores before the suite ran.
//
// Rationale: StoreTest makes two whole-database assertions — that paginating 100
// live stores leaves no continuation token, and that exactly three stores named
// "shared" exist. Neither is about the backend's correctness, so leftover data
// must not be reported as a defect. Skipping with a precise reason keeps the
// signal honest; full coverage requires a reset fixture.
func skipUnlessStoreSuitePreconditions(t *testing.T, baseline storeBaseline, willCreate int) {
	t.Helper()

	if baseline.err != nil {
		// Do not turn a read failure into a skip: that would hide a real defect.
		t.Fatalf("read store baseline: %v", baseline.err)
	}
	if baseline.liveStores+willCreate > storeSuiteHeadroom {
		t.Skipf("fixture had %d live stores before this suite; it needs at most %d after creating %d "+
			"(the pagination assertion assumes no unrelated stores). Run against a reset fixture.",
			baseline.liveStores, storeSuiteHeadroom, willCreate)
	}
	if baseline.sharedNameCount > 0 {
		t.Skipf("fixture already had %d live store(s) named %q before this suite; it asserts on that exact set. "+
			"Run against a reset fixture.", baseline.sharedNameCount, "shared")
	}
}

// countLiveStores counts live stores by paginating ListStores. It stops once the
// count exceeds storeSuiteHeadroom because the exact number above the threshold
// is useless and ListStores is the only portable way to count.
func countLiveStores(ctx context.Context, ds storage.OpenFGADatastore) (int, error) {
	total := 0
	token := ""
	for {
		stores, next, err := ds.ListStores(ctx, storage.ListStoresOptions{
			Pagination: storage.NewPaginationOptions(storage.DefaultPageSize, token),
		})
		if err != nil {
			return 0, err
		}
		total += len(stores)
		if total > storeSuiteHeadroom || next == "" {
			return total, nil
		}
		token = next
	}
}
