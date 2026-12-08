//go:build linux && cgo

package xugusql

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

// Package initialization happens before tests; run in a fresh process whose
// requested time zone is known rather than changing this process's time.Local.
func TestRegistrationPreservesTimezone(t *testing.T) {
	const child = "XUGU_TZ_TEST_CHILD"
	if os.Getenv(child) == "1" {
		if got := time.Now().Location().String(); got != "UTC" {
			t.Fatalf("TZ=UTC but time.Local=%s", got)
		}
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestRegistrationPreservesTimezone$")
	cmd.Env = append(os.Environ(), "TZ=UTC", child+"=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
}
