package xugu

import (
	"context"
	"errors"
	"strings"

	sq "github.com/Masterminds/squirrel"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"

	"github.com/openfga/openfga/pkg/storage"
	"github.com/openfga/openfga/pkg/storage/sqlcommon"
	"github.com/openfga/openfga/pkg/tuple"
)

func (s *Datastore) tuples(store string, conditions []string) sq.SelectBuilder {
	q := s.sb.Select(sqlcommon.SQLIteratorColumns()...).From("OPENFGA_TUPLE").Where(sq.Eq{"store": store})
	if len(conditions) > 0 {
		q = q.Where(sq.Eq{"COALESCE(condition_name,'')": conditions})
	}
	return q
}

func objectFilter(q sq.SelectBuilder, object, relation string) sq.SelectBuilder {
	typ, id := tuple.SplitObject(object)
	if typ != "" {
		q = q.Where(sq.Eq{"object_type": typ})
	}
	if id != "" {
		q = q.Where(sq.Eq{"object_id": id})
	}
	if relation != "" {
		q = q.Where(sq.Eq{"relation": relation})
	}
	return q
}

// Use a literal escape distinct from backslash to keep underscores in type and relation names literal.
var escapeLike = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")

// The generic iterator strips cancellation from its iteration context when
// opening rows. Bind the query to the owning request instead: cancelling it
// must also cancel database/sql rows, including after the first result.
type requestQuery struct {
	ctx context.Context
	q   sq.SelectBuilder
}

func (r requestQuery) GetRows(context.Context) (sqlcommon.Rows, error) {
	return r.q.QueryContext(r.ctx)
}
func iterator(ctx context.Context, q sq.SelectBuilder) *sqlcommon.SQLTupleIterator {
	return sqlcommon.NewSQLTupleIterator(requestQuery{ctx, q}, sqlError)
}

func (s *Datastore) read(store string, f storage.ReadFilter) sq.SelectBuilder {
	q := objectFilter(s.tuples(store, f.Conditions), f.Object, f.Relation)
	if f.User != "" {
		typ, id, _ := tuple.ToUserParts(f.User)
		if id == "" {
			q = q.Where("_user LIKE ? ESCAPE '!'", escapeLike.Replace(typ)+":%")
		} else {
			q = q.Where(sq.Eq{"_user": f.User})
		}
	}
	return q
}

func (s *Datastore) Read(ctx context.Context, store string, f storage.ReadFilter, _ storage.ReadOptions) (storage.TupleIterator, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return iterator(ctx, s.read(store, f)), nil
}

func (s *Datastore) ReadPage(ctx context.Context, store string, f storage.ReadFilter, o storage.ReadPageOptions) ([]*openfgav1.Tuple, string, error) {
	q := s.read(store, f).OrderBy("ulid")
	if o.Pagination.From != "" {
		q = q.Where(sq.GtOrEq{"ulid": o.Pagination.From})
	}
	if o.Pagination.PageSize > 0 {
		q = q.Limit(uint64(o.Pagination.PageSize) + 1)
	}
	it := iterator(ctx, q)
	defer it.Stop()
	return it.ToArray(ctx, o.Pagination)
}

func (s *Datastore) ReadUserTuple(ctx context.Context, store string, f storage.ReadUserTupleFilter, _ storage.ReadUserTupleOptions) (*openfgav1.Tuple, error) {
	typ, id := tuple.SplitObject(f.Object)
	q := s.tuples(store, f.Conditions).Where(sq.Eq{"object_type": typ, "object_id": id, "relation": f.Relation, "_user": f.User, "user_type": tuple.GetUserTypeFromUser(f.User)})
	it := iterator(ctx, q)
	defer it.Stop()
	t, err := it.Next(ctx)
	if errors.Is(err, storage.ErrIteratorDone) {
		return nil, storage.ErrNotFound
	}
	return t, err
}

func (s *Datastore) ReadUsersetTuples(ctx context.Context, store string, f storage.ReadUsersetTuplesFilter, _ storage.ReadUsersetTuplesOptions) (storage.TupleIterator, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	q := objectFilter(s.tuples(store, f.Conditions), f.Object, f.Relation).Where(sq.Eq{"user_type": tuple.UserSet})
	if len(f.AllowedUserTypeRestrictions) > 0 {
		or := sq.Or{}
		for _, r := range f.AllowedUserTypeRestrictions {
			switch r.GetRelationOrWildcard().(type) {
			case *openfgav1.RelationReference_Relation:
				or = append(or, sq.Expr("_user LIKE ? ESCAPE '!'", escapeLike.Replace(r.GetType())+":%#"+escapeLike.Replace(r.GetRelation())))
			case *openfgav1.RelationReference_Wildcard:
				or = append(or, sq.Eq{"_user": r.GetType() + ":*"})
			}
		}
		q = q.Where(or)
	}
	return iterator(ctx, q), nil
}

func (s *Datastore) ReadStartingWithUser(ctx context.Context, store string, f storage.ReadStartingWithUserFilter, o storage.ReadStartingWithUserOptions) (storage.TupleIterator, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if f.ObjectIDs != nil && f.ObjectIDs.Size() == 0 {
		return storage.NewStaticTupleIterator(nil), nil
	}
	users := make([]string, 0, len(f.UserFilter))
	for _, u := range f.UserFilter {
		v := u.GetObject()
		if r := u.GetRelation(); r != "" {
			v += "#" + r
		}
		users = append(users, v)
	}
	q := s.tuples(store, f.Conditions).Where(sq.Eq{"object_type": f.ObjectType, "relation": f.Relation, "_user": users})
	if f.ObjectIDs != nil {
		q = q.Where(sq.Eq{"object_id": f.ObjectIDs.Values()})
	}
	if o.WithResultsSortedAscending {
		q = q.OrderBy("object_id")
	}
	return iterator(ctx, q), nil
}
