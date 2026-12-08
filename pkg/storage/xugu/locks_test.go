package xugu

import (
	"reflect"
	"testing"
)

func TestLockQuery(t *testing.T) {
	keys := []lockKey{{"doc", "a", "reader", "user:2", "user"}, {"doc", "b", "reader", "user:1", "user"}}
	q, args := lockQuery("tenant", keys)
	const pred = "(object_type=? AND object_id=? AND relation=? AND _user=? AND user_type=?)"
	if q != "SELECT object_type,object_id,relation,_user,condition_name,condition_context FROM OPENFGA_TUPLE WHERE store=? AND ("+pred+" OR "+pred+") FOR UPDATE" {
		t.Fatalf("unexpected SQL %s", q)
	}
	if !reflect.DeepEqual(args, []any{"tenant", "doc", "a", "reader", "user:2", "user", "doc", "b", "reader", "user:1", "user"}) {
		t.Fatalf("unexpected bindings: %#v", args)
	}
}
