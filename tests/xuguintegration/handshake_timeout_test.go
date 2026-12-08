//go:build linux && cgo && xugu && xugu_integration && (amd64 || arm64)

package xuguintegration_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/openfga/openfga/pkg/storage/migrate"
)

// TestXuguHandshakeTimeout verifies the migrate CLI connection budget against a
// peer that accepts TCP and then sends nothing. It runs independently of a live
// fixture.
//
// What this proves: the caller returns a budget error within the configured
// budget plus scheduling tolerance, and therefore never reaches DDL. What it
// does NOT prove: that the native handshake stopped. The SDK has no interruption
// primitive, so the abandoned socket and thread are reclaimed only when the
// process exits. A watchdog kill would be an automated failure; this test
// requires the child to exit on its own, and to say so with the budget error.
func TestXuguHandshakeTimeout(t *testing.T) {
	const child = "OPENFGA_HANDSHAKE_TEST_PORT"
	if port := os.Getenv(child); port != "" {
		err := migrate.RunMigrations(migrate.MigrationConfig{Engine: "xugu", URI: fmt.Sprintf("IP=127.0.0.1;Port=%s;DB=PROBE;User=probe;PWD=dummy", port), Timeout: 3 * time.Second})
		if err == nil {
			t.Fatal("migration succeeded against an unresponsive peer")
		}
		// Report which class of error ended the run; the parent asserts on this.
		if errors.Is(err, migrate.ErrXuguConnectBudget) {
			fmt.Println("migration returned a budget error")
			return
		}
		fmt.Printf("migration returned an unexpected error: %v\n", err)
		return
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, e := ln.Accept()
		if e == nil {
			accepted <- c
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestXuguHandshakeTimeout$", "-test.v")
	cmd.Env = []string{child + "=" + fmt.Sprint(ln.Addr().(*net.TCPAddr).Port), "LD_LIBRARY_PATH=" + os.Getenv("LD_LIBRARY_PATH")}
	start := time.Now()
	out, err := cmd.CombinedOutput()
	elapsed := time.Since(start)
	select {
	case c := <-accepted:
		c.Close()
	default:
		t.Fatal("child did not reach the handshake")
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatalf("watchdog killed migration after %v; connection budget was 3s", elapsed)
	}
	if err != nil {
		t.Fatalf("child exited unsuccessfully without reporting a budget error: elapsed=%v err=%v output=%q", elapsed, err, out)
	}
	if !bytes.Contains(out, []byte("migration returned a budget error")) {
		t.Fatalf("child did not end with the budget error: elapsed=%v output=%q", elapsed, out)
	}
	if elapsed > 4*time.Second {
		t.Fatalf("budget not honoured: elapsed=%v, budget 3s with 1s tolerance", elapsed)
	}
	t.Logf("budget honoured in %v; the native handshake was abandoned, not cancelled", elapsed)
}
