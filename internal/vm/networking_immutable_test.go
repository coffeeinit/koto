package vm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/image"
)

// Networking is baked into the image and immutable at runtime:
// widen, narrow, mode change, legacy flags and unpermitted published
// ports all error with rebuild guidance; identical values inherit.
func TestNetworkingImmutableAtRuntime(t *testing.T) {
	setup := func(t *testing.T) {
		t.Helper()
		t.Setenv("KOTO_HOME", t.TempDir())
		t.Chdir(t.TempDir())
		binDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(binDir, "jailer"), []byte("#!/bin/sh\necho \"Jailer v1.19.0\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", binDir)
		ref, _ := image.ParseImageRef("agent:latest")
		img := &image.Image{Name: ref.Repo, Tag: ref.Tag, ID: "x", Digest: "sha256:x", Size: 3,
			Config: image.ImageConfig{Cmd: []string{"sh"}, Exposed: []string{"8080"},
				Policy: &image.ImagePolicy{Default: "deny", NetworkingMode: "allowlist",
					AllowOut: []string{"pypi.org:443"}, AllowIn: []string{"10.0.0.0/8:8080"},
					Jailer: true, Seccomp: "advanced", Exposed: []string{"8080"}}}}
		if err := os.MkdirAll(img.Dir(), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(img.Dir(), "rootfs.squashfs"), []byte("abc"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := image.SaveImage(img); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name string
		args []string
		ok   bool
	}{
		{"inherit", []string{"--name", "v1", "agent:latest"}, true},
		{"identical", []string{"--name", "v2", "--networking", "allowlist", "--allow-out", "pypi.org:443", "--allow-in", "10.0.0.0/8:8080", "agent:latest"}, true},
		{"widen", []string{"--name", "v3", "--allow-out", "crates.io:443", "agent:latest"}, false},
		{"narrow", []string{"--name", "v4", "--allow-out", "pypi.org:443", "--allow-in", "10.0.0.0/8:9090", "agent:latest"}, false},
		{"mode-change", []string{"--name", "v5", "--networking", "allow-all", "agent:latest"}, false},
		{"mode-deny", []string{"--name", "v6", "--networking", "deny", "agent:latest"}, false},
		{"legacy-egress", []string{"--name", "v8", "--egress", "nat", "agent:latest"}, false},
		{"port-removed", []string{"--name", "v9", "-p", "127.0.0.1:8080:8080", "agent:latest"}, false},
		{"port-not-permitted", []string{"--name", "v10", "-p", "127.0.0.1:9090:9090", "agent:latest"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setup(t)
			_, err := createVM(t, tc.args...)
			if tc.ok && err != nil {
				t.Fatalf("want ok, got %v", err)
			}
			if !tc.ok {
				if err == nil {
					t.Fatal("want baked-networking error, got ok")
				}
				if !strings.Contains(err.Error(), "rebuild") && !strings.Contains(err.Error(), "unknown flag") {
					t.Fatalf("error must give rebuild guidance: %v", err)
				}
			}
		})
	}
}
