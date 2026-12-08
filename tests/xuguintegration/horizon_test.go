//go:build linux && cgo && xugu && xugu_integration && (amd64 || arm64)

package xuguintegration_test

import (
	"os"
	"testing"
	"time"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/openfga/openfga/pkg/testutils"
	"github.com/openfga/openfga/tests"
	"github.com/stretchr/testify/require"
)

// Opt-in because this exercises an actual one-minute server visibility window.
func TestXuguReadChangesHorizon(t *testing.T) {
	if os.Getenv("XUGU_SMOKE") != "1" {
		t.Skip("requires explicit smoke-test opt-in")
	}
	uri := os.Getenv("XUGU_TEST_DSN")
	if uri == "" {
		t.Fatal("missing XUGU_TEST_DSN")
	}
	cfg := testutils.MustDefaultConfigForParallelTests()
	cfg.Datastore.Engine = "xugu"
	cfg.Datastore.URI = uri
	cfg.ChangelogHorizonOffset = 1
	cfg.Log.Level = "error"
	tests.StartServerWithExistingDatastore(t, cfg)
	client := openfgav1.NewOpenFGAServiceClient(testutils.CreateGrpcConnection(t, cfg.GRPC.Addr))
	ctx := t.Context()
	s, err := client.CreateStore(ctx, &openfgav1.CreateStoreRequest{Name: "openfga-xugu-horizon"})
	require.NoError(t, err)
	id := s.GetId()
	defer func() {
		_, e := client.DeleteStore(ctx, &openfgav1.DeleteStoreRequest{StoreId: id})
		require.NoError(t, e)
	}()
	model := testutils.MustTransformDSLToProtoWithID(`model
 schema 1.1
type user
type doc
 relations
  define reader: [user]`)
	m, err := client.WriteAuthorizationModel(ctx, &openfgav1.WriteAuthorizationModelRequest{StoreId: id, SchemaVersion: model.GetSchemaVersion(), TypeDefinitions: model.GetTypeDefinitions()})
	require.NoError(t, err)
	k := &openfgav1.TupleKey{Object: "doc:window", User: "user:test", Relation: "reader"}
	start := time.Now()
	_, err = client.Write(ctx, &openfgav1.WriteRequest{StoreId: id, AuthorizationModelId: m.GetAuthorizationModelId(), Writes: &openfgav1.WriteRequestWrites{TupleKeys: []*openfgav1.TupleKey{k}}})
	require.NoError(t, err)
	defer func() {
		_, e := client.Write(ctx, &openfgav1.WriteRequest{StoreId: id, AuthorizationModelId: m.GetAuthorizationModelId(), Deletes: &openfgav1.WriteRequestDeletes{TupleKeys: []*openfgav1.TupleKeyWithoutCondition{{Object: k.Object, User: k.User, Relation: k.Relation}}}})
		require.NoError(t, e)
	}()
	req := &openfgav1.ReadChangesRequest{StoreId: id, Type: "doc"}
	early, err := client.ReadChanges(ctx, req)
	require.NoError(t, err)
	require.Empty(t, early.GetChanges())
	deadline := start.Add(70 * time.Second)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-ticker.C:
		}
		page, e := client.ReadChanges(ctx, req)
		require.NoError(t, e)
		if len(page.GetChanges()) == 0 {
			continue
		}
		elapsed := time.Since(start)
		require.GreaterOrEqual(t, elapsed, 59*time.Second)
		require.Len(t, page.GetChanges(), 1)
		change := page.GetChanges()[0]
		require.Equal(t, openfgav1.TupleOperation_TUPLE_OPERATION_WRITE, change.GetOperation())
		require.Equal(t, k.Object, change.GetTupleKey().GetObject())
		t.Logf("first visible after %s", elapsed)
		return
	}
	t.Fatal("change remained hidden after the configured horizon")
}
