package storagewrappersutil

import (
	"testing"

	"github.com/openfga/openfga/pkg/storage"
)

// TestReadStartingWithUserKeyIncludesConditions pins the property that made the
// shared-iterator cache return wrong results for conditional tuples: two reads
// that differ only by filter.Conditions must not collide on the same key.
//
// Colliding keys are not merely a cache miss — the first reader's tuples get
// served to the second, which is how a query expecting zero results (its
// condition no longer exists) saw an Internal Server Error instead.
func TestReadStartingWithUserKeyIncludesConditions(t *testing.T) {
	base := storage.ReadStartingWithUserFilter{
		ObjectType: "document",
		Relation:   "viewer",
		UserFilter: nil,
	}

	withoutConditions, err := ReadStartingWithUserKey("store-1", base)
	if err != nil {
		t.Fatalf("key without conditions: %v", err)
	}

	withOld, err := ReadStartingWithUserKey("store-1", storage.ReadStartingWithUserFilter{
		ObjectType: base.ObjectType,
		Relation:   base.Relation,
		Conditions: []string{"oldcondition"},
	})
	if err != nil {
		t.Fatalf("key with one condition: %v", err)
	}

	withNew, err := ReadStartingWithUserKey("store-1", storage.ReadStartingWithUserFilter{
		ObjectType: base.ObjectType,
		Relation:   base.Relation,
		Conditions: []string{"newcondition"},
	})
	if err != nil {
		t.Fatalf("key with another condition: %v", err)
	}

	if withoutConditions == withOld {
		t.Errorf("nil conditions and [oldcondition] share a key (%q); a conditional read would reuse an unconditional result", withoutConditions)
	}
	if withOld == withNew {
		t.Errorf("[oldcondition] and [newcondition] share a key (%q); results leak across condition filters", withOld)
	}
}

// TestReadStartingWithUserKeyConditionOrderIsIrrelevant documents that the
// condition set is a set: the same conditions in a different order must map to
// one key, otherwise the cache fragments without improving correctness.
func TestReadStartingWithUserKeyConditionOrderIsIrrelevant(t *testing.T) {
	ab, err := ReadStartingWithUserKey("store-1", storage.ReadStartingWithUserFilter{
		ObjectType: "document", Relation: "viewer", Conditions: []string{"a", "b"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ba, err := ReadStartingWithUserKey("store-1", storage.ReadStartingWithUserFilter{
		ObjectType: "document", Relation: "viewer", Conditions: []string{"b", "a"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if ab != ba {
		t.Errorf("condition order changes the key: %q vs %q", ab, ba)
	}
}

// TestReadStartingWithUserKeyDistinguishesStores guards the basic isolation
// property that must not regress while conditions are added to the key.
func TestReadStartingWithUserKeyDistinguishesStores(t *testing.T) {
	f := storage.ReadStartingWithUserFilter{
		ObjectType: "document", Relation: "viewer", Conditions: []string{"c"},
	}
	a, err := ReadStartingWithUserKey("store-a", f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := ReadStartingWithUserKey("store-b", f)
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Errorf("different stores share a key: %q", a)
	}
}
