//go:build linux && cgo && xugu && xugu_integration && (amd64 || arm64)

package xuguintegration_test

import (
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/oklog/ulid/v2"
	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/openfga/openfga/pkg/storage"
	"github.com/openfga/openfga/pkg/storage/sqlcommon"
	"github.com/openfga/openfga/pkg/storage/storagewrappers"
	"github.com/openfga/openfga/pkg/storage/xugu"
	"github.com/stretchr/testify/require"
)

// Run only against a migrated, explicitly authorized fixture. Bound all reads
// and writes to a newly allocated store; do not enumerate the shared schema.
func TestXuguReverseOrder(t *testing.T) {
	if os.Getenv("XUGU_SMOKE") != "1" {
		t.Skip("requires explicit smoke-test opt-in")
	}
	uri := os.Getenv("XUGU_TEST_DSN")
	if uri == "" {
		t.Fatal("missing XUGU_TEST_DSN")
	}
	ctx := t.Context()
	ds, err := xugu.New(uri, sqlcommon.NewConfig())
	require.NoError(t, err)
	defer ds.Close()
	id := ulid.Make().String()
	_, err = ds.CreateStore(ctx, &openfgav1.Store{Id: id, Name: "openfga-sort-smoke"})
	require.NoError(t, err)
	defer func() { require.NoError(t, ds.DeleteStore(ctx, id)) }()
	values := []string{"中", "a", "B", "A", "乙", "é", "doc_1", "doc-1", "🎉"}
	var writes storage.Writes
	var deletes storage.Deletes
	for _, v := range values {
		writes = append(writes, &openfgav1.TupleKey{Object: "doc:" + v, Relation: "viewer", User: "user:one"})
		deletes = append(deletes, &openfgav1.TupleKeyWithoutCondition{Object: "doc:" + v, Relation: "viewer", User: "user:one"})
	}
	require.NoError(t, ds.Write(ctx, id, nil, writes))
	defer func() { require.NoError(t, ds.Write(ctx, id, deletes, nil)) }()
	iter, err := ds.ReadStartingWithUser(ctx, id, storage.ReadStartingWithUserFilter{ObjectType: "doc", Relation: "viewer", UserFilter: []*openfgav1.ObjectRelation{{Object: "user:one"}}}, storage.ReadStartingWithUserOptions{WithResultsSortedAscending: true})
	require.NoError(t, err)
	defer iter.Stop()
	var got []string
	for {
		v, e := iter.Next(ctx)
		if errors.Is(e, storage.ErrIteratorDone) {
			break
		}
		require.NoError(t, e)
		got = append(got, v.GetKey().GetObject())
	}
	want := make([]string, len(values))
	for i, v := range values {
		want[i] = "doc:" + v
	}
	slices.Sort(want)
	require.Equal(t, want, got)
	t.Run("read_page_cursor", func(t *testing.T) {
		var cursor string
		var objects []string
		for pageNo := 0; pageNo < 3; pageNo++ {
			page, next, err := ds.ReadPage(ctx, id, storage.ReadFilter{Relation: "viewer", User: "user:one"}, storage.ReadPageOptions{Pagination: storage.PaginationOptions{PageSize: 4, From: cursor}})
			require.NoError(t, err)
			if pageNo < 2 {
				require.Len(t, page, 4)
				require.NotEmpty(t, next)
				require.NotEqual(t, cursor, next)
			} else {
				require.Len(t, page, 1)
				require.Empty(t, next)
			}
			for _, row := range page {
				objects = append(objects, row.GetKey().GetObject())
			}
			cursor = next
		}
		slices.Sort(objects)
		require.Equal(t, want, objects)
	})
	t.Run("merge_contextual", func(t *testing.T) {
		var contextual []*openfgav1.TupleKey
		mergedWant := slices.Clone(want)
		for _, suffix := range []string{"Z", "doc.1", "丙", "😃"} {
			object := "doc:" + suffix
			contextual = append(contextual, &openfgav1.TupleKey{Object: object, Relation: "viewer", User: "user:one"})
			mergedWant = append(mergedWant, object)
		}
		contextual = append(contextual, &openfgav1.TupleKey{Object: "doc:excluded", Relation: "viewer", User: "user:two"})
		slices.Sort(mergedWant)
		reader := storagewrappers.NewCombinedTupleReader(ds, contextual)
		it, e := reader.ReadStartingWithUser(ctx, id, storage.ReadStartingWithUserFilter{ObjectType: "doc", Relation: "viewer", UserFilter: []*openfgav1.ObjectRelation{{Object: "user:one"}}}, storage.ReadStartingWithUserOptions{WithResultsSortedAscending: true})
		require.NoError(t, e)
		defer it.Stop()
		var actual []string
		for {
			v, e := it.Next(ctx)
			if errors.Is(e, storage.ErrIteratorDone) {
				break
			}
			require.NoError(t, e)
			actual = append(actual, v.GetKey().GetObject())
		}
		require.Equal(t, mergedWant, actual)
	})
}
