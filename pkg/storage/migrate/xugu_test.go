package migrate

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestXuguTarget(t *testing.T) {
	err := RunMigrations(MigrationConfig{Engine: "xugu", TargetVersion: 4})
	require.ErrorContains(t, err, "target")
}

// Run the embedded baseline against private in-memory SQLite. Translate only
// its specific missing-table diagnostic to the observed Xugu 12 driver format.
type xuguFixture struct {
	*sql.DB
	writes, reads []string
	failWrite     string
	queryErr      error
	failQuery     string
}

func newXuguFixture(t *testing.T) *xuguFixture {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return &xuguFixture{DB: db}
}

var sqliteMissing = regexp.MustCompile(`^SQL logic error: no such table: (OPENFGA_[A-Z_]+) \(1\)$`)

func (f *xuguFixture) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	f.reads = append(f.reads, q)
	if f.queryErr != nil && strings.Contains(q, f.failQuery) {
		return nil, f.queryErr
	}
	rows, err := f.DB.QueryContext(ctx, q, args...)
	if err != nil {
		if m := sqliteMissing.FindStringSubmatch(err.Error()); m != nil {
			return nil, fmt.Errorf("[E5021 L1 C48] 表或视图BISHENG.%s不存在", m[1])
		}
	}
	return rows, err
}
func (f *xuguFixture) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	f.writes = append(f.writes, q)
	if f.failWrite != "" && strings.HasPrefix(q, f.failWrite) {
		return nil, errors.New("injected write failure")
	}
	return f.DB.ExecContext(ctx, q, args...)
}
func TestXuguBootstrapAndRecheck(t *testing.T) {
	f := newXuguFixture(t)
	_, err := f.DB.Exec(`CREATE TABLE STORE(secret TEXT); INSERT INTO STORE VALUES ('untouched')`)
	require.NoError(t, err)
	require.NoError(t, applyXugu(t.Context(), f, xuguApplyOptions{}))
	require.NotEmpty(t, f.writes)
	// The reserved marker table is created first: its CREATE is the claim.
	require.True(t, xuguMarkerStatement.MatchString(f.writes[0]))
	require.Equal(t, "INSERT INTO OPENFGA_XUGU_VERSION (version_id) VALUES (5)", f.writes[len(f.writes)-1])
	f.writes = nil
	require.NoError(t, applyXugu(t.Context(), f, xuguApplyOptions{}))
	require.Empty(t, f.writes)
	var secret string
	require.NoError(t, f.DB.QueryRow("SELECT secret FROM STORE").Scan(&secret))
	require.Equal(t, "untouched", secret)
	for _, q := range f.reads {
		require.Regexp(t, `(?i) FROM OPENFGA_[A-Z_]+( WHERE 1=0)?$`, q)
	}
	for _, damage := range []string{"ALTER TABLE OPENFGA_STORE RENAME COLUMN name TO other", "DROP TABLE OPENFGA_TUPLE"} {
		_, err = f.DB.Exec(damage)
		require.NoError(t, err)
		require.Error(t, applyXugu(t.Context(), f, xuguApplyOptions{}))
		require.Empty(t, f.writes)
	}
}
func TestXuguRefuseUnownedOrBadMarker(t *testing.T) {
	for _, seed := range []string{"CREATE TABLE OPENFGA_STORE(unrelated INT)", "CREATE TABLE OPENFGA_XUGU_VERSION(other INT)", "CREATE TABLE OPENFGA_XUGU_VERSION(version_id INT)", "CREATE TABLE OPENFGA_XUGU_VERSION(version_id INT); INSERT INTO OPENFGA_XUGU_VERSION VALUES (4)", "CREATE TABLE OPENFGA_XUGU_VERSION(version_id INT); INSERT INTO OPENFGA_XUGU_VERSION VALUES (5),(5)", "CREATE TABLE OPENFGA_XUGU_VERSION(version_id INT); INSERT INTO OPENFGA_XUGU_VERSION VALUES (5)"} {
		t.Run(seed, func(t *testing.T) {
			f := newXuguFixture(t)
			_, err := f.DB.Exec(seed)
			require.NoError(t, err)
			require.Error(t, applyXugu(t.Context(), f, xuguApplyOptions{}))
			require.Empty(t, f.writes)
		})
	}
}
func TestXuguPartialBaselineNeverResumed(t *testing.T) {
	for _, at := range []string{"CREATE UNIQUE INDEX", "INSERT INTO OPENFGA_XUGU_VERSION"} {
		t.Run(at, func(t *testing.T) {
			f := newXuguFixture(t)
			f.failWrite = at
			require.ErrorContains(t, applyXugu(t.Context(), f, xuguApplyOptions{}), "injected write failure")
			require.True(t, strings.HasPrefix(f.writes[len(f.writes)-1], at))
			f.failWrite = ""
			f.writes = nil
			require.Error(t, applyXugu(t.Context(), f, xuguApplyOptions{}))
			require.Empty(t, f.writes)
		})
	}
}
func TestXuguIndexCollision(t *testing.T) {
	f := newXuguFixture(t)
	_, err := f.DB.Exec(`CREATE TABLE third_party(id INT); CREATE UNIQUE INDEX OPENFGA_TUPLE_ULID ON third_party(id); INSERT INTO third_party VALUES (1)`)
	require.NoError(t, err)
	require.ErrorContains(t, applyXugu(t.Context(), f, xuguApplyOptions{}), "already exists")
	// marker CREATE, CREATE TABLE OPENFGA_TUPLE, then the colliding index.
	require.Len(t, f.writes, 3)
	// The pre-existing unique index remains intact; migration never reclaims it.
	_, err = f.DB.Exec(`INSERT INTO third_party VALUES (1)`)
	require.ErrorContains(t, err, "UNIQUE constraint failed")
	f.writes = nil
	require.ErrorIs(t, applyXugu(t.Context(), f, xuguApplyOptions{}), errXuguClaimHeld)
	require.Empty(t, f.writes)
}

func TestXuguProbeErrors(t *testing.T) {
	for _, current := range []bool{false, true} {
		t.Run(fmt.Sprintf("current=%t", current), func(t *testing.T) {
			f := newXuguFixture(t)
			if current {
				require.NoError(t, applyXugu(t.Context(), f, xuguApplyOptions{}))
			}
			f.writes = nil
			f.queryErr = errors.New("access denied")
			f.failQuery = " FROM OPENFGA_STORE WHERE"
			require.ErrorIs(t, applyXugu(t.Context(), f, xuguApplyOptions{}), f.queryErr)
			require.Empty(t, f.writes)
		})
	}
}

func TestXuguMissingUnqualifiedTable(t *testing.T) {
	err := errors.New("[E5021 L1 C83] 表或视图OPENFGA_XUGU_VERSION不存在")
	require.True(t, xuguAbsent(err, xuguVersionTable))
	require.False(t, xuguAbsent(err, "OPENFGA_STORE"))
}

func TestXuguAmbiguousFailure(t *testing.T) {
	for _, msg := range []string{"permission denied", "[E5021] no such table", "[E5021 L1 C48] 表或视图BISHENG.OTHER不存在", "[E50210 L1 C48] 表或视图BISHENG.OPENFGA_XUGU_VERSION不存在", "connection failed: [E5021 L1 C48] 表或视图BISHENG.OPENFGA_XUGU_VERSION不存在"} {
		t.Run(msg, func(t *testing.T) {
			f := newXuguFixture(t)
			f.queryErr = errors.New(msg)
			require.ErrorIs(t, applyXugu(t.Context(), f, xuguApplyOptions{}), f.queryErr)
			require.Empty(t, f.writes)
			require.Len(t, f.reads, 1)
		})
	}
}

// TestXuguBaselineSplitScope guards the baseline split used by the claim: the
// marker statement is created first, the remaining statements keep file order,
// and no statement is lost or duplicated.
func TestXuguBaselineSplitScope(t *testing.T) {
	marker, rest, err := xuguBaselineDDL()
	require.NoError(t, err)
	require.True(t, xuguMarkerStatement.MatchString(marker))
	require.NotContains(t, strings.ToUpper(marker), "OPENFGA_TUPLE")
	require.NotEmpty(t, rest)
	var tables []string
	for _, q := range rest {
		require.False(t, xuguMarkerStatement.MatchString(q), "marker must not repeat in the baseline body")
		if m := regexp.MustCompile(`(?i)^CREATE TABLE (OPENFGA_[A-Z_]+)\b`).FindStringSubmatch(q); m != nil {
			tables = append(tables, strings.ToUpper(m[1]))
		}
	}
	require.Equal(t, []string{"OPENFGA_TUPLE", "OPENFGA_CHANGELOG", "OPENFGA_AUTHORIZATION_MODEL", "OPENFGA_ASSERTION", "OPENFGA_STORE"}, tables)
}

// TestXuguClaimHeldByPeer covers a deployment task that finds the marker table
// without a revision: it must not adopt, write DDL or repair, whether waiting
// is enabled or not.
func TestXuguClaimHeldByPeer(t *testing.T) {
	for _, wait := range []time.Duration{0, 20 * time.Millisecond} {
		t.Run(fmt.Sprintf("wait=%s", wait), func(t *testing.T) {
			f := newXuguFixture(t)
			_, err := f.DB.Exec("CREATE TABLE OPENFGA_XUGU_VERSION(version_id INTEGER PRIMARY KEY)")
			require.NoError(t, err)
			err = applyXugu(t.Context(), f, xuguApplyOptions{wait: wait, poll: time.Millisecond})
			require.ErrorIs(t, err, errXuguClaimHeld)
			require.Empty(t, f.writes)
			var rows int
			require.NoError(t, f.DB.QueryRow("SELECT COUNT(*) FROM OPENFGA_XUGU_VERSION").Scan(&rows))
			require.Zero(t, rows)
		})
	}
}

// xuguClaimRacer simulates losing the marker CREATE race: the peer commits the
// marker table first and this session observes an "already exists" failure.
type xuguClaimRacer struct {
	*xuguFixture
	peer func() // optional: peer work performed after it wins the claim
}

func (s *xuguClaimRacer) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	if !xuguMarkerStatement.MatchString(q) {
		return s.xuguFixture.ExecContext(ctx, q, args...)
	}
	s.writes = append(s.writes, q)
	if _, err := s.DB.ExecContext(ctx, q, args...); err != nil {
		return nil, err
	}
	if s.peer != nil {
		s.peer()
	}
	return nil, errors.New("table OPENFGA_XUGU_VERSION already exists")
}

// TestXuguClaimRaceLoserRunsNoDDL checks that the session that loses the claim
// stops before the baseline DDL and either reports the contention or adopts the
// peer's completed baseline read-only.
func TestXuguClaimRaceLoserRunsNoDDL(t *testing.T) {
	t.Run("peer_still_running", func(t *testing.T) {
		f := newXuguFixture(t)
		s := &xuguClaimRacer{xuguFixture: f}
		err := applyXugu(t.Context(), s, xuguApplyOptions{})
		require.ErrorIs(t, err, errXuguClaimHeld)
		// Only the failed marker CREATE was attempted: no baseline, no revision.
		require.Len(t, f.writes, 1)
		require.True(t, xuguMarkerStatement.MatchString(f.writes[0]))
	})
	t.Run("peer_completed", func(t *testing.T) {
		f := newXuguFixture(t)
		s := &xuguClaimRacer{xuguFixture: f, peer: func() { require.NoError(t, peerBaseline(f.DB)) }}
		require.NoError(t, applyXugu(t.Context(), s, xuguApplyOptions{}))
		require.Len(t, f.writes, 1)
		require.True(t, xuguMarkerStatement.MatchString(f.writes[0]))
	})
}

// peerBaseline applies everything a winning deployment task would: the baseline
// body followed by revision 5.
func peerBaseline(db *sql.DB) error {
	_, rest, err := xuguBaselineDDL()
	if err != nil {
		return err
	}
	for _, q := range rest {
		if _, err := db.Exec(q); err != nil {
			return err
		}
	}
	_, err = db.Exec("INSERT INTO OPENFGA_XUGU_VERSION (version_id) VALUES (5)")
	return err
}

// xuguLatePeer simulates a peer that finishes baseline initialization after
// this session already observed the claim.
type xuguLatePeer struct {
	*xuguFixture
	afterReads int
	peer       func()
	finished   bool
}

func (s *xuguLatePeer) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	if s.finished || s.afterReads <= 0 {
		return s.xuguFixture.QueryContext(ctx, q, args...)
	}
	s.afterReads--
	if s.afterReads == 0 {
		s.finished = true
		s.peer()
	}
	return s.xuguFixture.QueryContext(ctx, q, args...)
}

// TestXuguWaiterAdoptsCompletedPeer covers the AC-03 "wait then recheck" path:
// the waiting task observes revision 5 recorded by the owner, re-runs the
// read-only verification and never writes.
func TestXuguWaiterAdoptsCompletedPeer(t *testing.T) {
	f := newXuguFixture(t)
	_, err := f.DB.Exec("CREATE TABLE OPENFGA_XUGU_VERSION(version_id INTEGER PRIMARY KEY)")
	require.NoError(t, err)
	// First read happens before the wait loop; the peer finishes during the
	// loop's first recheck.
	s := &xuguLatePeer{xuguFixture: f, afterReads: 2, peer: func() { require.NoError(t, peerBaseline(f.DB)) }}
	require.NoError(t, applyXugu(t.Context(), s, xuguApplyOptions{wait: time.Second, poll: time.Millisecond}))
	require.Empty(t, f.writes)
	_, _, revision, err := xuguRevision(t.Context(), f)
	require.NoError(t, err)
	require.Equal(t, 5, revision)
}

// TestXuguWaiterRejectsCorruptRevision ensures a marker that becomes invalid
// while waiting is reported instead of adopted.
func TestXuguWaiterRejectsCorruptRevision(t *testing.T) {
	f := newXuguFixture(t)
	_, err := f.DB.Exec("CREATE TABLE OPENFGA_XUGU_VERSION(version_id INTEGER PRIMARY KEY)")
	require.NoError(t, err)
	corrupt := func() {
		require.NoError(t, peerBaseline(f.DB))
		_, err := f.DB.Exec("INSERT INTO OPENFGA_XUGU_VERSION VALUES (4)")
		require.NoError(t, err)
	}
	s := &xuguLatePeer{xuguFixture: f, afterReads: 2, peer: corrupt}
	err = applyXugu(t.Context(), s, xuguApplyOptions{wait: time.Second, poll: time.Millisecond})
	require.ErrorContains(t, err, "unexpected xugu revision")
	require.Empty(t, f.writes)
}

// blockingConnector models the SDK: it ignores the caller's context and blocks
// inside the native handshake until released.
type blockingConnector struct {
	release chan struct{}
}

func (c blockingConnector) Connect(context.Context) (driver.Conn, error) {
	<-c.release
	return nil, errors.New("handshake finished after the budget")
}
func (c blockingConnector) Driver() driver.Driver { return blockingDriver{} }

type blockingDriver struct{}

func (blockingDriver) Open(string) (driver.Conn, error) { return nil, errors.New("not used") }
func (blockingDriver) OpenConnector(string) (driver.Connector, error) {
	return blockingConnector{release: budgetTestRelease}, nil
}

var (
	budgetDriverOnce    sync.Once
	budgetTestRelease   = make(chan struct{})
	budgetTestAvailable bool
)

func openBlockingDB(t *testing.T) *sql.DB {
	t.Helper()
	budgetDriverOnce.Do(func() {
		sql.Register("xugu_budget_test", blockingDriver{})
		budgetTestAvailable = true
	})
	if !budgetTestAvailable {
		t.Fatal("blocking test driver unavailable")
	}
	db, err := sql.Open("xugu_budget_test", "ignored")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	return db
}

// A handshake that never answers must not hold the caller past its budget. The
// budget error is explicit about the call being abandoned, not cancelled.
func TestXuguConnectBudgetAbandonsBlockedHandshake(t *testing.T) {
	db := openBlockingDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	conn, err := xuguConnect(ctx, db, 50*time.Millisecond)
	elapsed := time.Since(start)
	require.Nil(t, conn)
	require.ErrorIs(t, err, ErrXuguConnectBudget)
	require.Less(t, elapsed, 2*time.Second, "budget must bound the caller, not the native call")
	// Release the abandoned handshake so the goroutine cannot outlive the test.
	close(budgetTestRelease)
}

// The happy path must return a usable pinned session, so the budget wrapper does
// not change normal migration behaviour.
func TestXuguConnectSuccessPath(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, err := xuguConnect(ctx, db, 5*time.Second)
	require.NoError(t, err)
	require.NotNil(t, conn)
	require.NoError(t, conn.Close())
}

// An already-cancelled context must fail without waiting for the budget.
func TestXuguConnectHonoursCancelledContext(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	start := time.Now()
	conn, err := xuguConnect(ctx, db, time.Minute)
	require.Nil(t, conn)
	require.Error(t, err)
	require.Less(t, time.Since(start), 2*time.Second)
}
