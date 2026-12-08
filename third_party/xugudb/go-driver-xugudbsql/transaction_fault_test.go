//go:build linux

package xugusql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"reflect"
	"testing"
)

// Replace only SDK operations: database/sql still owns real transaction and
// pool lifecycles, and uses the production Validator to retire connections.
type faultConnector struct {
	fault                     string
	calls                     []string
	opened, closed, committed int
}

func (f *faultConnector) Connect(context.Context) (driver.Conn, error) {
	f.opened++
	return &faultConn{f: f}, nil
}
func (*faultConnector) Driver() driver.Driver { panic("unexpected Driver call") }

type faultConn struct {
	xugusqlConn
	f       *faultConnector
	pending int
}

func (c *faultConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return beginTransaction(c)
}
func (c *faultConn) Close() error { c.f.closed++; return nil }
func (c *faultConn) ExecContext(_ context.Context, q string, _ []driver.NamedValue) (driver.Result, error) {
	return driver.RowsAffected(1), c.exec(q)
}
func (c *faultConn) exec(q string) error {
	c.f.calls = append(c.f.calls, q)
	switch q {
	case "commit;":
		c.f.committed += c.pending
		c.pending = 0
	case "rollback;":
		c.pending = 0
	case "write":
		c.pending++
	}
	if q == "write2" && q == c.f.fault {
		return errors.New("statement rejected")
	}
	if q == c.f.fault {
		return fmt.Errorf("lost acknowledgement: %w", driver.ErrBadConn)
	}
	return nil
}
func TestTransactionFaults(t *testing.T) {
	const begin, commit, rollback, reset = "set auto_commit off;", "commit;", "rollback;", "set auto_commit on;"
	for _, tc := range []struct {
		name, fault                      string
		rollback, fail, unknown, discard bool
		committed                        int
		calls                            []string
	}{
		{"commit", "", false, false, false, false, 1, []string{begin, "write", commit, reset}},
		{"commit cleanup", reset, false, false, false, true, 1, []string{begin, "write", commit, reset}},
		{"commit acknowledgement", commit, false, true, true, true, 1, []string{begin, "write", commit}},
		{"rollback after statement failure", "write2", true, false, false, false, 0, []string{begin, "write", "write2", rollback, reset}},
		{"rollback acknowledgement", rollback, true, true, false, true, 0, []string{begin, "write", rollback}},
		{"rollback cleanup", reset, true, false, false, true, 0, []string{begin, "write", rollback, reset}},
		{"begin acknowledgement", begin, false, true, false, true, 0, []string{begin}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &faultConnector{fault: tc.fault}
			db := sql.OpenDB(f)
			defer db.Close()
			db.SetMaxOpenConns(1)
			tx, err := db.Begin()
			if err == nil {
				if _, err = tx.Exec("write"); err != nil {
					t.Fatal(err)
				}
				if tc.fault == "write2" {
					if _, stmtErr := tx.Exec("write2"); stmtErr == nil {
						t.Fatal("expected second write to fail")
					}
				}
				if tc.rollback {
					err = tx.Rollback()
				} else {
					err = tx.Commit()
				}
			}
			if (err != nil) != tc.fail || errors.Is(err, ErrCommitOutcomeUnknown) != tc.unknown || errors.Is(err, driver.ErrBadConn) {
				t.Fatalf("wrong transaction outcome: %v", err)
			}
			if !reflect.DeepEqual(tc.calls, f.calls) || f.committed != tc.committed {
				t.Fatalf("calls %v, committed writes %d", f.calls, f.committed)
			}
			conn, err := db.Conn(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			wantClosed := 0
			if tc.discard {
				wantClosed = 1
			}
			if f.closed != wantClosed || f.opened != 1+wantClosed {
				t.Fatalf("opened %d closed %d; want %d/%d", f.opened, f.closed, 1+wantClosed, wantClosed)
			}
		})
	}
}
