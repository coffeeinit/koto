package image

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/coffeeinit/koto/internal/config"
	"github.com/coffeeinit/koto/internal/state"
)

// Regression: `registry add x localhost:5999` used to become the
// default registry, breaking unqualified pulls and local lookups
// (alpine:3.20 resolved to the dead registry, 47-test cascade).
func TestRegistryAddDoesNotPollutePullOrLookup(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	t.Setenv("KOTO_REGISTRY", "")
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	if err := RegistryGroup([]string{"add", "testreg", "localhost:5999"}); err != nil {
		t.Fatal(err)
	}
	if got := config.DefaultRegistry(); got != "" {
		t.Fatalf("registry add set default registry %q", got)
	}
	ref, err := ResolvePullRef("alpine:3.20")
	if err != nil || ref.Registry != "docker.io" {
		t.Fatalf("pull ref = %+v err=%v, want docker.io", ref, err)
	}
	// Local image pulled as docker.io/alpine resolves unqualified
	// even with a (legacy) polluted default registry in config.
	img := &Image{Name: "alpine", Registry: "docker.io", Tag: "3.20", ID: "abc", Digest: "sha256:abc", RootfsFormat: "squashfs"}
	if err := os.MkdirAll(img.Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(img.Dir(), "rootfs.squashfs"), []byte("x"), 0o600)
	if err := SaveImage(img); err != nil {
		t.Fatal(err)
	}
	cfg := config.LoadHostConfig()
	cfg.Registry = "localhost:5999"
	if err := config.SaveHostConfig(cfg); err != nil {
		t.Fatal(err)
	}
	got, err := ResolveImage("alpine:3.20")
	if err != nil || got.Registry != "docker.io" {
		t.Fatalf("ResolveImage = %+v err=%v", got, err)
	}
	// registry rm clears a default pointing at the removed registry.
	if err := RegistryGroup([]string{"rm", "testreg"}); err != nil {
		t.Fatal(err)
	}
	if got := config.DefaultRegistry(); got != "" {
		t.Fatalf("registry rm left default %q", got)
	}
}
