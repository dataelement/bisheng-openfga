package xugu

import (
	"database/sql"
	"testing"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/openfga/openfga/assets"
	"github.com/openfga/openfga/pkg/storage/sqlcommon"
	storagetest "github.com/openfga/openfga/pkg/storage/test"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func TestModelNamespaceIsolation(t *testing.T) {
	ctx := t.Context()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.ExecContext(ctx, `CREATE TABLE authorization_model (sentinel TEXT); INSERT INTO authorization_model VALUES ('unchanged')`)
	require.NoError(t, err)
	ddl, err := assets.EmbedMigrations.ReadFile(assets.XuguBaseline)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(ddl))
	require.NoError(t, err)
	ds, err := NewWithDB(db, sqlcommon.NewConfig())
	require.NoError(t, err)
	t.Cleanup(ds.Close)
	storagetest.WriteAndReadAuthorizationModelTest(t, ds)
	storagetest.ReadAuthorizationModelsTest(t, ds)
	storagetest.FindLatestAuthorizationModelTest(t, ds)
	var preserved string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT sentinel FROM authorization_model").Scan(&preserved))
	require.Equal(t, "unchanged", preserved)
}

func TestAssertionNamespaceIsolation(t *testing.T) {
	ctx := t.Context()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	_, err = db.ExecContext(ctx, `CREATE TABLE assertion (sentinel TEXT); INSERT INTO assertion VALUES ('unchanged')`)
	require.NoError(t, err)
	ddl, err := assets.EmbedMigrations.ReadFile(assets.XuguBaseline)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(ddl))
	require.NoError(t, err)
	ds, err := NewWithDB(db, sqlcommon.NewConfig())
	require.NoError(t, err)
	t.Cleanup(ds.Close)
	storagetest.AssertionsTest(t, ds)
	var preserved string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT sentinel FROM assertion").Scan(&preserved))
	require.Equal(t, "unchanged", preserved)
}

// Exercise actual store CRUD with a same-named third-party table. SQLite is
// used only to verify the SQL namespace boundary, not Xugu driver behavior.
func TestStoreCRUDNeverUsesUnprefixedStore(t *testing.T) {
	ctx := t.Context()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	defer db.Close()
	_, err = db.ExecContext(ctx, `CREATE TABLE store (sentinel TEXT); INSERT INTO store VALUES ('unchanged')`)
	require.NoError(t, err)
	ddl, err := assets.EmbedMigrations.ReadFile(assets.XuguBaseline)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(ddl))
	require.NoError(t, err)
	ds, err := NewWithDB(db, sqlcommon.NewConfig())
	require.NoError(t, err)
	defer ds.Close()
	st, err := ds.CreateStore(ctx, &openfgav1.Store{Id: "test-store", Name: "prefix test"})
	require.NoError(t, err)
	require.Equal(t, "test-store", st.GetId())
	read, err := ds.GetStore(ctx, st.GetId())
	require.NoError(t, err)
	require.Equal(t, "prefix test", read.GetName())
	require.NoError(t, ds.DeleteStore(ctx, st.GetId()))
	var preserved string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT sentinel FROM store").Scan(&preserved))
	require.Equal(t, "unchanged", preserved)
}
