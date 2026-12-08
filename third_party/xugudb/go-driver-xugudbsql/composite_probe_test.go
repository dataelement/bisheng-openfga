//go:build linux && cgo && xugu_probe

package xugusql

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"testing"
	"time"
)

// Verifies the query shape and lock lifetime across two transactions. Only the table
// successfully created by this invocation is ever used or dropped.
func TestCompositeReadForUpdate(t *testing.T) {
	if os.Getenv("XUGU_TEST_CREATE_PROBE") != "1" {
		t.Skip("requires disposable OpenFGA probe table")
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
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var nonce [8]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	table := "BISHENG.OPENFGA_KEY_" + hex.EncodeToString(nonce[:])
	if _, err = db.ExecContext(ctx, "CREATE TABLE "+table+" (store VARCHAR(26), object_type VARCHAR(64), object_id VARCHAR(128), relation VARCHAR(50), _user VARCHAR(256), user_type VARCHAR(7), PRIMARY KEY (store,object_type,object_id,relation,_user))"); err != nil {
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
	const id = "Doc:中文🎉"
	if _, err = db.ExecContext(ctx, "INSERT INTO "+table+" VALUES (?,?,?,?,?,?)", "s", "doc", id, "reader", "user:甲", "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO "+table+" VALUES (?,?,?,?,?,?)", "s", "doc", id, "reader", "user:甲", "user"); err == nil {
		t.Fatal("duplicate key accepted")
	} else {
		t.Logf("duplicate key rejected: %v", err)
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var got string
	var storedUser string
	if err := tx.QueryRowContext(ctx, "SELECT object_id,_user FROM "+table).Scan(&got, &storedUser); err != nil {
		t.Fatal(err)
	}
	if got != id || storedUser != "user:甲" {
		t.Fatalf("stored values got %q %q; expected %q and user:甲", got, storedUser, id)
	}
	// Compare the identical projection and parameters on one physical connection.
	// Log column names (not row contents) before Scan so an extra backend
	// column is distinguishable from a binding failure or a missing row.
	point := "SELECT object_id FROM " + table + " WHERE store=? AND object_type=? AND object_id=? AND relation=? AND _user=? AND user_type=?"
	for _, suffix := range []string{"", " FOR UPDATE"} {
		rows, err := tx.QueryContext(ctx, point+suffix, "s", "doc", id, "reader", "user:甲", "user")
		if err != nil {
			t.Fatal(err)
		}
		cols, err := rows.Columns()
		if err != nil {
			rows.Close()
			t.Fatal(err)
		}
		t.Logf("point query %q columns=%v", suffix, cols)
		if !rows.Next() {
			err := rows.Err()
			rows.Close()
			t.Fatalf("point query %q missing row (error=%v)", suffix, err)
		}
		if suffix != "" && len(cols) == 2 && cols[1] == "ROWID" {
			var lockRowID any
			err = rows.Scan(&got, &lockRowID)
		} else {
			err = rows.Scan(&got)
		}
		closeErr := rows.Close()
		if err != nil || closeErr != nil || got != id {
			t.Errorf("point query %q: scan=%v close=%v correctID=%t", suffix, err, closeErr, got == id)
		}
	}
	// Match the complete composite key using grouped scalar predicates. The
	// native driver exposes an additional ROWID on the locking SELECT.
	const key = "(object_type=? AND object_id=? AND relation=? AND _user=? AND user_type=?)"
	var rowID any
	if err := tx.QueryRowContext(ctx, "SELECT object_id FROM "+table+" WHERE store=? AND ("+key+" OR "+key+") FOR UPDATE", "s", "doc", "absent", "reader", "user:乙", "user", "doc", id, "reader", "user:甲", "user").Scan(&got, &rowID); err != nil {
		t.Fatal(err)
	}
	if got != id {
		t.Fatalf("object_id got %q want %q", got, id)
	}
	// Issue the competitor's request while the first transaction is active;
	// release explicitly, well before the holder's context can expire.
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	b, err := conn.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Rollback()
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		close(started)
		var otherID string
		var otherRowID any
		e := b.QueryRowContext(ctx, point+" FOR UPDATE", "s", "doc", id, "reader", "user:甲", "user").Scan(&otherID, &otherRowID)
		if e == nil && otherID != id {
			e = fmt.Errorf("competitor read unexpected ID %q", otherID)
		}
		done <- e
	}()
	<-started
	select {
	case e := <-done:
		t.Fatalf("competitor returned before explicit release: %v", e)
	case <-time.After(250 * time.Millisecond):
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-done:
		if e != nil {
			t.Fatalf("competitor after release: %v", e)
		}
	case <-ctx.Done():
		t.Fatal("competitor did not finish after release")
	}

}
