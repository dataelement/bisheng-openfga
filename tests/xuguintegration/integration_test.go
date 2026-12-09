//go:build xugu_integration

package xuguintegration_test

import (
	"os"
	"testing"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/openfga/openfga/pkg/storage/sqlcommon"
	storagetest "github.com/openfga/openfga/pkg/storage/test"
	"github.com/openfga/openfga/pkg/storage/xugu"
	"github.com/openfga/openfga/pkg/testutils"
	"github.com/openfga/openfga/tests"
	"github.com/openfga/openfga/tests/check"
	"github.com/openfga/openfga/tests/listobjects"
	"github.com/openfga/openfga/tests/listusers"
	"github.com/stretchr/testify/require"
)

// This job writes test stores and tuples. Never point it at a shared application
// schema: a dedicated, pre-migrated disposable integration fixture is required.
func TestXuguIntegration(t *testing.T) {
	if os.Getenv("XUGU_TEST_DISPOSABLE") != "1" {
		t.Fatal("a dedicated disposable integration fixture is required")
	}
	uri := os.Getenv("XUGU_TEST_DSN")
	if uri == "" {
		t.Fatal("missing XUGU_TEST_DSN")
	}
	ds, err := xugu.New(uri, sqlcommon.NewConfig())
	require.NoError(t, err)
	t.Cleanup(ds.Close)
	ready, err := ds.IsReady(t.Context())
	require.NoError(t, err)
	require.True(t, ready.IsReady)
	t.Run("Storage", func(t *testing.T) { storagetest.RunAllTests(t, ds) })
	cfg := testutils.MustDefaultConfigForParallelTests()
	cfg.Datastore.Engine = "xugu"
	cfg.Datastore.URI = uri
	cfg.Log.Level = "error"
	// Mirror the reference backends' matrix harness (tests/check, tests/listobjects,
	// tests/listusers) so all backends are compared under the same configuration.
	// Leaving these off would hide driver-independent defects: enabling the shared
	// iterator is exactly how the conditional-filter cache bug (T010) surfaced.
	cfg.SharedIterator.Enabled = true
	cfg.CheckIteratorCache.Enabled = true
	cfg.ListObjectsDeadline = 0
	cfg.ListUsersDeadline = 0
	tests.StartServerWithExistingDatastore(t, cfg)
	client := openfgav1.NewOpenFGAServiceClient(testutils.CreateGrpcConnection(t, cfg.GRPC.Addr))
	t.Run("Check", func(t *testing.T) { check.RunAllTests(t, client) })
	t.Run("ListObjects", func(t *testing.T) { listobjects.RunAllTests(t, client) })
	t.Run("ListUsers", func(t *testing.T) { listusers.RunAllTests(t, client) })
}
