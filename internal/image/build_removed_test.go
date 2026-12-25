package image

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBuildNoSourceSuggestsKotoYML(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	err := Build([]string{t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "firecracker.yml") {
		t.Fatalf("err = %v", err)
	}
}

func TestBuildDockerfileUnsupportedSuggestsKotoYML(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "Dockerfile"), "FROM alpine\n")
	err := Build([]string{dir})
	if err == nil || !strings.Contains(err.Error(), "not supported") || !strings.Contains(err.Error(), "firecracker.yml") {
		t.Fatalf("err = %v", err)
	}
}

func TestBuildPackerRemoved(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "package.json"), `{"scripts":{"start":"node index.js"}}`)
	for _, args := range [][]string{
		{"--builder", "packer", "-t", "jsapp:latest", dir},
		{"--plan", filepath.Join(dir, "plan.json"), dir},
		{dir}, // no firecracker.yml: never invent a recipe
	} {
		err := Build(args)
		if err == nil || !strings.Contains(err.Error(), "firecracker.yml") {
			t.Errorf("Build %v err = %v, want firecracker.yml guidance", args, err)
		}
	}
	if _, err := normalizeBuilder("packer"); err == nil ||
		!strings.Contains(err.Error(), "packer removed") {
		t.Errorf("normalizeBuilder packer err = %v", err)
	}
	if kind, _ := detectBuildSource(dir); kind != sourceNone {
		t.Errorf("detectBuildSource(package.json only) = %q, want none (no autobuild)", kind)
	}
}
