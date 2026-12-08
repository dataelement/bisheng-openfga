//go:build linux && cgo

package xugusql

import "testing"

func TestFinishLOBBinding(t *testing.T) {
	for _, tc := range []struct {
		name          string
		write, finish int
		ok            bool
		finishes      int
	}{{"write error", -1, 0, false, 0}, {"finish error", 4, -1, false, 1}, {"success", 4, 0, true, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			called, freed := 0, 0
			err := finishLOBBinding(tc.write, func() int { called++; return tc.finish }, func() { freed++ })
			if (err == nil) != tc.ok || called != tc.finishes || (!tc.ok && freed != 1) || (tc.ok && freed != 0) {
				t.Fatalf("err=%v finishes=%d releases=%d", err, called, freed)
			}
		})
	}
}
func TestBindNonemptyLOBUsingSDK(t *testing.T) {
	var p parse
	if err := p.assertParamType([]byte{0, 3, 255, 0}, 0); err != nil {
		t.Fatal(err)
	}
	v := p.Val[0]
	defer cgo_xgc_lob_distroy(&v.plob)
	if !v.islob {
		t.Fatal("expected LOB binding")
	}
}
