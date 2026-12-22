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

func TestDetectBuildSourceOrder(t *testing.T) {
	dir := t.TempDir()
	if k, _ := detectBuildSource(dir); k != sourceNone {
		t.Fatalf("empty dir = %q", k)
	}
	writeFile(t, filepath.Join(dir, "Dockerfile"), "FROM alpine\n")
	if k, _ := detectBuildSource(dir); k != sourceDockerfile {
		t.Fatalf("dockerfile = %q", k)
	}
	writeFile(t, filepath.Join(dir, "package.json"), `{"scripts":{"start":"node ."}}`)
	if k, d := detectBuildSource(dir); k != sourcePacker || d != "js" {
		t.Fatalf("package.json = %q %q", k, d)
	}
	writeFile(t, filepath.Join(dir, "koto.yml"), "name: x\nfrom: alpine:3.20\n")
	if k, _ := detectBuildSource(dir); k != sourceKoto {
		t.Fatalf("koto.yml precedence = %q", k)
	}
	for marker, want := range map[string]string{"composer.json": "php", "requirements.txt": "python", "pyproject.toml": "python"} {
		d2 := t.TempDir()
		writeFile(t, filepath.Join(d2, marker), "x")
		if k, d := detectBuildSource(d2); k != sourcePacker || d != want {
			t.Fatalf("%s = %q %q", marker, k, d)
		}
	}
	// Unsupported stacks fall back to none/dockerfile error, never external.
	d3 := t.TempDir()
	writeFile(t, filepath.Join(d3, "go.mod"), "module x")
	if k, _ := detectBuildSource(d3); k != sourceNone {
		t.Fatalf("go.mod = %q, want none", k)
	}
	if _, err := normalizeBuilder("railpack"); err == nil || !strings.Contains(err.Error(), "removed") {
		t.Fatalf("railpack builder err = %v", err)
	}
	if _, err := normalizeBuilder("bogus"); err == nil {
		t.Fatal("bogus builder accepted")
	}
}

func TestBuildNoSourceSuggestsKotoYML(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	err := Build([]string{t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "firecracker-build.yml") {
		t.Fatalf("err = %v", err)
	}
}

func TestBuildDockerfileUnsupportedSuggestsKotoYML(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "Dockerfile"), "FROM alpine\n")
	err := Build([]string{dir})
	if err == nil || !strings.Contains(err.Error(), "not supported") || !strings.Contains(err.Error(), "firecracker-build.yml") {
		t.Fatalf("err = %v", err)
	}
}

func TestBuildPackerMissingBuilderBaseLocalOnly(t *testing.T) {
	installMockPackTools(t, "")
	t.Setenv("KOTO_NO_PULL", "1")
	t.Setenv("KOTO_HOME", t.TempDir())
	t.Setenv("KOTO_BUILDER_ROOTFS", "")
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "package.json"), `{"scripts":{"start":"node index.js"}}`)
	writeFile(t, filepath.Join(dir, "index.js"), "console.log(1)")
	err := Build([]string{"--builder", "packer", "-t", "jsapp:latest", dir})
	if err == nil || !strings.Contains(err.Error(), "not in local store") || !strings.Contains(err.Error(), "pull from docker.io failed") {
		t.Fatalf("err = %v", err)
	}
}

func TestResolveBuilderRootfsFromLocalStore(t *testing.T) {
	installMockPackTools(t, "")
	t.Setenv("KOTO_NO_PULL", "1")
	t.Setenv("KOTO_HOME", t.TempDir())
	t.Setenv("KOTO_BUILDER_ROOTFS", "")
	// Missing base + pull disabled: plain error naming the base.
	if _, err := resolveBuilderRootfs("js", t.TempDir(), nil); err == nil ||
		!strings.Contains(err.Error(), "node:22-alpine") || !strings.Contains(err.Error(), "pull from docker.io failed") {
		t.Fatalf("missing base err = %v", err)
	}
	// Imported base in local store resolves (rootfs is a tar here;
	// mock unsquashfs extracts it).
	ref, err := ResolveLocalRef("node:22-alpine")
	if err != nil {
		t.Fatal(err)
	}
	img := &Image{Name: ref.Repo, Registry: ref.Registry, Tag: ref.Tag, RootfsFormat: "squashfs"}
	if err := os.MkdirAll(img.Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	tarBytes := makeRawTarBytes(t, map[string]string{"bin/node": "#!/bin/sh\n", "usr/bin/npm": "#!/bin/sh\n"})
	if err := os.WriteFile(img.Rootfs(), tarBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveImage(img); err != nil {
		t.Fatal(err)
	}
	dst, err := resolveBuilderRootfs("js", t.TempDir(), nil)
	if err != nil {
		t.Fatalf("resolveBuilderRootfs: %v", err)
	}
	if !fileExists(filepath.Join(dst, "bin", "node")) {
		t.Fatalf("builder rootfs missing bin/node: %s", dst)
	}
	// PHP/Python bases map to their toolchain images.
	for provider, want := range map[string]string{"php": "php:8.3-cli-alpine", "python": "python:3.12-alpine"} {
		if _, err := resolveBuilderRootfs(provider, t.TempDir(), nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s err = %v, want mention of %s", provider, err, want)
		}
	}
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestBuildPlanJSONAndPackerStatic(t *testing.T) {
	installMockPackTools(t, "")
	t.Setenv("KOTO_HOME", t.TempDir())
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "index.html"), "<h1>hi</h1>")
	writeFile(t, filepath.Join(dir, "package.json"), `{"scripts":{"start":"node index.js"}}`)
	// packer JS provider: exec install step -> builder base pulled
	// (disabled here, never host-exec).
	t.Setenv("KOTO_NO_PULL", "1")
	t.Setenv("KOTO_BUILDER_ROOTFS", "")
	if err := Build([]string{"--builder", "packer", "-t", "site:latest", dir}); err == nil || !strings.Contains(err.Error(), "not in local store") {
		t.Fatalf("packer js err = %v", err)
	}
	// plan JSON (copy/file only -> native)
	plan := filepath.Join(dir, "railpack-plan.json")
	writeFile(t, plan, `{"steps":[{"name":"site","inputs":[{"local":true}],"commands":[{"file":{"path":"/usr/local/bin/serve","contents":"#!/bin/sh\n","mode":493}}]}],"deploy":{"inputs":[{"step":"site"}],"startCommand":"/usr/local/bin/serve"}}`)
	if err := Build([]string{"--plan", plan, "-t", "plansite:latest", "--ext4", dir}); err != nil {
		t.Fatalf("plan build: %v", err)
	}
	img, err := LoadImage(ImageRef{Repo: "plansite", Tag: "latest"})
	if err != nil || img.RootfsFormat != "ext4" {
		t.Fatalf("plan img %+v %v", img, err)
	}
	// invalid plan rejected
	writeFile(t, plan, `{"steps":[]}`)
	if err := Build([]string{"--plan", plan, dir}); err == nil || !strings.Contains(err.Error(), "invalid --plan") {
		t.Fatalf("invalid plan err=%v", err)
	}
	// exec plan without builder rootfs: actionable, never host-exec
	t.Setenv("KOTO_BUILDER_ROOTFS", "")
	writeFile(t, plan, `{"steps":[{"name":"build","inputs":[{"local":true}],"commands":["make"]}],"deploy":{"inputs":[{"step":"build"}],"startCommand":"./app"}}`)
	if err := Build([]string{"--plan", plan, dir}); err == nil || !strings.Contains(err.Error(), "never on the host") && !strings.Contains(err.Error(), "builder") {
		t.Fatalf("exec plan err=%v", err)
	}
}
