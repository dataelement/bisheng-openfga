package xugu

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	sq "github.com/Masterminds/squirrel"

	"github.com/openfga/openfga/pkg/storage"
)

func TestNoDriverBeforeDSN(t *testing.T) {
	if slices.Contains(sql.Drivers(), "xugu") {
		t.Skip("driver registered in this build")
	}
	_, err := New("PWD=secret", nil)
	if !errors.Is(err, ErrDriverNotRegistered) || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unexpected startup error %v", err)
	}
}

type readDB struct {
	writeDB
	query func(context.Context, string, []driver.NamedValue) (driver.Rows, error)
}

func (d *readDB) Connect(context.Context) (driver.Conn, error) { return d, nil }
func (d *readDB) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	return d.query(ctx, q, args)
}

type scriptedRows struct {
	columns []string
	values  [][]driver.Value
	final   error
}

func (r *scriptedRows) Columns() []string { return r.columns }
func (r *scriptedRows) Close() error      { return nil }
func (r *scriptedRows) Next(dest []driver.Value) error {
	if len(r.values) == 0 {
		if r.final != nil {
			return r.final
		}
		return io.EOF
	}
	copy(dest, r.values[0])
	r.values = r.values[1:]
	return nil
}

func TestReadChangesStreamError(t *testing.T) {
	fault := errors.New("lost cursor")
	d := &readDB{query: func(_ context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
		if !strings.Contains(q, "FROM OPENFGA_CHANGELOG WHERE store = ?") || args[0].Value != "tenant" {
			t.Fatal(q, args)
		}
		return &scriptedRows{columns: strings.Split("ulid object_type object_id relation _user operation condition_name condition_context inserted_at", " "), values: [][]driver.Value{{"cursor", "doc", "a", "reader", "user:1", int64(0), nil, nil, time.Now().UnixMicro()}}, final: fault}, nil
	}}
	db := sql.OpenDB(d)
	defer db.Close()
	s := Datastore{db: db, sb: sq.StatementBuilder.RunWith(db)}
	changes, cursor, err := s.ReadChanges(context.Background(), "tenant", storage.ReadChangesFilter{}, storage.ReadChangesOptions{})
	if !errors.Is(err, fault) || len(changes) != 0 || cursor != "" {
		t.Fatalf("truncated stream became success: %v %s %v", changes, cursor, err)
	}
}

func TestReadChangesHorizonUsesDatabaseClock(t *testing.T) {
	calls := 0
	d := &readDB{query: func(_ context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
		calls++
		if !strings.Contains(q, "inserted_at <= TIMESTAMPADD(MICROSECOND, -123456, CURRENT_TIMESTAMP)") || len(args) != 1 || args[0].Value != "tenant" {
			t.Fatalf("unexpected horizon query %s, args=%v", q, args)
		}
		return &scriptedRows{columns: []string{"unused"}}, nil
	}}
	db := sql.OpenDB(d)
	defer db.Close()
	s := Datastore{db: db, sb: sq.StatementBuilder.RunWith(db)}
	_, _, err := s.ReadChanges(t.Context(), "tenant", storage.ReadChangesFilter{HorizonOffset: 123456 * time.Microsecond}, storage.ReadChangesOptions{})
	if calls != 1 || !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}

func TestPresentEmptyObjectIDsDoNotQuery(t *testing.T) {
	d := &readDB{query: func(_ context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
		return nil, errors.New("unexpected unrestricted query")
	}}
	db := sql.OpenDB(d)
	defer db.Close()
	s := Datastore{db: db, sb: sq.StatementBuilder.RunWith(db)}
	it, err := s.ReadStartingWithUser(t.Context(), "tenant", storage.ReadStartingWithUserFilter{ObjectIDs: storage.NewSortedSet()}, storage.ReadStartingWithUserOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer it.Stop()
	if _, err := it.Next(t.Context()); !errors.Is(err, storage.ErrIteratorDone) {
		t.Fatalf("expected empty intersection, got %v", err)
	}
}

func TestTupleQueryRetainsCancellation(t *testing.T) {
	request, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := &readDB{query: func(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
		if !strings.Contains(q, "FROM OPENFGA_TUPLE WHERE store = ?") || args[0].Value != "tenant" {
			t.Fatal(q, args)
		}
		if ctx.Done() == nil {
			t.Fatal("request cancellation was detached")
		}
		cancel()
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	db := sql.OpenDB(d)
	defer db.Close()
	s := Datastore{db: db, sb: sq.StatementBuilder.RunWith(db)}
	it, err := s.Read(request, "tenant", storage.ReadFilter{}, storage.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer it.Stop()
	if _, err := it.Next(request); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}
