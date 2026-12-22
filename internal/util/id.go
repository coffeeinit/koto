package util

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
)

// NewID returns a stable random object ID: 32 hex chars.
// Short form (12) is shown in tables; full in inspect/--json;
// commands accept name or unique ID prefix, Docker-like.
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
