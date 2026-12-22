package util

import (
	"crypto/rand"
	"encoding/hex"
	"sort"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
)

// NewID returns a stable random object ID: 32 hex chars.
// Short form (12) is shown in tables; full in inspect/--json and
// list FullID / -q; commands accept name or unique ID prefix,
// Docker-like.
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return RandSuffix(32)
	}
	return hex.EncodeToString(b[:])
}

// ShortID returns the 12-char table form of an ID.
func ShortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// IDPrefixMatch reports whether prefix (min 4 chars) matches id.
func IDPrefixMatch(id, prefix string) bool {
	prefix = strings.ToLower(strings.TrimSpace(prefix))
	return len(prefix) >= 4 && strings.HasPrefix(strings.ToLower(id), prefix)
}

// IDRef is the name+ID pair ResolveID matches a user reference
// against. Name is the canonical name: after a successful resolve,
// callers must use it (never the raw prefix) for paths, locks,
// membership and messages.
type IDRef struct {
	Name string
	ID   string
}

// ResolveID is the shared name-or-ID-prefix resolution for every
// object kind. An exact name match always wins, even when the name
// is also a prefix of another object's ID. Otherwise a unique ID
// prefix (min 4 chars) resolves; several matches are an ambiguity
// error naming every candidate, never a silent first match.
// found=false with err=nil means no candidate matched at all.
func ResolveID(kind, ref string, cands []IDRef) (match IDRef, found bool, err error) {
	for _, c := range cands {
		if c.Name == ref {
			return c, true, nil
		}
	}
	var hits []IDRef
	for _, c := range cands {
		if IDPrefixMatch(c.ID, ref) {
			hits = append(hits, c)
		}
	}
	switch len(hits) {
	case 0:
		return IDRef{}, false, nil
	case 1:
		return hits[0], true, nil
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].Name < hits[j].Name })
	labels := make([]string, len(hits))
	for i, h := range hits {
		labels[i] = h.Name + " (" + ShortID(h.ID) + ")"
	}
	return IDRef{}, false, errs.Ambiguous(kind, ref, labels)
}
