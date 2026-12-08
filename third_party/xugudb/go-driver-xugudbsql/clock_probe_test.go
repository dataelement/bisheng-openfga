//go:build linux && cgo && xugu_probe

package xugusql

import (
	"database/sql"
	"os"
	"testing"
	"time"
)

// Diagnostic only: one pinned session, scalar expressions, no table writes or session changes.
func TestClockExpressions(t *testing.T) {
	dsn := os.Getenv("XUGU_TEST_DSN")
	if dsn == "" {
		t.Fatal("missing DSN")
	}
	db, e := sql.Open("xugu", dsn)
	if e != nil {
		t.Fatal("open failed")
	}
	defer db.Close()
	c, e := db.Conn(t.Context())
	if e != nil {
		t.Fatal("connection failed")
	}
	defer c.Close()
	// Verify the integer literal used for the horizon in one statement (no client clock).
	var deltaUS int64
	if err := c.QueryRowContext(t.Context(), `SELECT CAST((UNIX_TIMESTAMP(TIMESTAMPADD(MICROSECOND, -123456, CAST('2026-12-08 12:00:00' AS TIMESTAMP))) - UNIX_TIMESTAMP(CAST('2026-12-08 12:00:00' AS TIMESTAMP))) * 1000 AS BIGINT) FROM dual`).Scan(&deltaUS); err != nil || deltaUS != -123456 {
		t.Fatalf("bound horizon delta: got %d microseconds, want -123456; err=%v", deltaUS, err)
	}
	for _, expr := range []string{"CAST(CURRENT_TIMESTAMP AS VARCHAR(80))", "CAST(CURRENT_TIMESTAMP(6) AS VARCHAR(80))", "CAST(UTC_TIMESTAMP(6) AS VARCHAR(80))", "CAST(SYSTIMESTAMP AS VARCHAR(80))", "TO_CHAR(SYSTIMESTAMP,'YYYY-MM-DD HH24:MI:SS.FF6 TZH:TZM')", "TO_CHAR(UTC_TIMESTAMP(6),'YYYY-MM-DD HH24:MI:SS.FF6')", "EXTRACT(SECOND FROM SYSTIMESTAMP)", "SYS_EXTRACT_UTC(SYSTIMESTAMP)", "UNIX_TIMESTAMP(SYS_EXTRACT_UTC(CAST(CURRENT_TIMESTAMP AS TIMESTAMP WITH TIME ZONE)))", "UNIX_TIMESTAMP(UTC_TIMESTAMP(6))", "UNIX_TIMESTAMP(TIMESTAMPADD(MICROSECOND,-123456,CURRENT_TIMESTAMP)) - UNIX_TIMESTAMP(CURRENT_TIMESTAMP)"} {
		var value string
		start := time.Now().UTC()
		e := c.QueryRowContext(t.Context(), "SELECT "+expr+" FROM dual").Scan(&value)
		if e != nil {
			t.Logf("%s: %v", expr, e)
			continue
		}
		t.Logf("%s = %q, app window [%s, %s]", expr, value, start.Format(time.RFC3339Nano), time.Now().UTC().Format(time.RFC3339Nano))
	}
}
