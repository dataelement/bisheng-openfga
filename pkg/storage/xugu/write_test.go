package xugu

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"

	"github.com/openfga/openfga/pkg/storage"
	"github.com/openfga/openfga/pkg/tuple"
)

// Only database/sql is simulated. Keep locking, scanning (including the hidden
// ROWID), condition policy, and transaction orchestration on the production path.
type writeDB struct {
	t                     *testing.T
	locked                [][]driver.Value
	execs                 []string
	fault                 error
	committed, rolledBack bool
}

func (d *writeDB) Connect(context.Context) (driver.Conn, error) { return d, nil }
func (d *writeDB) Driver() driver.Driver                        { return nil }
func (d *writeDB) Prepare(string) (driver.Stmt, error)          { panic("unexpected prepare") }
func (d *writeDB) Close() error                                 { return nil }
func (d *writeDB) Begin() (driver.Tx, error)                    { panic("expected isolation") }
func (d *writeDB) BeginTx(_ context.Context, o driver.TxOptions) (driver.Tx, error) {
	if o.Isolation != driver.IsolationLevel(sql.LevelReadCommitted) {
		d.t.Fatal(o)
	}
	return d, nil
}
func (d *writeDB) Commit() error   { d.committed = true; return nil }
func (d *writeDB) Rollback() error { d.rolledBack = true; return nil }
func (d *writeDB) QueryContext(_ context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	if !strings.HasSuffix(q, " FOR UPDATE") || args[0].Value != "tenant" {
		d.t.Fatal(q, args)
	}
	return &lockRows{d.locked}, nil
}
func (d *writeDB) ExecContext(_ context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	d.execs = append(d.execs, q)
	if q == insertTuple && args[7].Value != nil {
		d.t.Fatal("expected SQL NULL for absent context")
	}
	if q == insertChange && d.fault != nil {
		return nil, d.fault
	}
	return driver.RowsAffected(1), nil
}

type lockRows struct{ rows [][]driver.Value }

func (r *lockRows) Columns() []string {
	return []string{"object_type", "object_id", "relation", "_user", "condition_name", "condition_context", "ROWID"}
}
func (r *lockRows) Close() error { return nil }
func (r *lockRows) Next(v []driver.Value) error {
	if len(r.rows) == 0 {
		return io.EOF
	}
	copy(v, r.rows[0])
	r.rows = r.rows[1:]
	return nil
}

func TestWriteChangelogAtomicity(t *testing.T) {
	fault := errors.New("changelog fault")
	for _, e := range []error{nil, fault} {
		d := &writeDB{t: t, fault: e}
		db := sql.OpenDB(d)
		s := Datastore{db: db}
		err := s.Write(context.Background(), "tenant", nil, storage.Writes{tuple.NewTupleKey("doc:a", "reader", "user:1")})
		db.Close()
		if !errors.Is(err, e) || !reflect.DeepEqual(d.execs, []string{insertTuple, insertChange}) || d.committed != (e == nil) || d.rolledBack != (e != nil) {
			t.Fatalf("unexpected transaction: %+v, %v", d, err)
		}
	}
}
func TestWriteExistingCondition(t *testing.T) {
	for _, tc := range []struct {
		name    string
		wantErr bool
	}{{"active", false}, {"other", true}} {
		d := &writeDB{t: t, locked: [][]driver.Value{{"doc", "a", "reader", "user:1", "active", nil, "row-123"}}}
		db := sql.OpenDB(d)
		s := Datastore{db: db}
		tk := tuple.NewTupleKey("doc:a", "reader", "user:1")
		tk.Condition = &openfgav1.RelationshipCondition{Name: tc.name}
		err := s.Write(context.Background(), "tenant", nil, storage.Writes{tk}, storage.WithOnDuplicateInsert(storage.OnDuplicateInsertIgnore))
		db.Close()
		if (err != nil) != tc.wantErr || d.rolledBack != tc.wantErr || len(d.execs) != 0 {
			t.Fatalf("condition %s: %v, %+v", tc.name, err, d)
		}
	}
}
func TestMapObservedErrorCode(t *testing.T) {
	cause := errors.New("[E13001] 违反唯一值约束")
	if !errors.Is(sqlError(cause), storage.ErrCollision) || !errors.Is(sqlError(cause), cause) {
		t.Fatal("unmapped unique violation")
	}
	other := errors.New("[E5021] no such table")
	if errors.Is(sqlError(other), storage.ErrNotFound) || !errors.Is(sqlError(other), other) {
		t.Fatal("schema error lost")
	}
}
