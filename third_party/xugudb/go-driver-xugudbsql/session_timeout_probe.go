//go:build linux && cgo && xugu_probe

package xugusql

/*
#include <stdlib.h>
#include "xugusql.h"
*/
import "C"

import "unsafe"

// XGCSuspectedTimeoutAttr is the only number missing between the attributes
// declared in xugusql.h: LOB_DESCRIBER is 9 and AUTO_COMMIT is 11.
//
// The official XGCI documents XGCI_ATTR_SESS_TIMEOUT ("send/receive data
// timeout"), so this probe asks whether the XGC SDK exposes the same capability
// under the gap instead of assuming it does.
const XGCSuspectedTimeoutAttr = 10

// SessionTimeoutProbeReport records what the SDK did with the suspected
// timeout attribute. It is a probe helper: an accepted value is not proof that
// a stalled read is bounded, only that the attribute is stored.
type SessionTimeoutProbeReport struct {
	BeforeValue    int32
	BeforeReadable bool
	BeforeDiag     string

	SetReturn int
	SetDiag   string

	AfterValue    int32
	AfterReadable bool
	Stored        bool
}

// ProbeSessionTimeoutAttribute reads, sets and re-reads the suspected timeout
// attribute on one live session. It never fails the caller: "unsupported" is a
// valid and useful answer, recorded in SetReturn and SetDiag.
func ProbeSessionTimeoutAttribute(c *xugusqlConn, want int32) SessionTimeoutProbeReport {
	var report SessionTimeoutProbeReport

	report.BeforeValue, report.BeforeReadable, report.BeforeDiag = readInt32Attr(c, XGCSuspectedTimeoutAttr)

	value := C.int(want)
	rc := C.XGC_SetAttr(&c.conn, C.int(XGCSuspectedTimeoutAttr), unsafe.Pointer(&value), C.int(unsafe.Sizeof(value)))
	report.SetReturn = int(rc)
	if rc < 0 {
		if err := c.get_error(); err != nil {
			report.SetDiag = err.Error()
		}
		return report
	}

	report.AfterValue, report.AfterReadable, _ = readInt32Attr(c, XGCSuspectedTimeoutAttr)
	report.Stored = report.AfterReadable && report.AfterValue == want
	return report
}

// readInt32Attr reads an int32-valued attribute, returning any driver
// diagnostic separately so the caller can log it.
func readInt32Attr(c *xugusqlConn, attr int) (value int32, readable bool, diag string) {
	var v, typ, length C.int
	rc := C.XGC_GetAttr(&c.conn, C.int(attr), unsafe.Pointer(&v), C.int(unsafe.Sizeof(v)), &typ, &length)
	if rc < 0 {
		if err := c.get_error(); err != nil {
			diag = err.Error()
		}
		return 0, false, diag
	}
	return int32(v), true, ""
}
