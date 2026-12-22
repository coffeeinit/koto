package util

import (
	"strings"
	"testing"
)

func TestNewIDShortPrefix(t *testing.T) {
	id := NewID()
	if len(id) != 32 || len(ShortID(id)) != 12 || !IDPrefixMatch(id, id[:6]) || IDPrefixMatch(id, id[:3]) {
		t.Fatalf("id %q short %q", id, ShortID(id))
	}
	if NewID() == id {
		t.Fatal("IDs must differ")
	}
}

func TestResolveIDExactWinsAmbiguousAndMiss(t *testing.T) {
	cands := []IDRef{
		{Name: "abcd", ID: "ffff0000000000000000000000000001"},
		{Name: "web", ID: "abcd1111111111111111111111111111"},
		{Name: "api", ID: "abcd2222222222222222222222222222"},
		{Name: "db", ID: "1234567890abcdef1234567890abcdef"},
	}
	// Exact name beats being a prefix of two other IDs.
	m, found, err := ResolveID("vm", "abcd", cands)
	if err != nil || !found || m.Name != "abcd" {
		t.Fatalf("exact: %+v %v %v", m, found, err)
	}
	// Unique prefix resolves to the canonical name.
	m, found, err = ResolveID("vm", "123456", cands)
	if err != nil || !found || m.Name != "db" {
		t.Fatalf("unique: %+v %v %v", m, found, err)
	}
	// Ambiguous prefix names every candidate.
	cands[0].Name = "other"
	_, _, err = ResolveID("vm", "abcd", cands)
	if err == nil || err.Error() == "" {
		t.Fatal("want ambiguity error")
	}
	for _, want := range []string{"ambiguous", "web", "api"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("ambiguity %q missing %q", err, want)
		}
	}
	// Miss is found=false, no error. Short prefix never matches.
	if _, found, err := ResolveID("vm", "zzzz", cands); found || err != nil {
		t.Fatalf("miss: %v %v", found, err)
	}
	if _, found, err := ResolveID("vm", "123", cands); found || err != nil {
		t.Fatalf("short prefix: %v %v", found, err)
	}
}
