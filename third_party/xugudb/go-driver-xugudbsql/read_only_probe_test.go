//go:build linux && cgo && xugu_probe

package xugusql

import (
	"context"
	"database/sql"
	"os"
	"regexp"
	"testing"
	"time"
)

var probeMissing = regexp.MustCompile(`^\[E5021 L[0-9]+ C[0-9]+\] 表或视图BISHENG\.([A-Z_]+)不存在$`)

func missingProbeCandidate(err error, name string) bool {
	m := probeMissing.FindStringSubmatch(err.Error())
	return len(m) == 2 && m[1] == name
}

// TestReadOnlyConnection is opt-in and runs no DDL or data-changing SQL.
func TestReadOnlyConnection(t *testing.T) {
	dsn := os.Getenv("XUGU_TEST_DSN")
	if dsn == "" {
		t.Fatal("XUGU_TEST_DSN is required")
	}
	db, err := sql.Open("xugu", dsn)
	if err != nil {
		t.Fatal("open failed")
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Fatal("database ping failed; check connection, credentials and logs without exposing DSN")
	}
	t.Log("authenticated read-only Ping succeeded")
	var version string
	if err := db.QueryRowContext(ctx, "SELECT VERSION() FROM dual").Scan(&version); err != nil {
		t.Errorf("read server version: %v", err)
	} else {
		t.Logf("server version: %q", version)
	}
	var dbID, schemaID int
	if err := db.QueryRowContext(ctx, "SELECT CURRENT_DB_ID(), CURRENT_SCHEMAID() FROM dual").Scan(&dbID, &schemaID); err != nil {
		t.Errorf("current namespace: %v", err)
	} else {
		t.Logf("current database id=%d schema id=%d", dbID, schemaID)
	}
	// Probe only explicitly named OpenFGA candidates without reading data.
	// Only the exact, observed missing-object diagnostic counts as absence.
	for _, name := range []string{"OPENFGA_TUPLE", "OPENFGA_CHANGELOG", "OPENFGA_AUTHORIZATION_MODEL", "OPENFGA_STORE", "OPENFGA_ASSERTION", "OPENFGA_XUGU_VERSION"} {
		rows, err := db.QueryContext(ctx, "SELECT 1 FROM BISHENG."+name+" WHERE 1 = 0")
		if err != nil {
			if missingProbeCandidate(err, name) {
				t.Logf("candidate %s: absent", name)
				continue
			}
			t.Fatalf("candidate %s: cannot establish visibility", name)
		}
		if err := rows.Close(); err != nil {
			t.Fatalf("candidate %s: close failed: %v", name, err)
		}
		t.Logf("candidate %s: accessible; ownership not established", name)
	}
}
