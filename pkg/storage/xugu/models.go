package xugu

import (
	"context"
	"database/sql"
	"errors"

	sq "github.com/Masterminds/squirrel"
	"google.golang.org/protobuf/proto"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"

	"github.com/openfga/openfga/pkg/storage"
)

func (s *Datastore) WriteAuthorizationModel(ctx context.Context, store string, m *openfgav1.AuthorizationModel) error {
	if len(m.GetTypeDefinitions()) == 0 {
		return nil
	}
	data, err := proto.Marshal(m)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "INSERT INTO OPENFGA_AUTHORIZATION_MODEL (store,authorization_model_id,schema_version,type,type_definition,serialized_protobuf) VALUES (?,?,?,?,?,?)", store, m.GetId(), m.GetSchemaVersion(), "", nil, data)
	return sqlError(err)
}

func (s *Datastore) models(store string) sq.SelectBuilder {
	return s.sb.Select("serialized_protobuf").From("OPENFGA_AUTHORIZATION_MODEL").Where(sq.Eq{"store": store})
}

type scanner interface{ Scan(...any) error }

func scanModel(row scanner) (*openfgav1.AuthorizationModel, error) {
	var b []byte
	if err := row.Scan(&b); err != nil {
		return nil, sqlError(err)
	}
	if len(b) == 0 {
		return nil, errors.New("xugu: missing serialized model")
	}
	var m openfgav1.AuthorizationModel
	if err := proto.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

func (s *Datastore) ReadAuthorizationModel(ctx context.Context, store, id string) (*openfgav1.AuthorizationModel, error) {
	return scanModel(s.models(store).Where(sq.Eq{"authorization_model_id": id}).QueryRowContext(ctx))
}

func (s *Datastore) FindLatestAuthorizationModel(ctx context.Context, store string) (*openfgav1.AuthorizationModel, error) {
	return scanModel(s.models(store).OrderBy("authorization_model_id DESC").Limit(1).QueryRowContext(ctx))
}

func (s *Datastore) ReadAuthorizationModels(ctx context.Context, store string, o storage.ReadAuthorizationModelsOptions) ([]*openfgav1.AuthorizationModel, string, error) {
	p := o.Pagination
	q := s.models(store).OrderBy("authorization_model_id DESC")
	if p.From != "" {
		q = q.Where(sq.LtOrEq{"authorization_model_id": p.From})
	}
	if p.PageSize > 0 {
		q = q.Limit(uint64(p.PageSize) + 1)
	}
	rows, err := q.QueryContext(ctx)
	if err != nil {
		return nil, "", sqlError(err)
	}
	defer rows.Close()
	var models []*openfgav1.AuthorizationModel
	for rows.Next() {
		m, err := scanModel(rows)
		if err != nil {
			return nil, "", err
		}
		if p.PageSize > 0 && len(models) == p.PageSize {
			return models, m.GetId(), nil
		}
		models = append(models, m)
	}
	return models, "", sqlError(rows.Err())
}

// Delete and insert in one transaction instead of relying on a foreign upsert dialect.
func (s *Datastore) WriteAssertions(ctx context.Context, store, id string, assertions []*openfgav1.Assertion) error {
	data, err := proto.Marshal(&openfgav1.Assertions{Assertions: assertions})
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return sqlError(err)
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM OPENFGA_ASSERTION WHERE store=? AND authorization_model_id=?", store, id); err != nil {
		return sqlError(err)
	}
	if len(data) > 0 {
		if _, err = tx.ExecContext(ctx, "INSERT INTO OPENFGA_ASSERTION (store,authorization_model_id,assertions) VALUES (?,?,?)", store, id, data); err != nil {
			return sqlError(err)
		}
	}
	return sqlError(tx.Commit())
}

func (s *Datastore) ReadAssertions(ctx context.Context, store, id string) ([]*openfgav1.Assertion, error) {
	var data []byte
	err := s.db.QueryRowContext(ctx, "SELECT assertions FROM OPENFGA_ASSERTION WHERE store=? AND authorization_model_id=?", store, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return []*openfgav1.Assertion{}, nil
	}
	if err != nil {
		return nil, sqlError(err)
	}
	var a openfgav1.Assertions
	if err := proto.Unmarshal(data, &a); err != nil {
		return nil, err
	}
	return a.GetAssertions(), nil
}
