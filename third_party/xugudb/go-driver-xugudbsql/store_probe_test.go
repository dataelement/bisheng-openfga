//go:build linux && cgo && xugu_probe

package xugusql

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"os"
	"testing"
	"time"
)

// TestStoreReadAfterInsert touches one newly generated key, then rolls back.
func TestStoreReadAfterInsert(t *testing.T) {
	if os.Getenv("XUGU_SMOKE") != "1" {
		t.Skip("requires migrated OpenFGA smoke fixture")
	}
	db, e := sql.Open("xugu", os.Getenv("XUGU_TEST_DSN"))
	if e != nil {
		t.Fatal("open failed")
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	tx, e := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()
	var nonce [13]byte
	if _, e = rand.Read(nonce[:]); e != nil {
		t.Fatal(e)
	}
	id := hex.EncodeToString(nonce[:])
	r, e := tx.ExecContext(ctx, "INSERT INTO OPENFGA_STORE (id,name,created_at,updated_at,deleted_at) VALUES (?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,NULL)", id, "openfga-probe")
	if e != nil {
		t.Fatal(e)
	}
	n, e := r.RowsAffected()
	t.Logf("insert affected=%d err=%v", n, e)
	for _, q := range []string{"SELECT COUNT(*) FROM OPENFGA_STORE WHERE id=?", "SELECT COUNT(*) FROM OPENFGA_STORE WHERE id=? AND deleted_at IS NULL", "SELECT id FROM OPENFGA_STORE WHERE id=?"} {
		var got string
		e := tx.QueryRowContext(ctx, q, id).Scan(&got)
		t.Logf("%s -> %q, %v", q, got, e)
	}
	var gotID, name string
	var created, updated time.Time
	if e := tx.QueryRowContext(ctx, "SELECT id,name,created_at,updated_at FROM OPENFGA_STORE WHERE id=? AND deleted_at IS NULL", id).Scan(&gotID, &name, &created, &updated); e != nil {
		t.Fatal(e)
	}
	if gotID != id {
		t.Fatal("unexpected id")
	}
}
