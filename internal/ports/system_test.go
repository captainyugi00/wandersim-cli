package ports

import "testing"

func TestRandomIDsAreUnique(t *testing.T) {
	const n = 1000
	seen := make(map[string]struct{}, n)
	var ids RandomIDs
	for range n {
		id := ids.NewID()
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate id %q", id)
		}
		seen[id] = struct{}{}
	}
}

func TestSystemClock(t *testing.T) {
	if (SystemClock{}).Now().IsZero() {
		t.Fatal("zero time")
	}
}
