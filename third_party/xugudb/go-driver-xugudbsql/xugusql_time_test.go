//go:build linux

package xugusql

import (
	"reflect"
	"testing"
	"time"
)

func TestIsTimestampLikeColumn_deletedAt(t *testing.T) {
	if !isTimestampLikeColumn("deleted_at") {
		t.Fatal("deleted_at should be timestamp-like")
	}
}

func TestXugusqlField_scanType_deletedAtClob(t *testing.T) {
	f := xugusqlField{name: "deleted_at", fieldType: fieldTypeClob}
	got := f.scanType()
	want := reflect.TypeOf((*time.Time)(nil)).Elem()
	if got != want {
		t.Fatalf("scanType() = %v, want %v", got, want)
	}
}
