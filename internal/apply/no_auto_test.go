package apply

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/vm"
)

// No auto-build: missing sibling-defined image is a plain error
// unless explicit --build. No auto-rebuild on firewall mismatch.
func TestApplyNoAutoBuildOrRebuild(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	build := "koto: 1\nimages:\n  app:\n    from: alpine:3.20\n    networking:\n      firewall: {mode: deny}\n"
	if err := os.WriteFile(filepath.Join(dir, "firecracker-build.yml"), []byte(build), 0o600); err != nil {
		t.Fatal(err)
	}
	run := `koto: 1
name: shop
services:
  api:
    image: app
    networks: [none]
    jailer: false
    networking:
      firewall:
        mode: allowlist
        allow_out: ["10.20.0.10/32:5432/tcp"]
`
	ymlPath := filepath.Join(dir, "firecracker.yml")
	if err := os.WriteFile(ymlPath, []byte(run), 0o600); err != nil {
		t.Fatal(err)
	}
	c := vm.Cmds{StartVM: func(v *vm.KotoVM, foreground bool) error { return nil }}
	err := ApplyCmd([]string{"-f", ymlPath}, c)
	if err == nil || !strings.Contains(err.Error(), "never auto-builds") || !strings.Contains(err.Error(), "apply --build") {
		t.Fatalf("missing image must plain-error, got %v", err)
	}
	// Image exists but baked deny vs run allowlist: plain error.
	ref, _ := image.ParseImageRef("app:latest")
	img := &image.Image{Name: ref.Repo, Tag: ref.Tag, ID: "x", Digest: "sha256:x", Size: 3,
		Config: image.ImageConfig{Cmd: []string{"sh"}, Policy: &image.ImagePolicy{NetworkingMode: "deny"}}}
	if err := os.MkdirAll(img.Dir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(img.Dir(), "rootfs.squashfs"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := image.SaveImage(img); err != nil {
		t.Fatal(err)
	}
	err = ApplyCmd([]string{"-f", ymlPath}, c)
	if err == nil || !strings.Contains(err.Error(), "never auto-rebuilds") {
		t.Fatalf("firewall mismatch must plain-error, got %v", err)
	}
}
