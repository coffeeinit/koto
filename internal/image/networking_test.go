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
	path := filepath.Join(dir, "koto.yml")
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
		// legacy mapping
		{"name: a\nfrom: scratch\ncmd: [\"/app\"]\nfirewall:\n  default: deny\n  allow_out: [\"pypi.org:443\"]\n", "allowlist"},
		{"name: a\nfrom: scratch\ncmd: [\"/app\"]\negress: nat\n", "allow-all"},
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
		"name: a\nfrom: scratch\nnetworking:\n  mode: deny\n  allow_out: [\"pypi.org:443\"]\n",
		"name: a\nfrom: scratch\nnetworking:\n  mode: allowlist\n",
		"name: a\nfrom: scratch\nnetworking:\n  mode: allowlist\n  allow_out: [\"pypi.org:443\"]\nfirewall:\n  default: deny\n",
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
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Skip(err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		path := filepath.Join(root, e.Name(), "koto.yml")
		if _, err := os.Stat(path); err != nil {
			continue
		}
		if _, err := LoadKotoYML(path); err != nil {
			t.Errorf("example %s: %v", e.Name(), err)
		}
	}
	// ai-agents per-agent files
	agents, _ := os.ReadDir(filepath.Join(root, "ai-agents"))
	for _, e := range agents {
		if !e.IsDir() {
			continue
		}
		path := filepath.Join(root, "ai-agents", e.Name(), "koto.yml")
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
