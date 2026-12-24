package apply

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/vm"

	"github.com/coffeeinit/koto/internal/image"
)

func TestFirewallMismatchDetection(t *testing.T) {
	img := &image.Image{}
	img.Config.Policy = &image.ImagePolicy{NetworkingMode: "allowlist",
		AllowOut: []string{"10.20.0.10/32:5432/tcp"}, AllowIn: []string{"10.10.0.0/24:8080/tcp"}}
	match := image.YMLService{Name: "api", NetworkingMode: "allowlist",
		EgressAllow: []string{"10.20.0.10/32:5432/tcp"}, InboundAllow: []string{"10.10.0.0/24:8080/tcp"}}
	if firewallMismatch(match, img) {
		t.Fatal("identical firewall must not mismatch")
	}
	extra := match
	extra.EgressAllow = append(append([]string{}, match.EgressAllow...), "10.20.0.13/32:5672/tcp")
	if !firewallMismatch(extra, img) {
		t.Fatal("run allow_out superset of baked must mismatch (plain error, no auto-rebuild)")
	}
	inherit := image.YMLService{Name: "x"}
	if firewallMismatch(inherit, img) {
		t.Fatal("empty run networking inherits baked, no mismatch")
	}
}

// One failing service must not abort apply: later services still
// start, failure reported in summary at end.
func TestApplyPartialFailureContinues(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	t.Setenv("KOTO_NO_PULL", "1")
	t.Setenv("PATH", t.TempDir())
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	ref, _ := image.ParseImageRef("alpine:3.20")
	img := &image.Image{Name: ref.Repo, Tag: ref.Tag, ID: "x", Digest: "sha256:x", Size: 3,
		Config: image.ImageConfig{Cmd: []string{"sh"}}}
	if err := os.MkdirAll(img.Dir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(img.Dir(), "rootfs.squashfs"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := image.SaveImage(img); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ymlPath := filepath.Join(dir, "firecracker.yml")
	content := "koto: 1\nname: demo\nservices:\n  bad:\n    image: missing:1\n    networks: [none]\n    jailer: false\n  good:\n    image: alpine:3.20\n    networks: [none]\n    jailer: false\n"
	if err := os.WriteFile(ymlPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	started := ""
	c := vm.Cmds{StartVM: func(v *vm.KotoVM, foreground bool) error { started = v.Name; return nil }}
	err := ApplyCmd([]string{"-f", ymlPath}, c)
	if err == nil || !strings.Contains(err.Error(), "demo-bad") {
		t.Fatalf("want summary error naming demo-bad, got %v", err)
	}
	if started != "demo-good" {
		t.Fatalf("good service must still start after bad fails, started=%q", started)
	}
}
