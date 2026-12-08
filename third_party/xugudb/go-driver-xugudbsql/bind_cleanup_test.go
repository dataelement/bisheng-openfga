//go:build linux && cgo

package xugusql

import "testing"

func TestReleasePartialBindings(t *testing.T) {
	p := &parse{}
	for i, v := range []any{"allocated", []byte{1, 2}} {
		if err := p.assertParamType(v, i); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.assertParamType([]byte{}, 2); err == nil {
		t.Fatal("expected unsupported empty blob")
	}
	p.releaseBindings()
	if len(p.Val) != 0 || len(p.param_names) != 0 {
		t.Fatal("released bindings retained")
	}
	p.releaseBindings()
}
