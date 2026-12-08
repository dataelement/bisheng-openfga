package xugubuild

import (
	"regexp"
	"strings"
	"testing"

	"github.com/openfga/openfga/assets"
)

// This is a scope guard, not a Xugu dialect or server compatibility test.
// Applying the baseline must never address an unprefixed table, even if a
// different application already owns that name in the same schema.
func TestXuguBaselineObjectScope(t *testing.T) {
	data, err := assets.EmbedMigrations.ReadFile(assets.XuguBaseline)
	if err != nil {
		t.Fatal(err)
	}
	tables := map[string]bool{"OPENFGA_TUPLE": false, "OPENFGA_CHANGELOG": false, "OPENFGA_ASSERTION": false, "OPENFGA_AUTHORIZATION_MODEL": false, "OPENFGA_STORE": false, "OPENFGA_XUGU_VERSION": false}
	table := regexp.MustCompile(`^CREATE TABLE ([A-Z_]+)\s*\(`)
	index := regexp.MustCompile(`^CREATE (?:UNIQUE )?INDEX OPENFGA_[A-Z_]+ ON ([A-Z_]+)\s*\(`)
	for _, statement := range strings.Split(strings.ToUpper(string(data)), ";") {
		q := strings.TrimSpace(statement)
		if q == "" {
			continue
		}
		if m := table.FindStringSubmatch(q); m != nil {
			seen, allowed := tables[m[1]]
			if !allowed || seen {
				t.Fatalf("unexpected CREATE TABLE target: %s", m[1])
			}
			tables[m[1]] = true
			continue
		}
		if m := index.FindStringSubmatch(q); m != nil && tables[m[1]] {
			continue
		}
		t.Fatalf("unexpected baseline statement: %s", q)
	}
	for name, seen := range tables {
		if !seen {
			t.Errorf("missing reserved table: %s", name)
		}
	}
}
