//go:build linux && cgo && xugu && (amd64 || arm64)

package xugu

// Register the native database/sql driver only in dedicated builds.
import _ "opencsg.com/csghub-server/third_party/xugudb/go-driver-xugudbsql"
