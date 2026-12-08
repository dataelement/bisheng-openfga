//go:build linux && cgo

package xugusql

import (
	"testing"
	"unsafe"
)

func TestUnicodeBindLength(t *testing.T) {
	for _, s := range []string{"doc:中文", "élève", "🎉"} {
		p := parse{}
		if err := p.assertParamType(s, 0); err != nil {
			t.Fatal(err)
		}
		v := p.Val[0]
		cgo_c_free(unsafe.Pointer(v.value))
		if int(v.length) != len(s) || int(v.buff) != len(s)+1 {
			t.Errorf("%q: got byte length %d and buffer %d, want %d and %d", s, v.length, v.buff, len(s), len(s)+1)
		}
	}
}
