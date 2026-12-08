// Package xugubuild tests SDK registration without opening a connection.
package xugubuild

import (
	"database/sql"
	"slices"
	"testing"

	_ "github.com/openfga/openfga/pkg/storage/xugu"
)

func TestXuguDriverRegistration(t *testing.T) {
	if got := slices.Contains(sql.Drivers(), "xugu"); got != wantDriver {
		t.Fatalf("xugu registered: %t, want %t", got, wantDriver)
	}
}
