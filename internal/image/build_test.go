package image

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/state"
)

// No auto-pull/auto-build: missing image with no explicit --pull or
// --build is a plain error naming the explicit commands.
func TestEnsureImageForRunNoAutoPullOrBuild(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	_, err := EnsureImageForRun("alpine:3.20", "", "", false)
	if err == nil || !strings.Contains(err.Error(), "never auto-pulls or auto-builds") ||
		!strings.Contains(err.Error(), "koto pull alpine:3.20") {
		t.Fatalf("missing image must plain-error, got %v", err)
	}
}
