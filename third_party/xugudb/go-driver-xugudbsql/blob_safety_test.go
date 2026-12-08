//go:build linux && cgo

package xugusql

import (
	"testing"
	"unsafe"
)

func TestEmptyBlobBindingDoesNotPanic(t *testing.T) {
	for _, value := range [][]byte{nil, {}} {
		func() {
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("binding empty blob panicked: %v", p)
				}
			}()
			p := &parse{}
			if err := p.assertParamType(value, 0); err != nil {
				t.Logf("empty blob safely rejected: %v", err)
				return
			}
			for _, v := range p.Val {
				if v.islob {
					cgo_xgc_lob_distroy(&v.plob)
				} else {
					cgo_c_free(unsafe.Pointer(v.value))
				}
			}
		}()
	}
}
