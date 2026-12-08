package xugusql

import (
	"testing"
	"time"
)

func TestParseXuguDateTime_withEraSuffix(t *testing.T) {
	got, err := parseXuguDateTime("2026-07-12 21:50:49.733 AD")
	want := time.Date(2026, 7, 12, 21, 50, 49, 733000000, time.UTC)
	if err != nil || !got.Equal(want) {
		t.Fatalf("parseXuguDateTime() = %v, %v; want %v", got, err, want)
	}
}

func TestParseXuguDateTime_withoutFraction(t *testing.T) {
	got, err := parseXuguDateTime("2026-07-12 21:50:49 AD")
	want := time.Date(2026, 7, 12, 21, 50, 49, 0, time.UTC)
	if err != nil || !got.Equal(want) {
		t.Fatalf("parseXuguDateTime() = %v, %v; want %v", got, err, want)
	}
}

func TestParseXuguDateTime_empty(t *testing.T) {
	if got, err := parseXuguDateTime(""); err == nil || !got.IsZero() {
		t.Fatalf("empty non-NULL value returned %v, %v; want zero time and error", got, err)
	}
}

func TestParseXuguDateTime_invalid(t *testing.T) {
	for _, raw := range []string{"  ", "bad", "2026-02-30", "2026-07-12 21:50:49 UnknownZone"} {
		if got, err := parseXuguDateTime(raw); err == nil {
			t.Errorf("parseXuguDateTime(%q) = %v, want error", raw, got)
		}
	}
}

func TestParseXuguDateTime_validZero(t *testing.T) {
	if got, err := parseXuguDateTime("0001-01-01"); err != nil || !got.IsZero() {
		t.Fatalf("valid year-one date returned %v, %v; want zero time and nil error", got, err)
	}
}

func TestParseXuguDateTime_rfc3339(t *testing.T) {
	got, err := parseXuguDateTime("2026-07-12T21:50:49Z")
	want := time.Date(2026, 7, 12, 21, 50, 49, 0, time.UTC)
	if err != nil || !got.Equal(want) {
		t.Fatalf("parseXuguDateTime() = %v, %v; want %v", got, err, want)
	}
}

func TestParseXuguDateTime_explicitOffset(t *testing.T) {
	got, err := parseXuguDateTime("2026-07-12T21:50:49.123456789+05:30")
	want := time.Date(2026, 7, 12, 16, 20, 49, 123456789, time.UTC)
	_, offset := got.Zone()
	if err != nil || !got.Equal(want) || offset != 19800 {
		t.Fatalf("explicit offset returned %v, %v; want %v with +05:30 offset", got, err, want)
	}
}
