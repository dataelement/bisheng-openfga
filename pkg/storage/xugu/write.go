package xugu

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/oklog/ulid/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"

	"github.com/openfga/openfga/pkg/storage"
	"github.com/openfga/openfga/pkg/storage/sqlcommon"
	"github.com/openfga/openfga/pkg/tuple"
)

type tupleFields interface {
	GetObject() string
	GetUser() string
	GetRelation() string
}

func keyOf(t tupleFields) lockKey {
	typ, id := tuple.SplitObject(t.GetObject())
	return lockKey{typ, id, t.GetRelation(), t.GetUser(), string(tuple.GetUserTypeFromUser(t.GetUser()))}
}

func sortedKeys(deletes storage.Deletes, writes storage.Writes) []lockKey {
	seen := map[lockKey]struct{}{}
	for _, t := range deletes {
		seen[keyOf(t)] = struct{}{}
	}
	for _, t := range writes {
		seen[keyOf(t)] = struct{}{}
	}
	keys := make([]lockKey, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b lockKey) int {
		return cmp.Or(cmp.Compare(a.objectType, b.objectType), cmp.Compare(a.objectID, b.objectID), cmp.Compare(a.relation, b.relation), cmp.Compare(a.user, b.user), cmp.Compare(a.userType, b.userType))
	})
	return keys
}

func lockExisting(ctx context.Context, tx *sql.Tx, store string, keys []lockKey, existing map[lockKey]*openfgav1.RelationshipCondition) error {
	query, args := lockQuery(store, keys)
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	// The native SDK driver appends a ROWID column to FOR UPDATE results; the
	// pure-Go driver does not. Scan the six known columns and absorb any surplus
	// so the query works on both.
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	surplus := max(0, len(cols)-6)
	for rows.Next() {
		var k lockKey
		var name sql.NullString
		var data []byte
		dest := []any{&k.objectType, &k.objectID, &k.relation, &k.user, &name, &data}
		for i := 0; i < surplus; i++ {
			var ignored any
			dest = append(dest, &ignored)
		}
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		k.userType = string(tuple.GetUserTypeFromUser(k.user))
		var condition *openfgav1.RelationshipCondition
		if name.String != "" {
			condition = &openfgav1.RelationshipCondition{Name: name.String}
			if len(data) > 0 {
				condition.Context = &structpb.Struct{}
				if err := proto.Unmarshal(data, condition.Context); err != nil {
					return err
				}
			}
		}
		existing[k] = condition
	}
	return rows.Err()
}

func sameCondition(a, b *openfgav1.RelationshipCondition) bool {
	return a.GetName() == b.GetName() && (len(a.GetContext().GetFields()) == 0 && len(b.GetContext().GetFields()) == 0 || proto.Equal(a.GetContext(), b.GetContext()))
}

const insertTuple = `INSERT INTO OPENFGA_TUPLE (store,object_type,object_id,relation,_user,user_type,condition_name,condition_context,ulid,inserted_at) VALUES (?,?,?,?,?,?,?,?,?,CURRENT_TIMESTAMP)`
const insertChange = `INSERT INTO OPENFGA_CHANGELOG (store,object_type,object_id,relation,_user,condition_name,condition_context,operation,ulid,inserted_at) VALUES (?,?,?,?,?,?,?,?,?,CURRENT_TIMESTAMP)`

func (s *Datastore) Write(ctx context.Context, store string, deletes storage.Deletes, writes storage.Writes, opts ...storage.TupleWriteOption) error {
	keys := sortedKeys(deletes, writes)
	if len(keys) == 0 {
		return ctx.Err()
	}
	options := storage.NewTupleWriteOptions(opts...)
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return sqlError(err)
	}
	defer tx.Rollback()
	existing := make(map[lockKey]*openfgav1.RelationshipCondition, len(keys))
	for batch := range slices.Chunk(keys, storage.DefaultMaxTuplesPerWrite) {
		if err := lockExisting(ctx, tx, store, batch, existing); err != nil {
			return sqlError(err)
		}
	}
	ts := ulid.Timestamp(time.Now())
	nextID := func() string { return ulid.MustNew(ts, ulid.DefaultEntropy()).String() }
	for _, t := range deletes {
		k := keyOf(t)
		if _, ok := existing[k]; !ok {
			if options.OnMissingDelete == storage.OnMissingDeleteIgnore {
				continue
			}
			return storage.InvalidWriteInputError(t, openfgav1.TupleOperation_TUPLE_OPERATION_DELETE)
		}
		res, err := tx.ExecContext(ctx, "DELETE FROM OPENFGA_TUPLE WHERE store=? AND object_type=? AND object_id=? AND relation=? AND _user=? AND user_type=?", store, k.objectType, k.objectID, k.relation, k.user, k.userType)
		if err != nil {
			return sqlError(err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return sqlError(err)
		}
		if n != 1 {
			return storage.ErrWriteConflictOnDelete
		}
		if _, err = tx.ExecContext(ctx, insertChange, store, k.objectType, k.objectID, k.relation, k.user, "", nil, int32(openfgav1.TupleOperation_TUPLE_OPERATION_DELETE), nextID()); err != nil {
			return sqlError(err)
		}
	}
	for _, t := range writes {
		k := keyOf(t)
		if old, ok := existing[k]; ok {
			if options.OnDuplicateInsert != storage.OnDuplicateInsertIgnore {
				return storage.InvalidWriteInputError(t, openfgav1.TupleOperation_TUPLE_OPERATION_WRITE)
			}
			if !sameCondition(old, t.GetCondition()) {
				return storage.TupleConditionConflictError(t)
			}
			continue
		}
		name, encoded, err := sqlcommon.MarshalRelationshipCondition(t.GetCondition())
		if err != nil {
			return err
		}
		var blob any
		if len(encoded) > 0 {
			blob = encoded
		}
		id := nextID()
		if _, err = tx.ExecContext(ctx, insertTuple, store, k.objectType, k.objectID, k.relation, k.user, k.userType, name, blob, id); err != nil {
			mapped := sqlError(err)
			if errors.Is(mapped, storage.ErrCollision) {
				return storage.ErrWriteConflictOnInsert
			}
			return mapped
		}
		if _, err = tx.ExecContext(ctx, insertChange, store, k.objectType, k.objectID, k.relation, k.user, name, blob, int32(openfgav1.TupleOperation_TUPLE_OPERATION_WRITE), id); err != nil {
			return sqlError(err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return sqlError(tx.Commit())
}
