//go:build linux && cgo && xugu && xugu_integration && (amd64 || arm64)

package xuguintegration_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"testing"
	"time"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/openfga/openfga/pkg/testutils"
	"github.com/openfga/openfga/tests"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// Unlike the full matrix, this writes only a newly allocated OpenFGA store.
func TestXuguStoreSmoke(t *testing.T) {
	if os.Getenv("XUGU_SMOKE") != "1" {
		t.Skip("requires explicit smoke-test opt-in")
	}
	uri := os.Getenv("XUGU_TEST_DSN")
	require.NotEmpty(t, len(uri))
	cfg := testutils.MustDefaultConfigForParallelTests()
	cfg.Datastore.Engine = "xugu"
	cfg.Datastore.URI = uri
	cfg.Log.Level = "error"
	cfg.CheckQueryCache.Enabled = true
	cfg.CheckQueryCache.TTL = time.Minute
	cfg.CacheController.Enabled = true
	cfg.CacheController.TTL = 50 * time.Millisecond
	tests.StartServerWithExistingDatastore(t, cfg)
	client := openfgav1.NewOpenFGAServiceClient(testutils.CreateGrpcConnection(t, cfg.GRPC.Addr))
	ctx := t.Context()
	s, err := client.CreateStore(ctx, &openfgav1.CreateStoreRequest{Name: "openfga-xugu-smoke"})
	require.NoError(t, err)
	id := s.GetId()
	require.NotEmpty(t, id)
	defer func() {
		_, err := client.DeleteStore(ctx, &openfgav1.DeleteStoreRequest{StoreId: id})
		require.NoError(t, err)
	}()
	model := testutils.MustTransformDSLToProtoWithID(`model
 schema 1.1
type user
type document
 relations
  define viewer: [user]
  define conditional_viewer: [user with same_group]
condition same_group(required: string, actual: string) {
  required == actual
}`)
	m, err := client.WriteAuthorizationModel(ctx, &openfgav1.WriteAuthorizationModelRequest{StoreId: id, SchemaVersion: model.GetSchemaVersion(), TypeDefinitions: model.GetTypeDefinitions(), Conditions: model.GetConditions()})
	require.NoError(t, err)
	t.Run("assertions_overwrite", func(t *testing.T) {
		req := &openfgav1.ReadAssertionsRequest{StoreId: id, AuthorizationModelId: m.GetAuthorizationModelId()}
		for _, want := range []bool{true, false} {
			a := &openfgav1.Assertion{TupleKey: &openfgav1.AssertionTupleKey{Object: "document:审核", Relation: "viewer", User: "user:审核员"}, Expectation: want}
			_, e := client.WriteAssertions(ctx, &openfgav1.WriteAssertionsRequest{StoreId: id, AuthorizationModelId: m.GetAuthorizationModelId(), Assertions: []*openfgav1.Assertion{a}})
			require.NoError(t, e)
			read, e := client.ReadAssertions(ctx, req)
			require.NoError(t, e)
			require.Len(t, read.GetAssertions(), 1)
			got := read.GetAssertions()[0]
			require.Equal(t, want, got.GetExpectation())
			require.Equal(t, a.GetTupleKey().GetObject(), got.GetTupleKey().GetObject())
			require.Equal(t, a.GetTupleKey().GetUser(), got.GetTupleKey().GetUser())
		}
		_, e := client.WriteAssertions(ctx, &openfgav1.WriteAssertionsRequest{StoreId: id, AuthorizationModelId: m.GetAuthorizationModelId()})
		require.NoError(t, e)
		read, e := client.ReadAssertions(ctx, req)
		require.NoError(t, e)
		require.Empty(t, read.GetAssertions())
	})
	if bin := os.Getenv("XUGU_TEST_CLI"); bin != "" {
		t.Run("validate-models", func(t *testing.T) {
			childCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(childCtx, bin, "validate-models", "--datastore-engine", "xugu")
			cmd.Env = append(os.Environ(), "OPENFGA_DATASTORE_URI="+uri)
			out, e := cmd.Output()
			require.NoError(t, e)
			var rows []struct {
				Store  string  `json:"store_id"`
				Model  string  `json:"model_id"`
				Latest *bool   `json:"is_latest_model"`
				Error  *string `json:"error"`
			}
			require.NoError(t, json.Unmarshal(out, &rows))
			matches := 0
			for _, row := range rows {
				if row.Store == id && row.Model == m.GetAuthorizationModelId() {
					matches++
					require.NotNil(t, row.Latest)
					require.True(t, *row.Latest)
					require.NotNil(t, row.Error)
					require.Empty(t, *row.Error)
				}
			}
			require.Equal(t, 1, matches)
		})
	}
	k := &openfgav1.TupleKey{User: "user:reader", Relation: "viewer", Object: "document:one"}
	_, err = client.Write(ctx, &openfgav1.WriteRequest{StoreId: id, AuthorizationModelId: m.GetAuthorizationModelId(), Writes: &openfgav1.WriteRequestWrites{TupleKeys: []*openfgav1.TupleKey{k}}})
	require.NoError(t, err)
	check := func(want bool) {
		t.Helper()
		r, e := client.Check(ctx, &openfgav1.CheckRequest{StoreId: id, AuthorizationModelId: m.GetAuthorizationModelId(), TupleKey: &openfgav1.CheckRequestTupleKey{User: k.User, Relation: k.Relation, Object: k.Object}, Consistency: openfgav1.ConsistencyPreference_HIGHER_CONSISTENCY})
		require.NoError(t, e)
		require.Equal(t, want, r.GetAllowed())
	}
	lists := func(granted bool) {
		t.Helper()
		objects, err := client.ListObjects(ctx, &openfgav1.ListObjectsRequest{StoreId: id, AuthorizationModelId: m.GetAuthorizationModelId(), Type: "document", Relation: k.Relation, User: k.User, Consistency: openfgav1.ConsistencyPreference_HIGHER_CONSISTENCY})
		require.NoError(t, err)
		users, err := client.ListUsers(ctx, &openfgav1.ListUsersRequest{StoreId: id, AuthorizationModelId: m.GetAuthorizationModelId(), Object: &openfgav1.Object{Type: "document", Id: "one"}, Relation: k.Relation, UserFilters: []*openfgav1.UserTypeFilter{{Type: "user"}}, Consistency: openfgav1.ConsistencyPreference_HIGHER_CONSISTENCY})
		require.NoError(t, err)
		if !granted {
			require.Empty(t, objects.GetObjects())
			require.Empty(t, users.GetUsers())
			return
		}
		require.Equal(t, []string{k.Object}, objects.GetObjects())
		require.Len(t, users.GetUsers(), 1)
		require.Equal(t, "user", users.GetUsers()[0].GetObject().GetType())
		require.Equal(t, "reader", users.GetUsers()[0].GetObject().GetId())
	}
	t.Run("batch_rollback", func(t *testing.T) {
		candidate := &openfgav1.TupleKey{User: k.User, Relation: k.Relation, Object: "document:rollback"}
		_, err := client.Write(ctx, &openfgav1.WriteRequest{StoreId: id, AuthorizationModelId: m.GetAuthorizationModelId(), Writes: &openfgav1.WriteRequestWrites{TupleKeys: []*openfgav1.TupleKey{candidate, k}}})
		require.Error(t, err)
		result, err := client.Check(ctx, &openfgav1.CheckRequest{StoreId: id, AuthorizationModelId: m.GetAuthorizationModelId(), TupleKey: &openfgav1.CheckRequestTupleKey{User: k.User, Relation: k.Relation, Object: candidate.Object}, Consistency: openfgav1.ConsistencyPreference_HIGHER_CONSISTENCY})
		require.NoError(t, err)
		require.False(t, result.GetAllowed())
		changes, err := client.ReadChanges(ctx, &openfgav1.ReadChangesRequest{StoreId: id})
		require.NoError(t, err)
		require.Len(t, changes.GetChanges(), 1)
		require.Equal(t, k.Object, changes.Changes[0].GetTupleKey().GetObject())
		require.Equal(t, openfgav1.TupleOperation_TUPLE_OPERATION_WRITE, changes.Changes[0].Operation)
	})
	t.Run("ignored_duplicate_and_missing", func(t *testing.T) {
		_, err := client.Write(ctx, &openfgav1.WriteRequest{StoreId: id, AuthorizationModelId: m.GetAuthorizationModelId(), Writes: &openfgav1.WriteRequestWrites{OnDuplicate: "ignore", TupleKeys: []*openfgav1.TupleKey{k}}, Deletes: &openfgav1.WriteRequestDeletes{OnMissing: "ignore", TupleKeys: []*openfgav1.TupleKeyWithoutCondition{{User: k.User, Relation: k.Relation, Object: "document:absent"}}}})
		require.NoError(t, err)
		changes, err := client.ReadChanges(ctx, &openfgav1.ReadChangesRequest{StoreId: id})
		require.NoError(t, err)
		require.Len(t, changes.GetChanges(), 1)
		require.Equal(t, k.Object, changes.Changes[0].GetTupleKey().GetObject())
	})
	check(true)
	lists(true)
	_, err = client.Write(ctx, &openfgav1.WriteRequest{StoreId: id, AuthorizationModelId: m.GetAuthorizationModelId(), Deletes: &openfgav1.WriteRequestDeletes{TupleKeys: []*openfgav1.TupleKeyWithoutCondition{{User: k.User, Relation: k.Relation, Object: k.Object}}}})
	require.NoError(t, err)
	check(false)
	lists(false)
	changes, err := client.ReadChanges(ctx, &openfgav1.ReadChangesRequest{StoreId: id})
	require.NoError(t, err)
	require.Len(t, changes.GetChanges(), 2)
	require.Equal(t, openfgav1.TupleOperation_TUPLE_OPERATION_WRITE, changes.Changes[0].Operation)
	require.Equal(t, openfgav1.TupleOperation_TUPLE_OPERATION_DELETE, changes.Changes[1].Operation)
	t.Run("changelog_pagination", func(t *testing.T) {
		var token string
		for _, want := range []openfgav1.TupleOperation{openfgav1.TupleOperation_TUPLE_OPERATION_WRITE, openfgav1.TupleOperation_TUPLE_OPERATION_DELETE} {
			page, e := client.ReadChanges(ctx, &openfgav1.ReadChangesRequest{StoreId: id, Type: "document", PageSize: wrapperspb.Int32(1), ContinuationToken: token})
			require.NoError(t, e)
			require.Len(t, page.GetChanges(), 1)
			require.Equal(t, want, page.GetChanges()[0].GetOperation())
			require.Equal(t, k.Object, page.GetChanges()[0].GetTupleKey().GetObject())
			require.NotEmpty(t, page.GetContinuationToken())
			require.NotEqual(t, token, page.GetContinuationToken())
			token = page.GetContinuationToken()
		}
		end, e := client.ReadChanges(ctx, &openfgav1.ReadChangesRequest{StoreId: id, Type: "document", PageSize: wrapperspb.Int32(1), ContinuationToken: token})
		require.NoError(t, e)
		require.Empty(t, end.GetChanges())
		require.Equal(t, token, end.GetContinuationToken())
	})
	t.Run("cached_revocation", func(t *testing.T) {
		counter := func(name string) float64 {
			t.Helper()
			families, err := prometheus.DefaultGatherer.Gather()
			require.NoError(t, err)
			for _, f := range families {
				if f.GetName() == name {
					return f.GetMetric()[0].GetCounter().GetValue()
				}
			}
			t.Fatalf("missing counter %s", name)
			return 0
		}
		// Start early in a database second; otherwise a run crossing the boundary
		// exercises ordinary invalidation, not the same-second regression.
		diagnostic, e := sql.Open("xugu", uri)
		require.NoError(t, e)
		defer diagnostic.Close()
		deadline := time.Now().Add(3 * time.Second)
		for {
			var us int64
			e = diagnostic.QueryRowContext(ctx, "SELECT CAST(UNIX_TIMESTAMP(UTC_TIMESTAMP(6))*1000 AS BIGINT) FROM dual").Scan(&us)
			require.NoError(t, e)
			if us%1000000 < 100000 {
				break
			}
			require.True(t, time.Now().Before(deadline), "could not align with database clock")
			time.Sleep(15 * time.Millisecond)
		}
		obj := "document:cache-test"
		key := &openfgav1.TupleKey{User: k.User, Relation: k.Relation, Object: obj}
		req := &openfgav1.CheckRequest{StoreId: id, AuthorizationModelId: m.GetAuthorizationModelId(), TupleKey: &openfgav1.CheckRequestTupleKey{User: k.User, Relation: k.Relation, Object: obj}, Consistency: openfgav1.ConsistencyPreference_MINIMIZE_LATENCY}
		_, err := client.Write(ctx, &openfgav1.WriteRequest{StoreId: id, AuthorizationModelId: m.GetAuthorizationModelId(), Writes: &openfgav1.WriteRequestWrites{TupleKeys: []*openfgav1.TupleKey{key}}})
		require.NoError(t, err)
		start := time.Now()
		observed, err := client.ReadChanges(ctx, &openfgav1.ReadChangesRequest{StoreId: id})
		require.NoError(t, err)
		latest := observed.GetChanges()[len(observed.GetChanges())-1]
		t.Logf("last change %s UTC, app %s UTC, timestamp delta %v", latest.GetTimestamp().AsTime().UTC(), start.UTC(), latest.GetTimestamp().AsTime().Sub(start))
		for _, expr := range []string{"CAST(inserted_at AS VARCHAR(80))", "EXTRACT(SECOND FROM inserted_at)", "UNIX_TIMESTAMP(inserted_at)", "UNIX_TIMESTAMP(CURRENT_TIMESTAMP)", "EXTRACT(SECOND FROM UTC_TIMESTAMP(6))"} {
			var value string
			e = diagnostic.QueryRowContext(ctx, "SELECT "+expr+" FROM OPENFGA_CHANGELOG WHERE store=? AND object_id=? AND relation=? AND _user=? AND operation=?", id, "cache-test", k.Relation, k.User, int32(openfgav1.TupleOperation_TUPLE_OPERATION_WRITE)).Scan(&value)
			t.Logf("smoke row %s=%q (err=%v)", expr, value, e)
		}
		hit := counter("openfga_check_cache_hit_count")
		require.Eventually(t, func() bool {
			r, e := client.Check(ctx, req)
			return e == nil && r.GetAllowed() && counter("openfga_check_cache_hit_count") > hit
		}, 3*time.Second, 10*time.Millisecond)
		invalid := counter("openfga_check_cache_invalid_hit_count")
		_, err = client.Write(ctx, &openfgav1.WriteRequest{StoreId: id, AuthorizationModelId: m.GetAuthorizationModelId(), Deletes: &openfgav1.WriteRequestDeletes{TupleKeys: []*openfgav1.TupleKeyWithoutCondition{{User: k.User, Relation: k.Relation, Object: obj}}}})
		require.NoError(t, err)
		require.Eventually(t, func() bool {
			r, e := client.Check(ctx, req)
			return e == nil && !r.GetAllowed() && counter("openfga_check_cache_invalid_hit_count") > invalid
		}, 3*time.Second, 10*time.Millisecond)
		require.Less(t, time.Since(start), cfg.CheckQueryCache.TTL)
		post, e := client.ReadChanges(ctx, &openfgav1.ReadChangesRequest{StoreId: id})
		require.NoError(t, e)
		last := post.GetChanges()[len(post.GetChanges())-1]
		require.Equal(t, obj, last.GetTupleKey().GetObject())
		require.Equal(t, openfgav1.TupleOperation_TUPLE_OPERATION_DELETE, last.GetOperation())
		require.True(t, last.GetTimestamp().AsTime().After(latest.GetTimestamp().AsTime()))
		require.Equal(t, latest.GetTimestamp().GetSeconds(), last.GetTimestamp().GetSeconds(), "grant and revoke must fall in the same database second")
		t.Logf("database grant=%s revoke=%s", latest.GetTimestamp().AsTime(), last.GetTimestamp().AsTime())
	})
	t.Run("condition_context", func(t *testing.T) {
		stored, e := structpb.NewStruct(map[string]any{"required": "甲组"})
		require.NoError(t, e)
		conditional := &openfgav1.TupleKey{User: k.User, Relation: "conditional_viewer", Object: "document:条件", Condition: &openfgav1.RelationshipCondition{Name: "same_group", Context: stored}}
		_, e = client.Write(ctx, &openfgav1.WriteRequest{StoreId: id, AuthorizationModelId: m.GetAuthorizationModelId(), Writes: &openfgav1.WriteRequestWrites{TupleKeys: []*openfgav1.TupleKey{conditional}}})
		require.NoError(t, e)
		defer func() {
			_, err := client.Write(ctx, &openfgav1.WriteRequest{StoreId: id, AuthorizationModelId: m.GetAuthorizationModelId(), Deletes: &openfgav1.WriteRequestDeletes{TupleKeys: []*openfgav1.TupleKeyWithoutCondition{{User: conditional.User, Relation: conditional.Relation, Object: conditional.Object}}}})
			require.NoError(t, err)
		}()
		t.Run("duplicate_condition_conflict", func(t *testing.T) {
			before, e := client.ReadChanges(ctx, &openfgav1.ReadChangesRequest{StoreId: id})
			require.NoError(t, e)
			different, e := structpb.NewStruct(map[string]any{"required": "乙组"})
			require.NoError(t, e)
			other := &openfgav1.TupleKey{User: conditional.User, Relation: conditional.Relation, Object: conditional.Object, Condition: &openfgav1.RelationshipCondition{Name: "same_group", Context: different}}
			_, e = client.Write(ctx, &openfgav1.WriteRequest{StoreId: id, AuthorizationModelId: m.GetAuthorizationModelId(), Writes: &openfgav1.WriteRequestWrites{OnDuplicate: "ignore", TupleKeys: []*openfgav1.TupleKey{other}}})
			require.Equal(t, codes.Aborted, status.Code(e))
			require.ErrorContains(t, e, "different condition")
			after, e := client.ReadChanges(ctx, &openfgav1.ReadChangesRequest{StoreId: id})
			require.NoError(t, e)
			require.Len(t, after.GetChanges(), len(before.GetChanges()))
		})
		for _, tc := range []struct {
			actual string
			want   bool
		}{{"甲组", true}, {"乙组", false}} {
			inputs, err := structpb.NewStruct(map[string]any{"actual": tc.actual})
			require.NoError(t, err)
			res, err := client.Check(ctx, &openfgav1.CheckRequest{StoreId: id, AuthorizationModelId: m.GetAuthorizationModelId(), TupleKey: &openfgav1.CheckRequestTupleKey{User: conditional.User, Relation: conditional.Relation, Object: conditional.Object}, Context: inputs, Consistency: openfgav1.ConsistencyPreference_HIGHER_CONSISTENCY})
			require.NoError(t, err)
			require.Equal(t, tc.want, res.GetAllowed())
		}
	})
}
