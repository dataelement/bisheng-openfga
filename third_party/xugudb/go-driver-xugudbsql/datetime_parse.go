package xugusql

import (
	"errors"
	"strings"
	"time"
)

// normalizeXuguDateTimeString strips Xugu-specific suffixes (e.g. " AD" era marker)
// so values like "2026-07-12 21:50:49.733 AD" can be parsed.
func normalizeXuguDateTimeString(raw string) string {
	raw = strings.TrimSpace(raw)
	for {
		next := strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(raw, " AD"), " BC"))
		if next == raw {
			return raw
		}
		raw = next
	}
}

func parseXuguDateTime(raw string) (time.Time, error) {
	raw = normalizeXuguDateTimeString(raw)
	layouts := []string{
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05.999999",
		"2006-01-02 15:04:05.999",
		"2006-01-02 15:04:05",
		"2006-01-02",
		time.RFC3339Nano,
		time.RFC3339,
	}
	for _, layout := range layouts {
		if tv, err := time.Parse(layout, raw); err == nil {
			return tv, nil
		}
	}
	return time.Time{}, errors.New("invalid Xugu datetime format")
}
