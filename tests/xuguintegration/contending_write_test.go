//go:build linux && cgo && xugu && xugu_integration && (amd64 || arm64)

package xuguintegration_test

import (
	"errors"
	"os"
	"testing"

	"github.com/oklog/ulid/v2"
	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/openfga/openfga/pkg/storage"
	"github.com/openfga/openfga/pkg/storage/sqlcommon"
	"github.com/openfga/openfga/pkg/storage/xugu"
	"github.com/stretchr/testify/require"
)

// Two independent connection pools write the same initially absent relationship.
func TestXuguConcurrentInsert(t *testing.T) {
	if os.Getenv("XUGU_SMOKE") != "1" {
		t.Skip("requires opt-in")
	}
	uri := os.Getenv("XUGU_TEST_DSN")
	if uri == "" {
		t.Fatal("missing test DSN")
	}
	ctx := t.Context()
	a, e := xugu.New(uri, sqlcommon.NewConfig())
	require.NoError(t, e)
	defer a.Close()
	b, e := xugu.New(uri, sqlcommon.NewConfig())
	require.NoError(t, e)
	defer b.Close()
	id := ulid.Make().String()
	_, e = a.CreateStore(ctx, &openfgav1.Store{Id: id, Name: "openfga-concurrent-smoke"})
	require.NoError(t, e)
	defer func() { require.NoError(t, a.DeleteStore(ctx, id)) }()
	k := &openfgav1.TupleKey{User: "user:one", Relation: "reader", Object: "doc:concurrent"}
	start := make(chan struct{})
	done := make(chan error, 2)
	for _, ds := range []*xugu.Datastore{a, b} {
		go func(d *xugu.Datastore) { <-start; done <- d.Write(ctx, id, nil, storage.Writes{k}) }(ds)
	}
	close(start)
	var successes int
	var loser error
	for i := 0; i < 2; i++ {
		if e := <-done; e == nil {
			successes++
		} else {
			loser = e
		}
	}
	if successes > 0 {
		defer func() {
			require.NoError(t, a.Write(ctx, id, storage.Deletes{&openfgav1.TupleKeyWithoutCondition{User: k.User, Relation: k.Relation, Object: k.Object}}, nil))
		}()
	}
	require.Equal(t, 1, successes)
	require.True(t, errors.Is(loser, storage.ErrWriteConflictOnInsert) || errors.Is(loser, storage.ErrInvalidWriteInput), "unexpected losing write error: %v", loser)
	t.Logf("lost at insert: %t", errors.Is(loser, storage.ErrWriteConflictOnInsert))
	page, token, e := a.ReadPage(ctx, id, storage.ReadFilter{}, storage.ReadPageOptions{Pagination: storage.PaginationOptions{PageSize: 2}})
	require.NoError(t, e)
	require.Empty(t, token)
	require.Len(t, page, 1)
	require.Equal(t, k.Object, page[0].GetKey().GetObject())
	changes, _, e := b.ReadChanges(ctx, id, storage.ReadChangesFilter{}, storage.ReadChangesOptions{})
	require.NoError(t, e)
	require.Len(t, changes, 1)
	require.Equal(t, openfgav1.TupleOperation_TUPLE_OPERATION_WRITE, changes[0].GetOperation())
	require.Equal(t, k.Object, changes[0].GetTupleKey().GetObject())
}
