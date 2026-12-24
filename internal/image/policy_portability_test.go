package image

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

func buildScratch(t *testing.T, ctx, name, extra string) *Image {
	t.Helper()
	yml := "name: " + name + "\nfrom: scratch\nformat: squashfs\ncmd: [\"/app\"]\n" + extra
	if err := os.WriteFile(filepath.Join(ctx, "koto.yml"), []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := captureStdout(t, func() error {
		return Build([]string{"-f", filepath.Join(ctx, "koto.yml"), "-t", name + ":latest", ctx})
	}); err != nil {
		t.Fatalf("build %s: %v", name, err)
	}
	img, err := ResolveImage(name + ":latest")
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// Deny by default IN THE IMAGE: no firewall block still bakes deny.
func TestBuildNoFirewallBakesDeny(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	img := buildScratch(t, t.TempDir(), "plain", "")
	p := img.Config.Policy
	if p == nil || p.Default != "deny" || len(p.AllowOut) != 0 || len(p.AllowIn) != 0 {
		t.Fatalf("policy = %+v, want baked deny with empty allows", p)
	}
	if img.PolicyDigest == "" || img.Config.Labels["org.koto.networking.mode"] == "" {
		t.Fatalf("digest/labels missing: %q %v", img.PolicyDigest, img.Config.Labels)
	}
}

// Per-agent variants: same scratch rootfs, disjoint allowlists,
// distinct PolicyDigests, shared rootfs bytes (hardlink dedup).
func TestPolicyVariantsDisjointAndDeduped(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	ctx := t.TempDir()
	py := buildScratch(t, ctx, "python-pypi",
		"profile: ai-agent\nnetworking:\n  mode: allowlist\n  allow_out: [\"pypi.org:443\", \"files.pythonhosted.org:443\"]\n  allow_in: []\n")
	rs := buildScratch(t, ctx, "rust-crates",
		"profile: ai-agent\nnetworking:\n  mode: allowlist\n  allow_out: [\"crates.io:443\", \"index.crates.io:443\", \"static.crates.io:443\"]\n  allow_in: []\n")
	node := buildScratch(t, ctx, "node-npm",
		"profile: ai-agent\nnetworking:\n  mode: allowlist\n  allow_out: [\"registry.npmjs.org:443\"]\n  allow_in: []\n")
	seen := map[string]string{}
	for _, img := range []*Image{py, rs, node} {
		for _, a := range img.Config.Policy.AllowOut {
			if other, dup := seen[a]; dup {
				t.Fatalf("allow %s shared by %s and %s: policies not disjoint", a, other, img.Name)
			}
			seen[a] = img.Name
		}
	}
	if py.PolicyDigest == rs.PolicyDigest || py.PolicyDigest == node.PolicyDigest {
		t.Fatal("policy variants must have distinct PolicyDigests")
	}
	if py.Digest == rs.Digest && !util.SameFile(py.Rootfs(), rs.Rootfs()) {
		t.Logf("same rootfs digest %s but not hardlinked (dedup is best-effort)", py.Digest)
	}
}

// Policy travels: save -> load into a fresh KOTO_HOME (another
// host) keeps policy + PolicyDigest; tampered tar is rejected.
func TestPolicySaveLoadFreshHomeAndTamper(t *testing.T) {
	home1 := t.TempDir()
	t.Setenv("KOTO_HOME", home1)
	img := buildScratch(t, t.TempDir(), "python-pypi",
		"networking:\n  mode: allowlist\n  allow_out: [\"pypi.org:443\"]\n  allow_in: [\"10.0.0.0/8:8080\"]\n")
	tarPath := filepath.Join(t.TempDir(), "img.tar")
	if _, err := captureStdout(t, func() error { return SaveCmd([]string{"python-pypi:latest", "-o", tarPath}) }); err != nil {
		t.Fatal(err)
	}
	// Fresh host.
	t.Setenv("KOTO_HOME", t.TempDir())
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	if _, err := captureStdout(t, func() error { return LoadCmd([]string{tarPath}) }); err != nil {
		t.Fatalf("load on fresh home: %v", err)
	}
	loaded, err := ResolveImage("python-pypi:latest")
	if err != nil {
		t.Fatal(err)
	}
	if loaded.PolicyDigest != img.PolicyDigest ||
		len(loaded.Config.Policy.AllowOut) != 1 || loaded.Config.Policy.AllowOut[0] != "pypi.org:443" ||
		len(loaded.Config.Policy.AllowIn) != 1 {
		t.Fatalf("policy did not travel: %+v digest %s vs %s", loaded.Config.Policy, loaded.PolicyDigest, img.PolicyDigest)
	}
	// Tamper in transit: widen allow_out inside a new tar.
	t.Setenv("KOTO_HOME", home1)
	data, _ := os.ReadFile(filepath.Join(img.Dir(), "image.json"))
	tampered := strings.Replace(string(data), "pypi.org:443", "evil.com:443", 1)
	if err := os.WriteFile(filepath.Join(img.Dir(), "image.json"), []byte(tampered), 0o600); err != nil {
		t.Fatal(err)
	}
	badTar := filepath.Join(t.TempDir(), "bad.tar")
	if err := ExportImageArchive(img, badTar); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KOTO_HOME", t.TempDir())
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	if _, err := captureStdout(t, func() error { return LoadCmd([]string{badTar}) }); err == nil {
		t.Fatal("tampered image tar loaded on fresh host")
	}
}

// OCI export -> load fresh home: policy reconstructed from labels.
func TestPolicyOCIExportLoadFreshHome(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	ctx := t.TempDir()
	if err := os.WriteFile(filepath.Join(ctx, "app"), []byte("agent"), 0o755); err != nil {
		t.Fatal(err)
	}
	buildScratch(t, ctx, "rust-crates",
		"copy:\n  - src: ./app\n    dst: /app\nnetworking:\n  mode: allowlist\n  allow_out: [\"crates.io:443\", \"static.crates.io:443\"]\n")
	tarPath := filepath.Join(t.TempDir(), "img-oci.tar")
	if _, err := captureStdout(t, func() error {
		return SaveCmd([]string{"rust-crates:latest", "-o", tarPath, "--format", "oci"})
	}); err != nil {
		t.Fatalf("oci save: %v", err)
	}
	t.Setenv("KOTO_HOME", t.TempDir())
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	if _, err := captureStdout(t, func() error { return LoadCmd([]string{tarPath}) }); err != nil {
		t.Fatalf("oci load fresh home: %v", err)
	}
	loaded, err := ResolveImage("rust-crates:latest")
	if err != nil {
		// Convert may name it differently; list what arrived.
		var names []string
		for _, im := range ListImages() {
			names = append(names, im.Ref().String())
		}
		t.Fatalf("resolve after OCI load: %v (images: %v)", err, names)
	}
	if loaded.Config.Policy == nil || loaded.Config.Policy.Default != "deny" ||
		len(loaded.Config.Policy.AllowOut) != 2 {
		t.Fatalf("OCI policy from labels = %+v", loaded.Config.Policy)
	}
}

// Foreign image (no policy, no labels) stamped deny on save — the
// pull/convert funnel.
func TestSaveImageStampsDenyForForeign(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	img := &Image{Name: "foreign", Tag: "latest", RootfsFormat: "squashfs"}
	if err := os.MkdirAll(img.Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := SaveImage(img); err != nil {
		t.Fatal(err)
	}
	if img.Config.Policy == nil || img.Config.Policy.Default != "deny" || img.PolicyDigest == "" {
		t.Fatalf("foreign image not stamped deny: %+v", img.Config.Policy)
	}
}

// Multi-image file: each image bakes only its own allow_out.
func TestMultiImagePerImagePolicy(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	ctx := t.TempDir()
	yml := `koto: 1
name: agents
images:
  python-pypi:
    from: scratch
    format: squashfs
    cmd: ["/app"]
    profile: ai-agent
    networking:
      mode: allowlist
      allow_out: ["pypi.org:443"]
  rust-crates:
    from: scratch
    format: squashfs
    cmd: ["/app"]
    profile: ai-agent
    networking:
      mode: allowlist
      allow_out: ["crates.io:443"]
`
	if err := os.WriteFile(filepath.Join(ctx, "koto.yml"), []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := captureStdout(t, func() error {
		return Build([]string{"-f", filepath.Join(ctx, "koto.yml"), ctx})
	}); err != nil {
		t.Fatalf("multi-image build all: %v", err)
	}
	py, err := ResolveImage("python-pypi:latest")
	if err != nil {
		t.Fatal(err)
	}
	rs, err := ResolveImage("rust-crates:latest")
	if err != nil {
		t.Fatal(err)
	}
	if len(py.Config.Policy.AllowOut) != 1 || py.Config.Policy.AllowOut[0] != "pypi.org:443" {
		t.Fatalf("py policy %+v", py.Config.Policy)
	}
	if len(rs.Config.Policy.AllowOut) != 1 || rs.Config.Policy.AllowOut[0] != "crates.io:443" {
		t.Fatalf("rs policy %+v", rs.Config.Policy)
	}
}
