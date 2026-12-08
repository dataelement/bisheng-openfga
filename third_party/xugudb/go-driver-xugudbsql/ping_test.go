//go:build linux && cgo

package xugusql

import (
	"context"
	"errors"
	"testing"
)

func TestPingResultCleanup(t *testing.T) {
	queryErr := errors.New("query failed")
	closeErr := errors.New("rowset cleanup failed")
	for _, tc := range []struct {
		name           string
		cancel, result bool
		query, close   error
	}{{"success", false, true, nil, nil}, {"empty result", false, false, nil, nil}, {"error with handle", false, true, queryErr, nil}, {"error without handle", false, false, queryErr, nil}, {"cleanup failure", false, true, nil, closeErr}, {"canceled", true, false, nil, nil}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.cancel {
				cancel()
			}
			calls, closed := 0, 0
			err := pingWithCleanup(ctx, func() (func() error, error) {
				calls++
				if !tc.result {
					return nil, tc.query
				}
				return func() error { closed++; return tc.close }, tc.query
			})
			want := tc.query
			if want == nil {
				want = tc.close
			}
			if tc.cancel {
				want = context.Canceled
			}
			if !errors.Is(err, want) || calls != boolInt(!tc.cancel) || closed != boolInt(tc.result && !tc.cancel) {
				t.Fatalf("err=%v query=%d close=%d", err, calls, closed)
			}
		})
	}
}
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
