// Package xugubuild tests driver registration without opening a connection.
package xugubuild

import (
	"database/sql"
	"slices"
	"testing"

	_ "github.com/openfga/openfga/pkg/storage/xugu"
)

// The pure-Go driver needs no build tag, cgo or platform constraint, so it is
// registered in every build. A missing registration means the dependency was
// dropped or the import was removed.
func TestXuguDriverRegistration(t *testing.T) {
	if !slices.Contains(sql.Drivers(), "xugu") {
		t.Fatal("xugu driver is not registered; the pure-Go driver import is missing")
	}
}
