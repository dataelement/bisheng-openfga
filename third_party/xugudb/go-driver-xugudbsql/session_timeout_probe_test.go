//go:build linux && cgo && xugu_probe

package xugusql

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestSessionTimeoutAttributeProbe determines whether XGC_SetAttr accepts a
// data-transfer timeout on the numbering gap left between 9 (LOB descriptor)
// and 11 (auto commit) in xugusql.h.
//
// The official XGCI documents XGCI_ATTR_SESS_TIMEOUT, so the question is
// whether the XGC SDK exposes the same capability under that gap.
//
// This is a probe, not acceptance evidence: it needs an explicit opt-in and a
// live session, and it only reads and sets connection attributes. Whether an
// accepted value actually bounds a stalled read is a separate question, because
// an attribute can be stored without ever being applied to the socket.
//
// The native connection is reached through the driver's own connector because
// the driver does not implement driver.RawConn. cgo lives in
// session_timeout_probe.go, since Go rejects import "C" in test files.
func TestSessionTimeoutAttributeProbe(t *testing.T) {
	if os.Getenv("XUGU_TEST_CREATE_PROBE") != "1" {
		t.Skip("requires probe opt-in")
	}
	dsn := os.Getenv("XUGU_TEST_DSN")
	if dsn == "" {
		t.Fatal("missing XUGU_TEST_DSN")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	raw, err := (&connector{dsn: dsn}).Connect(ctx)
	if err != nil {
		t.Fatalf("connect failed: %v", err)
	}
	defer func() { _ = raw.Close() }()

	c, ok := raw.(*xugusqlConn)
	if !ok {
		t.Fatal("unexpected driver connection type")
	}

	const want int32 = 5
	report := ProbeSessionTimeoutAttribute(c, want)
	t.Logf("GetAttr(%d) before set: value=%d readable=%t diag=%q",
		XGCSuspectedTimeoutAttr, report.BeforeValue, report.BeforeReadable, report.BeforeDiag)
	t.Logf("SetAttr(%d, %d) returned %d diag=%q",
		XGCSuspectedTimeoutAttr, want, report.SetReturn, report.SetDiag)
	if report.SetReturn >= 0 {
		t.Logf("GetAttr(%d) after set: value=%d readable=%t stored=%t",
			XGCSuspectedTimeoutAttr, report.AfterValue, report.AfterReadable, report.Stored)
	}

	// Neither outcome fails the run: "unsupported" is a valid answer. Record the
	// observed codes in the feature task log before concluding anything, and
	// treat an accepted value as unproven until a stalled read is shown to end.
	t.Log("probe finished; this alone does not prove a stalled read is bounded")
}
