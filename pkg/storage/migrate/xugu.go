package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/openfga/openfga/assets"
	"github.com/openfga/openfga/pkg/storage/xugu"
)

// DefaultXuguLockWait is how long an `xugu` migration waits for another
// deployment task that already owns baseline initialization before reporting
// the contention. Waiting never performs DDL; it only rechecks the marker.
const DefaultXuguLockWait = 30 * time.Second

// defaultXuguClaimPoll is the recheck interval used while waiting.
const defaultXuguClaimPoll = 250 * time.Millisecond

// errXuguClaimHeld reports that another session owns baseline initialization
// and revision 5 was not observed within the configured budget. It is never
// resolved automatically: the marker is left exactly as the owner set it.
var errXuguClaimHeld = errors.New("another xugu migration owns baseline initialization")

// ErrXuguConnectBudget reports that the connection budget elapsed while a
// native SDK call was still running. The call is abandoned, not cancelled: the
// SDK exposes no interruption primitive, so the socket and its thread are
// reclaimed only when the process exits. This bounds the migrate CLI so it
// never runs DDL after the budget; it is not evidence that the SDK call
// stopped, and must not be recorded as cancellation (§AC-10/AC-11).
var ErrXuguConnectBudget = errors.New("xugu connection budget elapsed; the native SDK call cannot be interrupted")

// xuguAbandonDrain bounds how long the abandoned goroutine is watched for a
// late result. It is a cleanup convenience, not a cancellation deadline.
const xuguAbandonDrain = 5 * time.Second

type xuguConnectStage int

const (
	xuguStageConnect xuguConnectStage = iota
	xuguStagePing
)

// xuguConnect acquires one pinned session for the migration. Every stage runs
// in a goroutine so the caller can honour the connection budget even though the
// SDK cannot be interrupted; nothing is executed against the schema here, so a
// budget expiry is guaranteed to happen before any DDL.
func xuguConnect(ctx context.Context, db *sql.DB, budget time.Duration) (*sql.Conn, error) {
	type result struct {
		conn  *sql.Conn
		stage xuguConnectStage
		err   error
	}
	results := make(chan result, 1)
	go func() {
		conn, err := db.Conn(ctx)
		if err != nil {
			results <- result{stage: xuguStageConnect, err: err}
			return
		}
		if err := conn.PingContext(ctx); err != nil {
			_ = conn.Close()
			results <- result{stage: xuguStagePing, err: err}
			return
		}
		results <- result{conn: conn}
	}()
	select {
	case r := <-results:
		switch {
		case r.err != nil && r.stage == xuguStagePing:
			return nil, errors.New("could not ping xugu database")
		case r.err != nil:
			return nil, errors.New("could not connect for xugu migration")
		}
		return r.conn, nil
	case <-ctx.Done():
		// Stop watching for a late success, but release the session if the native
		// call eventually completes while the process is still alive.
		go func() {
			timer := time.NewTimer(xuguAbandonDrain)
			defer timer.Stop()
			select {
			case r := <-results:
				if r.conn != nil {
					_ = r.conn.Close()
				}
			case <-timer.C:
			}
		}()
		return nil, fmt.Errorf("%w after %s", ErrXuguConnectBudget, budget)
	}
}

func migrateXugu(cfg MigrationConfig) error {
	if cfg.TargetVersion != 0 && cfg.TargetVersion != 5 {
		return fmt.Errorf("unsupported xugu migration target %d (only revision 5 is supported)", cfg.TargetVersion)
	}
	if !slices.Contains(sql.Drivers(), "xugu") {
		return xugu.ErrDriverNotRegistered
	}
	uri, err := xugu.OverrideDSNCredentials(cfg.URI, cfg.Username, cfg.Password)
	if err != nil {
		return err
	}
	uri, err = xugu.ApplyLockTimeout(uri, xugu.LockTimeoutFromEnv())
	if err != nil {
		return err
	}
	db, err := sql.Open("xugu", uri)
	if err != nil {
		return errors.New("could not open xugu connection")
	}
	defer db.Close()
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	// The budget covers only connection acquisition. The SDK cannot be
	// interrupted, so xuguConnect returns at the deadline even if the native
	// handshake is still blocked; no DDL has run at that point.
	conn, err := xuguConnect(ctx, db, timeout)
	if err != nil {
		return err
	}
	defer conn.Close()
	// --timeout is the connection budget, not a deadline on schema DDL.
	cancel()
	return applyXugu(context.Background(), conn, xuguApplyOptions{
		wait: cfg.XuguLockWait,
		poll: defaultXuguClaimPoll,
	})
}

// xuguApplyOptions bounds contention between deployment tasks that initialize
// the same database and schema. A non-positive wait checks once and exits
// before any DDL instead of waiting for the session that owns the claim.
type xuguApplyOptions struct {
	wait time.Duration
	poll time.Duration
}

type xuguSession interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

const xuguVersionTable = "OPENFGA_XUGU_VERSION"

var xuguBusinessTables = [...]struct{ name, columns string }{
	{"OPENFGA_TUPLE", "store,object_type,object_id,relation,_user,user_type,ulid,inserted_at,condition_name,condition_context"},
	{"OPENFGA_CHANGELOG", "store,object_type,object_id,relation,_user,condition_name,condition_context,operation,ulid,inserted_at"},
	{"OPENFGA_AUTHORIZATION_MODEL", "store,authorization_model_id,schema_version,type,type_definition,serialized_protobuf"},
	{"OPENFGA_ASSERTION", "store,authorization_model_id,assertions"},
	{"OPENFGA_STORE", "id,name,created_at,updated_at,deleted_at"},
}

// Accept only the observed Xugu 12 diagnostic naming this exact object.
var xuguMissingTable = regexp.MustCompile(`^\[E5021 L[0-9]+ C[0-9]+\] 表或视图(?:[A-Za-z_][A-Za-z0-9_]*\.)?([A-Z_]+)不存在$`)

func xuguAbsent(err error, name string) bool {
	if err == nil {
		return false
	}
	m := xuguMissingTable.FindStringSubmatch(err.Error())
	return len(m) == 2 && m[1] == name
}

// A missing marker is distinct from an existing but empty (unclaimed) marker.
func xuguRevision(ctx context.Context, c xuguSession) (exists bool, count, revision int, err error) {
	rows, err := c.QueryContext(ctx, "SELECT COUNT(*),COALESCE(MIN(version_id),0) FROM "+xuguVersionTable)
	if err != nil {
		if xuguAbsent(err, xuguVersionTable) {
			return false, 0, 0, nil
		}
		return false, 0, 0, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return false, 0, 0, err
		}
		return false, 0, 0, sql.ErrNoRows
	}
	if err := rows.Scan(&count, &revision); err != nil {
		return false, 0, 0, err
	}
	if rows.Next() {
		return false, 0, 0, errors.New("unexpected extra aggregate row")
	}
	return true, count, revision, rows.Err()
}

func checkXuguTables(ctx context.Context, c xuguSession, wantPresent bool) error {
	for _, t := range xuguBusinessTables {
		cols := "1"
		if wantPresent {
			cols = t.columns
		}
		rows, err := c.QueryContext(ctx, "SELECT "+cols+" FROM "+t.name+" WHERE 1=0")
		if err != nil {
			if !wantPresent && xuguAbsent(err, t.name) {
				continue
			}
			return fmt.Errorf("probe %s: %w", t.name, err)
		}
		nonempty := rows.Next()
		iterErr := rows.Err()
		closeErr := rows.Close()
		if iterErr != nil {
			return fmt.Errorf("probe %s: %w", t.name, iterErr)
		}
		if closeErr != nil {
			return fmt.Errorf("close probe %s: %w", t.name, closeErr)
		}
		if !wantPresent {
			return fmt.Errorf("unclaimed xugu table %s; manual inspection required", t.name)
		}
		if nonempty {
			return fmt.Errorf("unexpected row in no-data probe of %s", t.name)
		}
	}
	return nil
}

func applyXugu(ctx context.Context, c xuguSession, opts xuguApplyOptions) error {
	exists, count, revision, err := xuguRevision(ctx, c)
	if err != nil {
		return fmt.Errorf("read xugu revision: %w", err)
	}
	switch {
	case exists && count == 1 && revision == 5:
		// Already applied: read-only projection of the required columns.
		return checkXuguTables(ctx, c, true)
	case exists && count == 0:
		// The marker exists without a revision. Either another deployment task
		// is running the baseline or a previous run stopped right after creating
		// the marker. Never adopt it here: wait for the owner, then require
		// inspection instead of resuming a possibly partial schema.
		return xuguAwaitClaim(ctx, c, opts)
	case exists:
		return fmt.Errorf("unexpected xugu revision (rows %d, minimum %d); manual inspection required", count, revision)
	}

	// Fresh schema: finish every read-only check before the first DDL so a
	// foreign or leftover object still fails without any write.
	if err := checkXuguTables(ctx, c, false); err != nil {
		return err
	}

	markerDDL, baselineDDL, err := xuguBaselineDDL()
	if err != nil {
		return err
	}

	// Creating the reserved marker table is the claim itself: DDL is atomic in
	// the server, so when deployment tasks race on one schema exactly one
	// CREATE succeeds and only that session may run the baseline DDL.
	if _, err := c.ExecContext(ctx, markerDDL); err != nil {
		// A failed CREATE is ambiguous without the server's error catalog: probe
		// the marker again. If it now exists, another session owns the claim and
		// this session may only wait for it and recheck.
		won, _, _, probeErr := xuguRevision(ctx, c)
		if probeErr == nil && won {
			return xuguAwaitClaim(ctx, c, opts)
		}
		return fmt.Errorf("create xugu version marker failed; manual inspection required: %w", err)
	}

	for i, q := range baselineDDL {
		if _, err := c.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("xugu baseline CREATE step %d failed; manual inspection required: %w", i+1, err)
		}
	}
	if err := checkXuguTables(ctx, c, true); err != nil {
		return fmt.Errorf("verify xugu baseline before recording revision: %w", err)
	}
	exists, count, _, err = xuguRevision(ctx, c)
	if err != nil {
		return fmt.Errorf("verify new xugu marker: %w", err)
	}
	if !exists || count != 0 {
		return errors.New("expected a new empty xugu marker; manual inspection required")
	}
	if _, err := c.ExecContext(ctx, "INSERT INTO "+xuguVersionTable+" (version_id) VALUES (5)"); err != nil {
		return fmt.Errorf("xugu revision write failed; manual inspection required: %w", err)
	}
	exists, count, revision, err = xuguRevision(ctx, c)
	if err != nil {
		return fmt.Errorf("verify xugu revision: %w", err)
	}
	if !exists || count != 1 || revision != 5 {
		return errors.New("xugu revision not verified; manual inspection required")
	}
	return nil
}

// xuguAwaitClaim handles a session that does not own the claim. It waits within
// the configured budget for the owner to record revision 5, then re-runs the
// read-only verification so a completed peer lets this session exit cleanly.
// It never runs DDL, writes a revision or repairs the marker.
func xuguAwaitClaim(ctx context.Context, c xuguSession, opts xuguApplyOptions) error {
	poll := opts.poll
	if poll <= 0 {
		poll = defaultXuguClaimPoll
	}
	deadline := time.Now().Add(opts.wait)
	for {
		exists, count, revision, err := xuguRevision(ctx, c)
		if err != nil {
			return fmt.Errorf("recheck xugu revision: %w", err)
		}
		switch {
		case exists && count == 1 && revision == 5:
			return checkXuguTables(ctx, c, true)
		case !exists || count != 0:
			return fmt.Errorf("unexpected xugu revision (rows %d, minimum %d); manual inspection required", count, revision)
		}
		if opts.wait <= 0 {
			return fmt.Errorf("%w; revision 5 is not recorded and waiting is disabled", errXuguClaimHeld)
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return fmt.Errorf("%w; revision 5 was not recorded within %s, so manual inspection is required if no other migration is running", errXuguClaimHeld, opts.wait)
		}
		timer := time.NewTimer(min(poll, remaining))
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("%w: %w", errXuguClaimHeld, ctx.Err())
		case <-timer.C:
		}
	}
}

// xuguMarkerStatement identifies the marker table in the embedded baseline. It
// is created first because its CREATE is the claim; the remaining statements
// run only after the claim succeeds.
var xuguMarkerStatement = regexp.MustCompile(`(?i)^CREATE TABLE OPENFGA_XUGU_VERSION\b`)

// xuguBaselineDDL splits the embedded baseline into the marker statement and
// the remaining statements in file order.
func xuguBaselineDDL() (string, []string, error) {
	ddl, err := assets.EmbedMigrations.ReadFile(assets.XuguBaseline)
	if err != nil {
		return "", nil, err
	}
	var marker string
	var rest []string
	for _, raw := range strings.Split(string(ddl), ";") {
		q := strings.TrimSpace(raw)
		if q == "" {
			continue
		}
		if xuguMarkerStatement.MatchString(q) {
			if marker != "" {
				return "", nil, errors.New("xugu baseline defines the version marker more than once; manual inspection required")
			}
			marker = q
			continue
		}
		rest = append(rest, q)
	}
	if marker == "" {
		return "", nil, errors.New("xugu baseline is missing the version marker; manual inspection required")
	}
	return marker, rest, nil
}
