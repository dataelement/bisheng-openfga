//go:build linux && cgo

package xugusql

import (
	"context"
	"errors"
	"testing"
)

func TestCancelledConnectSkipsHandshake(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := &connector{dsn: "IP=127.0.0.1;Port=1;DB=unused"}
	conn, err := c.Connect(ctx)
	if conn != nil {
		conn.Close()
		t.Fatal("unexpected connection")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want cancellation before handshake, got %v", err)
	}
}

func TestCancelledExecDoesNotRequestRetry(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// An invalid handle would request a database/sql retry if execution got that far.
	c := &xugusqlConn{invalid: true}
	_, err := c.ExecContext(ctx, "unused", nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want cancellation before execution, got %v", err)
	}
}
