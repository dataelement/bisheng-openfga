//go:build linux && cgo && xugu_probe

package xugusql

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"os"
	"testing"
	"time"
)

// Opt-in integration probe: creates a uniquely named OpenFGA test table and
// only registers cleanup after a successful, non-conditional CREATE.
func TestBlobRoundTrip(t *testing.T) {
	dsn := os.Getenv("XUGU_TEST_DSN")
	if dsn == "" {
		t.Fatal("missing XUGU_TEST_DSN")
	}
	db, err := sql.Open("xugu", dsn)
	if err != nil {
		t.Fatal("open failed")
	}
	defer db.Close()
	if os.Getenv("XUGU_TEST_CREATE_PROBE") != "1" {
		t.Skip("temporary OpenFGA test table not enabled")
	}
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	table := "BISHENG.OPENFGA_P_" + hex.EncodeToString(nonce[:])
	if _, err := db.Exec("CREATE TABLE " + table + " (n INTEGER PRIMARY KEY, v BLOB)"); err != nil {
		t.Fatal(err)
	}
	t.Logf("created %s", table)
	defer func() {
		if _, err := db.Exec("DROP TABLE " + table); err != nil {
			t.Errorf("cleanup failed for %s: %v", table, err)
		} else {
			t.Logf("removed %s", table)
		}
	}()
	for idx, tc := range []struct {
		name  string
		input any
		want  []byte
	}{{"nil", nil, nil}, {"typed_nil", []byte(nil), nil}, {"empty", []byte{}, []byte{}}, {"binary", []byte{0, 17, 255, 0}, []byte{0, 17, 255, 0}}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			var got []byte
			if _, err := db.ExecContext(ctx, "INSERT INTO "+table+" (n,v) VALUES (?,?)", idx, tc.input); err != nil {
				t.Fatal(err)
			}
			if err := db.QueryRowContext(ctx, "SELECT v FROM "+table+" WHERE n=?", idx).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if (got == nil) != (tc.want == nil) || !bytes.Equal(got, tc.want) {
				t.Fatalf("got %x (null=%t), want %x (null=%t)", got, got == nil, tc.want, tc.want == nil)
			}
		})
	}
}
