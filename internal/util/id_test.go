package util

import "testing"

func TestNewIDShortPrefix(t *testing.T) {
	id := NewID()
	if len(id) != 32 || len(ShortID(id)) != 12 || !IDPrefixMatch(id, id[:6]) || IDPrefixMatch(id, id[:3]) {
		t.Fatalf("id %q short %q", id, ShortID(id))
	}
	if NewID() == id {
		t.Fatal("IDs must differ")
	}
}
