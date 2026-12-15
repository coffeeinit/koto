package state

import (
	"path/filepath"
	"testing"
)

func TestStateHomeAndTokens(t *testing.T) {
	home := filepath.Join(t.TempDir(), "koto-home")
	t.Setenv("KOTO_HOME", home)

	if err := EnsureHome(); err != nil {
		t.Fatalf("EnsureHome: %v", err)
	}
	if got := Home(); got != home {
		t.Fatalf("Home() = %q, want %q", got, home)
	}

	tokens := map[string]RegistryToken{
		"127.0.0.1:5000": {Username: "alice", Token: "secret-tok"},
	}
	if err := SaveTokens(tokens); err != nil {
		t.Fatalf("SaveTokens: %v", err)
	}
	u, tok, ok := RegistryCreds("127.0.0.1:5000")
	if !ok || u != "alice" || tok != "secret-tok" {
		t.Fatalf("RegistryCreds mismatch: ok=%v u=%q tok=%q", ok, u, tok)
	}
}
