package image

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/network"
)

func TestImagePolicyBakedAndTamperEvident(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	ctx := t.TempDir()
	yml := "name: agent\nfrom: scratch\nformat: squashfs\ncmd: [\"/app\"]\nprofile: ai-agent\nnetworking:\n  mode: allowlist\n  allow_out: [\"api.openai.com:443\"]\n"
	if err := os.WriteFile(filepath.Join(ctx, "koto.yml"), []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := captureStdout(t, func() error {
		return Build([]string{"-f", filepath.Join(ctx, "koto.yml"), "-t", "agent:v1", ctx})
	})
	if err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	for _, want := range []string{"=> networking: allowlist", "allow_out: api.openai.com:443", "=> isolation: jailer on, seccomp advanced"} {
		if !strings.Contains(out, want) {
			t.Fatalf("build output missing %q:\n%s", want, out)
		}
	}
	img, err := ResolveImage("agent:v1")
	if err != nil {
		t.Fatal(err)
	}
	if img.Config.Policy == nil || len(img.Config.Policy.AllowOut) != 1 || img.PolicyDigest == "" {
		t.Fatalf("policy not baked: %+v digest=%q", img.Config.Policy, img.PolicyDigest)
	}
	if img.Config.Labels["org.koto.networking.allow_out"] != "api.openai.com:443" {
		t.Fatalf("labels not mirrored: %v", img.Config.Labels)
	}
	// OCI label round-trip reconstructs policy.
	p2 := PolicyFromLabels(img.Config.Labels)
	if p2 == nil || len(p2.AllowOut) != 1 || p2.Default != "deny" {
		t.Fatalf("label round-trip %+v", p2)
	}
	// Tamper: widen policy in image.json -> load must fail.
	data, _ := os.ReadFile(filepath.Join(img.Dir(), "image.json"))
	tampered := strings.Replace(string(data), "api.openai.com:443", "evil.com:443", 1)
	if err := os.WriteFile(filepath.Join(img.Dir(), "image.json"), []byte(tampered), 0o600); err != nil {
		t.Fatal(err)
	}
	ref, _ := ParseImageRef("agent:v1")
	if _, err := LoadImage(ref); err == nil || !strings.Contains(err.Error(), "policy digest mismatch") {
		t.Fatalf("tampered policy not detected: %v", err)
	}
}

func TestWideningEntriesNarrowOnly(t *testing.T) {
	allowed := []string{"api.openai.com:443", "*.example.com:443", "10.0.0.0/8:8080"}
	if w := network.WideningEntries([]string{"api.openai.com:443", "a.example.com:443", "10.1.0.0/16:8080"}, allowed); len(w) != 0 {
		t.Fatalf("narrowing flagged as widening: %v", w)
	}
	if w := network.WideningEntries([]string{"evil.com:443", "api.openai.com:22"}, allowed); len(w) != 2 {
		t.Fatalf("widening not detected: %v", w)
	}
}
