package xugu

import "strings"

type lockKey struct{ objectType, objectID, relation, user, userType string }

// Xugu does not match the row-constructor IN used by other backends. Append
// store outside the disjunction so every candidate belongs to the same tenant.
func lockQuery(store string, keys []lockKey) (string, []any) {
	const pred = "(object_type=? AND object_id=? AND relation=? AND _user=? AND user_type=?)"
	clauses := make([]string, len(keys))
	args := make([]any, 1, 1+5*len(keys))
	args[0] = store
	for i, k := range keys {
		clauses[i] = pred
		args = append(args, k.objectType, k.objectID, k.relation, k.user, k.userType)
	}
	return "SELECT object_type,object_id,relation,_user,condition_name,condition_context FROM OPENFGA_TUPLE WHERE store=? AND (" + strings.Join(clauses, " OR ") + ") FOR UPDATE", args
}
