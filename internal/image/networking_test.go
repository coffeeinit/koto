package image

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadYML(t *testing.T, body string) (*KotoYML, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "firecracker.yml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return LoadKotoYML(path)
}

func TestNetworkingModesBaked(t *testing.T) {
	cases := []struct{ body, mode string }{
		{"build: {name: a, from: scratch}\n", "deny"},
		{"build: {name: a, from: scratch}\nnetworking: {firewall: {mode: deny}}\n", "deny"},
		{"build: {name: a, from: scratch}\nnetworking: {firewall: {mode: allowlist, allow_out: [\"pypi.org:443\"]}}\n", "allowlist"},
		{"build: {name: a, from: scratch}\nnetworking: {firewall: {mode: allow-all}}\n", "allow-all"},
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
		if back := PolicyFromLabels(img.Config.Labels); back == nil || back.Mode() != tc.mode {
			t.Errorf("labels round-trip %+v want %s", back, tc.mode)
		}
	}
}

func TestNetworkingConflicts(t *testing.T) {
	bad := []string{
		"build: {name: a, from: scratch}\nfirewall: {mode: deny}\n",
		"build: {name: a, from: scratch}\negress: nat\n",
		"build: {name: a, from: scratch}\nnetworking: {mode: deny}\n",
		"build: {name: a, from: scratch}\nnetworking: {firewall: {mode: deny, allow_out: [\"pypi.org:443\"]}}\n",
		"build: {name: a, from: scratch}\nnetworking: {firewall: {mode: allowlist}}\n",
		"services: {web: {image: alpine}}\n",
		"networks: {back: {driver: nat}}\n",
	}
	for _, body := range bad {
		if _, err := loadYML(t, body); err == nil {
			t.Errorf("want validation error: %q", body)
		}
	}
}

func TestNetworkingServiceAndDefaults(t *testing.T) {
	if _, err := loadYML(t, "services: {web: {image: alpine}}\n"); err == nil {
		t.Fatal("services accepted")
	}
}

func TestNetworkingThreeModesTable(t *testing.T) {
	cases := []struct{ body, mode, summary string }{
		{"build: {name: a, from: scratch}\nnetworking: {firewall: {mode: deny}}\n", "deny", "networking: deny"},
		{"build: {name: a, from: scratch}\nnetworking: {firewall: {mode: allowlist, allow_out: [\"pypi.org:443\"]}}\n", "allowlist", "networking: allowlist"},
		{"build: {name: a, from: scratch}\nnetworking: {firewall: {mode: allow-all}}\n", "allow-all", "networking: allow-all"},
	}
	digests := map[string]string{}
	for _, tc := range cases {
		y, err := loadYML(t, tc.body)
		if err != nil {
			t.Fatal(err)
		}
		p := PolicyForImage(y, y.Images[0])
		if p.Mode() != tc.mode || !strings.Contains(p.Summary(), tc.summary) {
			t.Errorf("%s: mode=%s summary=%q", tc.mode, p.Mode(), p.Summary())
		}
		img := &Image{Name: "a", Tag: "latest", Digest: "sha256:x", Config: ImageConfig{Policy: p}}
		mirrorPolicyLabels(img)
		digests[tc.mode] = ComputePolicyDigest(img)
	}
	y, err := loadYML(t, "build: {name: a, from: scratch}\nnetworking: {firewall: {mode: allowlist, allow_out: [\"crates.io:443\"]}}\n")
	if err != nil {
		t.Fatal(err)
	}
	img := &Image{Name: "a", Tag: "latest", Digest: "sha256:x", Config: ImageConfig{Policy: PolicyForImage(y, y.Images[0])}}
	if ComputePolicyDigest(img) == digests["allowlist"] {
		t.Error("changed allow_out must change PolicyDigest")
	}
}
