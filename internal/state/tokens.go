package state

import (
	"net"
	"os"
	"strings"

	"github.com/coffeeinit/koto/internal/util"
)

// RegistryToken is one saved login for a registry host.
type RegistryToken struct {
	Username string `json:"Username"`
	Token    string `json:"Token"`
}

// LoadTokens reads tokens.json. A missing file gives an empty map.
func LoadTokens() map[string]RegistryToken {
	t := map[string]RegistryToken{}
	_ = util.ReadJSON(StatePath("tokens.json"), &t)
	return t
}

// SaveTokens writes tokens.json.
func SaveTokens(t map[string]RegistryToken) error {
	return util.WriteJSON(StatePath("tokens.json"), &t)
}

// RegistryCreds returns the user and token for a registry host.
// KOTO_TOKEN overrides the saved token.
func RegistryCreds(host string) (string, string, bool) {
	if tok := os.Getenv("KOTO_TOKEN"); tok != "" && tokenHostAllowed(host) {
		return "koto", tok, true
	}
	if t, ok := LoadTokens()[host]; ok && t.Token != "" {
		u := t.Username
		if u == "" {
			u = "koto"
		}
		return u, t.Token, true
	}
	return "", "", false
}

// tokenHostAllowed scopes KOTO_TOKEN: KOTO_TOKEN_HOST wins; else the
// KOTO_REGISTRY host; else loopback only (local koto-registry). A token
// meant for a local registry must never leak to Docker Hub etc.
func tokenHostAllowed(host string) bool {
	h := hostOnly(host)
	if want := os.Getenv("KOTO_TOKEN_HOST"); want != "" {
		return h == hostOnly(want)
	}
	if reg := os.Getenv("KOTO_REGISTRY"); reg != "" {
		return h == hostOnly(reg)
	}
	return IsLoopbackHost(host)
}

// IsLoopbackHost reports exact loopback hosts (localhost, 127.0.0.0/8, ::1),
// with optional port. "localhost.evil.example" is NOT loopback.
func IsLoopbackHost(host string) bool {
	h := hostOnly(host)
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func hostOnly(host string) string {
	h := strings.TrimSpace(host)
	h = strings.TrimPrefix(strings.TrimPrefix(h, "https://"), "http://")
	h = strings.TrimRight(h, "/")
	if name, _, err := net.SplitHostPort(h); err == nil {
		return name
	}
	return strings.Trim(h, "[]")
}
