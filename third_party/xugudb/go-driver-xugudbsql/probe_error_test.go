//go:build linux && cgo && xugu_probe

package xugusql

import (
	"errors"
	"testing"
)

func TestProbeRecognizesOnlyMissingCandidate(t *testing.T) {
	for _, tc := range []struct {
		msg  string
		want bool
	}{
		{"[E5021 L1 C48] 表或视图BISHENG.OPENFGA_STORE不存在", true},
		{"[E18012] 权限不够", false}, {"[E5021 L1 C48] 表或视图OTHER.OPENFGA_STORE不存在", false}, {"[E5021 L1 C48] 表或视图BISHENG.OTHER不存在", false}, {"network unreachable", false},
	} {
		if got := missingProbeCandidate(errors.New(tc.msg), "OPENFGA_STORE"); got != tc.want {
			t.Errorf("%q: got %t; want %t", tc.msg, got, tc.want)
		}
	}
}
