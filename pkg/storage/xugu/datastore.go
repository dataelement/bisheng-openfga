package xugu

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	sq "github.com/Masterminds/squirrel"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"

	"github.com/openfga/openfga/pkg/storage"
	"github.com/openfga/openfga/pkg/storage/sqlcommon"
)

// ErrDriverNotRegistered is retained for callers that referenced it, but it is
// no longer reachable: the pure-Go driver registers itself in every build, so no
// build can lack the driver. Kept to avoid breaking external references.
var ErrDriverNotRegistered = errors.New("xugu requires a build with the Xugu driver registered")

type Datastore struct {
	db                  *sql.DB
	sb                  sq.StatementBuilderType
	maxTuples, maxTypes int
	collector           prometheus.Collector
}

var _ storage.OpenFGADatastore = (*Datastore)(nil)

func New(uri string, cfg *sqlcommon.Config) (*Datastore, error) {
	if !slices.Contains(sql.Drivers(), "xugu") {
		return nil, ErrDriverNotRegistered
	}
	uri, err := OverrideDSNCredentials(uri, cfg.Username, cfg.Password)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("xugu", uri)
	if err != nil {
		return nil, errors.New("could not open xugu connection")
	}
	ds, err := NewWithDB(db, cfg)
	if err != nil {
		_ = db.Close()
	}
	return ds, err
}

func NewWithDB(db *sql.DB, cfg *sqlcommon.Config) (*Datastore, error) {
	db.SetMaxOpenConns(cfg.MaxOpenConns)
	if cfg.MaxIdleConns != 0 {
		db.SetMaxIdleConns(cfg.MaxIdleConns)
	}
	db.SetConnMaxIdleTime(cfg.ConnMaxIdleTime)
	db.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		return nil, errors.New("could not ping xugu database")
	}
	ds := &Datastore{db: db, sb: sq.StatementBuilder.RunWith(db), maxTuples: cfg.MaxTuplesPerWriteField, maxTypes: cfg.MaxTypesPerModelField}
	if cfg.ExportMetrics {
		ds.collector = collectors.NewDBStatsCollector(db, "openfga")
		if err := prometheus.Register(ds.collector); err != nil {
			return nil, err
		}
	}
	return ds, nil
}

func (s *Datastore) Close() {
	if s.collector != nil {
		prometheus.Unregister(s.collector)
	}
	_ = s.db.Close()
}

func (s *Datastore) MaxTuplesPerWrite() int             { return s.maxTuples }
func (s *Datastore) MaxTypesPerAuthorizationModel() int { return s.maxTypes }
func (s *Datastore) IsReady(ctx context.Context) (storage.ReadinessStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var count, minVersion int
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*),COALESCE(MIN(version_id),0) FROM OPENFGA_XUGU_VERSION").Scan(&count, &minVersion)
	if err != nil {
		return storage.ReadinessStatus{}, err
	}
	if count != 1 || minVersion != 5 {
		return storage.ReadinessStatus{Message: "xugu requires schema revision 5"}, nil
	}
	// Revision 5 alone cannot distinguish an old unprefixed schema or a partial baseline.
	// Resolve the required columns without reading business rows or querying the catalog.
	for _, q := range [...]string{
		"SELECT store,object_type,object_id,relation,_user,user_type,ulid,inserted_at,condition_name,condition_context FROM OPENFGA_TUPLE WHERE 1=0",
		"SELECT store,object_type,object_id,relation,_user,condition_name,condition_context,operation,ulid,inserted_at FROM OPENFGA_CHANGELOG WHERE 1=0",
		"SELECT id,name,created_at,updated_at,deleted_at FROM OPENFGA_STORE WHERE 1=0",
		"SELECT store,authorization_model_id,assertions FROM OPENFGA_ASSERTION WHERE 1=0",
		"SELECT store,authorization_model_id,schema_version,type,type_definition,serialized_protobuf FROM OPENFGA_AUTHORIZATION_MODEL WHERE 1=0",
	} {
		// With an empty result Scan returns ErrNoRows before scanning any columns.
		err := s.db.QueryRowContext(ctx, q).Scan()
		if !errors.Is(err, sql.ErrNoRows) {
			return storage.ReadinessStatus{}, fmt.Errorf("xugu schema probe: %w", err)
		}
	}
	return storage.ReadinessStatus{IsReady: true}, nil
}

func sqlError(err error, _ ...interface{}) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return storage.ErrNotFound
	}
	// Server codes reach us as an error string, not a Go type. Neither driver
	// documents a stable wrapper, so match the bracketed code wherever it sits:
	// the native SDK driver prefixes it, the pure-Go driver wraps it in its own
	// "xugu: ..." text.
	if strings.Contains(err.Error(), "[E13001]") {
		return fmt.Errorf("%w: %w", storage.ErrCollision, err)
	}
	return fmt.Errorf("xugu: %w", err)
}
