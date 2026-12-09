package xugu

// Register the official pure-Go Xugu driver.
//
// This driver needs no cgo, no shared library and no platform build tag, and it
// implements context deadlines on the socket (see protocol/transport.go in the
// module). It is the only Xugu driver in this build: the previous native SDK
// driver registered the same "xugu" name and could not interrupt a blocked
// call, so the two are mutually exclusive rather than coexisting.
import _ "gitee.com/XuguDB/go-xugu-driver"
