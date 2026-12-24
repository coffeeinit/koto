package image

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadYML(t *testing.T, body string) (*KotoYML, error) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "recipe.yml") // neutral name: mixed bodies
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return LoadKotoYML(path)
}

func TestNetworkingModesBaked(t *testing.T) {
	cases := []struct{ body, mode string }{
		{"name: a\nfrom: scratch\ncmd: [\"/app\"]\n", "deny"},
		{"name: a\nfrom: scratch\ncmd: [\"/app\"]\nnetworking:\n  mode: deny\n", "deny"},
		{"name: a\nfrom: scratch\ncmd: [\"/app\"]\nnetworking:\n  mode: allowlist\n  allow_out: [\"pypi.org:443\"]\n", "allowlist"},
		{"name: a\nfrom: scratch\ncmd: [\"/app\"]\nnetworking:\n  mode: allow-all\n", "allow-all"},
		// legacy schema removed: see TestNetworkingConflicts
		{"name: a\nfrom: scratch\ncmd: [\"/app\"]\nnetworking:\n  mode: allowlist\n  allow_out: [\"pypi.org:443\"]\n", "allowlist"},
	}
	for _, tc := range cases {
		y, err := loadYML(t, tc.body)
		if err != nil {
			t.Fatalf("%q: %v", tc.body, err)
		}
		p := PolicyForImage(y, y.Images[0])
		if p.Mode() != tc.mode {
			t.Errorf("%q: mode %s want %s", tc.body, p.Mode(), tc.mode)
		}
		img := &Image{Config: ImageConfig{Policy: p}}
		mirrorPolicyLabels(img)
		if img.Config.Labels["org.koto.networking.mode"] != tc.mode {
			t.Errorf("label mode %q want %s", img.Config.Labels["org.koto.networking.mode"], tc.mode)
		}
		back := PolicyFromLabels(img.Config.Labels)
		if back == nil || back.Mode() != tc.mode {
			t.Errorf("labels round-trip mode %+v want %s", back, tc.mode)
		}
	}
}

func TestNetworkingConflicts(t *testing.T) {
	bad := []string{
		"name: a\nfrom: scratch\nfirewall:\n  default: deny\n  allow_out: [\"pypi.org:443\"]\n",
		"name: a\nfrom: scratch\negress: nat\n",
		"name: a\nfrom: scratch\nnetworking:\n  mode: deny\n  allow_out: [\"pypi.org:443\"]\n",
		"name: a\nfrom: scratch\nnetworking:\n  mode: allowlist\n",
		"name: a\nfrom: scratch\nnetworking:\n  mode: allowlist\n  allow_out: [\"pypi.org:443\"]\nnetworking:\n  mode: allowlist\n",
		"name: a\nfrom: scratch\nnetworking:\n  mode: allow-all\negress: nat\n",
		"koto: 1\nservices:\n  web:\n    image: alpine\n    networking:\n      mode: deny\n    egress_allow: [\"pypi.org:443\"]\n",
		"koto: 1\nnetworks:\n  back:\n    networking:\n      mode: allowlist\n      allow_out: [\"pypi.org:443\"]\n    outbound: restricted\n",
	}
	for _, body := range bad {
		if _, err := loadYML(t, body); err == nil {
			t.Errorf("want validation error: %q", body)
		}
	}
}

func TestNetworkingServiceAndDefaults(t *testing.T) {
	y, err := loadYML(t, "koto: 1\ndefaults:\n  networking:\n    mode: allowlist\n    allow_out: [\"pypi.org:443\"]\nservices:\n  web:\n    image: alpine\n  db:\n    image: postgres\n    networking:\n      mode: deny\n")
	if err != nil {
		t.Fatal(err)
	}
	modes := map[string]string{}
	for _, s := range y.Services {
		modes[s.Name] = s.NetworkingMode
	}
	if modes["web"] != "allowlist" || modes["db"] != "deny" {
		t.Errorf("service modes %v", modes)
	}
}

func TestExamplesParse(t *testing.T) {
	root := filepath.Join("..", "..", "examples")
	// Every example file parses strictly as its kind: build files
	// (firecracker-build.yml) and run files (firecracker.yml).
	parsed := 0
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		base := filepath.Base(path)
		if base != "firecracker.yml" && base != "firecracker-build.yml" {
			return nil
		}
		parsed++
		if _, err := LoadKotoYML(path); err != nil {
			t.Errorf("example %s: %v", path, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if parsed < 40 {
		t.Fatalf("only %d example files parsed, want build+run pairs", parsed)
	}
	// ai-agents per-agent build files bake allowlist.
	agents, _ := os.ReadDir(filepath.Join(root, "ai-agents"))
	for _, e := range agents {
		if !e.IsDir() {
			continue
		}
		path := filepath.Join(root, "ai-agents", e.Name(), "firecracker-build.yml")
		y, err := LoadKotoYML(path)
		if err != nil {
			t.Errorf("agent example %s: %v", e.Name(), err)
			continue
		}
		if len(y.Images) == 1 {
			if m := PolicyForImage(y, y.Images[0]).Mode(); m != "allowlist" {
				t.Errorf("agent %s mode %s want allowlist", e.Name(), m)
			}
		}
	}
	if !strings.Contains(PolicyFromYML(nil).Summary(), "networking: deny") {
		t.Error("summary must show networking mode")
	}
}

// Table: 3 modes x parse/bake/inspect; rebuild with a new list
// changes PolicyDigest (networking change = new image).
func TestNetworkingThreeModesTable(t *testing.T) {
	cases := []struct{ body, mode, summary string }{
		{"name: a\nfrom: scratch\ncmd: [\"/app\"]\nnetworking:\n  mode: deny\n", "deny", "networking: deny"},
		{"name: a\nfrom: scratch\ncmd: [\"/app\"]\nnetworking:\n  mode: allowlist\n  allow_out: [\"pypi.org:443\"]\n", "allowlist", "networking: allowlist"},
		{"name: a\nfrom: scratch\ncmd: [\"/app\"]\nnetworking:\n  mode: allow-all\n", "allow-all", "networking: allow-all"},
	}
	digests := map[string]string{}
	for _, tc := range cases {
		y, err := loadYML(t, tc.body)
		if err != nil {
			t.Fatalf("%s: %v", tc.mode, err)
		}
		p := PolicyForImage(y, y.Images[0])
		if p.Mode() != tc.mode || !strings.Contains(p.Summary(), tc.summary) {
			t.Errorf("%s: mode=%s summary=%q", tc.mode, p.Mode(), p.Summary())
		}
		img := &Image{Name: "a", Tag: "latest", Digest: "sha256:x",
			Config: ImageConfig{Policy: p}}
		mirrorPolicyLabels(img)
		if img.Config.Labels["org.koto.networking.mode"] != tc.mode {
			t.Errorf("%s: label %q", tc.mode, img.Config.Labels["org.koto.networking.mode"])
		}
		digests[tc.mode] = ComputePolicyDigest(img)
	}
	// Rebuild allowlist with a different site list -> new PolicyDigest.
	y, err := loadYML(t, "name: a\nfrom: scratch\ncmd: [\"/app\"]\nnetworking:\n  mode: allowlist\n  allow_out: [\"crates.io:443\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	img := &Image{Name: "a", Tag: "latest", Digest: "sha256:x",
		Config: ImageConfig{Policy: PolicyForImage(y, y.Images[0])}}
	if ComputePolicyDigest(img) == digests["allowlist"] {
		t.Error("changed allow_out must change PolicyDigest")
	}
	seen := map[string]bool{}
	for _, d := range digests {
		if seen[d] {
			t.Error("modes must have distinct PolicyDigests")
		}
		seen[d] = true
	}
}
