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

func TestReadCommittedVisibility(t *testing.T) {
	if os.Getenv("XUGU_TEST_CREATE_PROBE") != "1" {
		t.Skip("requires isolated OpenFGA probe table")
	}
	dsn := os.Getenv("XUGU_TEST_DSN")
	if dsn == "" {
		t.Fatal("missing XUGU_TEST_DSN")
	}
	db, err := sql.Open("xugu", dsn)
	if err != nil {
		t.Fatal("open failed")
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	table := "BISHENG.OPENFGA_TX_" + hex.EncodeToString(nonce[:])
	if _, err := db.ExecContext(ctx, "CREATE TABLE "+table+" (n INTEGER PRIMARY KEY, v INTEGER)"); err != nil {
		t.Fatal(err)
	}
	t.Log("created", table)
	defer func() {
		if _, err := db.Exec("DROP TABLE " + table); err != nil {
			t.Errorf("cleanup %s: %v", table, err)
		} else {
			t.Log("removed", table)
		}
	}()
	if _, err := db.ExecContext(ctx, "INSERT INTO "+table+" (n,v) VALUES (1, 10)"); err != nil {
		t.Fatal(err)
	}
	a, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	opts := &sql.TxOptions{Isolation: sql.LevelReadCommitted}
	reader, err := a.BeginTx(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Rollback()
	check := func(want int) {
		t.Helper()
		var got int
		if err := reader.QueryRowContext(ctx, "SELECT v FROM "+table+" WHERE n=1").Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("read %d, want %d", got, want)
		}
	}
	check(10)
	writer, err := b.BeginTx(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback()
	if _, err := writer.ExecContext(ctx, "UPDATE "+table+" SET v=20 WHERE n=1"); err != nil {
		t.Fatal(err)
	}
	check(10)
	if err := writer.Commit(); err != nil {
		t.Fatal(err)
	}
	check(20)
}
