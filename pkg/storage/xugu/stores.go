package xugu

import (
	"context"
	"database/sql"
	"time"

	sq "github.com/Masterminds/squirrel"
	"google.golang.org/protobuf/types/known/timestamppb"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"

	"github.com/openfga/openfga/pkg/storage"
)

func scanStore(row scanner) (*openfgav1.Store, error) {
	var id, name string
	var created, updated time.Time
	if err := row.Scan(&id, &name, &created, &updated); err != nil {
		return nil, sqlError(err)
	}
	return &openfgav1.Store{Id: id, Name: name, CreatedAt: timestamppb.New(created), UpdatedAt: timestamppb.New(updated)}, nil
}

const storeByID = "SELECT id,name,created_at,updated_at FROM OPENFGA_STORE WHERE id=? AND deleted_at IS NULL"

func (s *Datastore) CreateStore(ctx context.Context, store *openfgav1.Store) (*openfgav1.Store, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, sqlError(err)
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "INSERT INTO OPENFGA_STORE (id,name,created_at,updated_at,deleted_at) VALUES (?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,NULL)", store.GetId(), store.GetName()); err != nil {
		return nil, sqlError(err)
	}
	out, err := scanStore(tx.QueryRowContext(ctx, storeByID, store.GetId()))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, sqlError(err)
	}
	return out, nil
}

func (s *Datastore) GetStore(ctx context.Context, id string) (*openfgav1.Store, error) {
	return scanStore(s.db.QueryRowContext(ctx, storeByID, id))
}

func (s *Datastore) DeleteStore(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE OPENFGA_STORE SET deleted_at=CURRENT_TIMESTAMP WHERE id=? AND deleted_at IS NULL", id)
	return sqlError(err)
}

func (s *Datastore) ListStores(ctx context.Context, o storage.ListStoresOptions) ([]*openfgav1.Store, string, error) {
	q := s.sb.Select("id", "name", "created_at", "updated_at").From("OPENFGA_STORE").Where(sq.Eq{"deleted_at": nil}).OrderBy("id")
	if len(o.IDs) > 0 {
		q = q.Where(sq.Eq{"id": o.IDs})
	}
	if o.Name != "" {
		q = q.Where(sq.Eq{"name": o.Name})
	}
	p := o.Pagination
	if p.From != "" {
		q = q.Where(sq.GtOrEq{"id": p.From})
	}
	if p.PageSize > 0 {
		q = q.Limit(uint64(p.PageSize) + 1)
	}
	rows, err := q.QueryContext(ctx)
	if err != nil {
		return nil, "", sqlError(err)
	}
	defer rows.Close()
	var stores []*openfgav1.Store
	for rows.Next() {
		st, err := scanStore(rows)
		if err != nil {
			return nil, "", err
		}
		if p.PageSize > 0 && len(stores) == p.PageSize {
			return stores, st.GetId(), nil
		}
		stores = append(stores, st)
	}
	return stores, "", sqlError(rows.Err())
}
