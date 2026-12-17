package state

import (
	"os"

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
	if tok := os.Getenv("KOTO_TOKEN"); tok != "" {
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
