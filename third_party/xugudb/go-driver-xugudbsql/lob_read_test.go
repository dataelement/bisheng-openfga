//go:build linux && cgo

package xugusql

import (
	"errors"
	"testing"
)

func TestReadLOBPayload(t *testing.T) {
	fail := errors.New("native read failed")
	for _, tc := range []struct {
		name  string
		n     int
		fail  bool
		calls int
		ok    bool
	}{{"negative", -1, false, 0, false}, {"empty", 0, false, 0, true}, {"error", 2, true, 1, false}, {"binary", 2, false, 1, true}} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			b, err := readLOBPayload(tc.n, func(buf []byte) error {
				calls++
				buf[1] = 255
				if tc.fail {
					return fail
				}
				return nil
			})
			if calls != tc.calls || (err == nil) != tc.ok || (err != nil && b != nil) || (tc.ok && (b == nil || len(b) != tc.n)) || (tc.fail && !errors.Is(err, fail)) || (tc.n == 2 && tc.ok && b[1] != 255) {
				t.Fatalf("payload=%v error=%v calls=%d", b, err, calls)
			}
		})
	}
}
