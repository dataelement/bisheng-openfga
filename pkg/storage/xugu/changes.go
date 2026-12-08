package xugu

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	sq "github.com/Masterminds/squirrel"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"

	"github.com/openfga/openfga/pkg/storage"
	"github.com/openfga/openfga/pkg/storage/sqlcommon"
)

func (s *Datastore) ReadChanges(ctx context.Context, store string, f storage.ReadChangesFilter, o storage.ReadChangesOptions) ([]*openfgav1.TupleChange, string, error) {
	q := s.sb.Select("ulid", "object_type", "object_id", "relation", "_user", "operation", "condition_name", "condition_context", "CAST(UNIX_TIMESTAMP(SYS_EXTRACT_UTC(CAST(inserted_at AS TIMESTAMP WITH TIME ZONE))) * 1000 AS BIGINT) AS change_us").From("OPENFGA_CHANGELOG").Where(sq.Eq{"store": store})
	if f.HorizonOffset != 0 {
		// Keep the time comparison on the database clock, without a lossy
		// timestamp round trip through the SDK's default text representation.
		q = q.Where("inserted_at <= TIMESTAMPADD(MICROSECOND, " + strconv.FormatInt(-f.HorizonOffset.Microseconds(), 10) + ", CURRENT_TIMESTAMP)")
	} else {
		q = q.Where("inserted_at <= CURRENT_TIMESTAMP")
	}
	if f.ObjectType != "" {
		q = q.Where(sq.Eq{"object_type": f.ObjectType})
	}
	if o.SortDesc {
		q = q.OrderBy("ulid DESC")
	} else {
		q = q.OrderBy("ulid ASC")
	}
	if o.Pagination.From != "" {
		q = sqlcommon.AddFromUlid(q, o.Pagination.From, o.SortDesc)
	}
	if o.Pagination.PageSize > 0 {
		q = q.Limit(uint64(o.Pagination.PageSize))
	}
	rows, err := q.QueryContext(ctx)
	if err != nil {
		return nil, "", sqlError(err)
	}
	defer rows.Close()
	var changes []*openfgav1.TupleChange
	var cursor string
	for rows.Next() {
		var r storage.TupleRecord
		var name sql.NullString
		var data []byte
		var op openfgav1.TupleOperation
		var changeUS int64
		if err := rows.Scan(&cursor, &r.ObjectType, &r.ObjectID, &r.Relation, &r.User, &op, &name, &data, &changeUS); err != nil {
			return nil, "", sqlError(err)
		}
		r.InsertedAt = time.UnixMicro(changeUS).UTC()
		if r.InsertedAt.IsZero() {
			return nil, "", errors.New("xugu: invalid change timestamp")
		}
		r.ConditionName = name.String
		if len(data) > 0 {
			r.ConditionContext = &structpb.Struct{}
			if err := proto.Unmarshal(data, r.ConditionContext); err != nil {
				return nil, "", err
			}
		}
		changes = append(changes, &openfgav1.TupleChange{TupleKey: r.AsTuple().GetKey(), Operation: op, Timestamp: timestamppb.New(r.InsertedAt)})
	}
	if err := rows.Err(); err != nil {
		return nil, "", sqlError(err)
	}
	if len(changes) == 0 {
		return nil, "", storage.ErrNotFound
	}
	return changes, cursor, nil
}
