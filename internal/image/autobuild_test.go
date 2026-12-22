package image

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

// stubPullBuilderBase replaces the auto-pull with a fake registry pull.
func stubPullBuilderBase(t *testing.T, fn func(base string, rep *progressReporter) error) {
	t.Helper()
	old := pullBuilderBaseImage
	pullBuilderBaseImage = fn
	t.Cleanup(func() { pullBuilderBaseImage = old })
}

func TestBuildPackerAutoPullsBuilderBase(t *testing.T) {
	installMockPackTools(t, "")
	t.Setenv("KOTO_HOME", t.TempDir())
	t.Setenv("KOTO_BUILDER_ROOTFS", "")
	// Missing base -> auto-pull attempted; only a pull failure errors.
	var pulled []string
	stubPullBuilderBase(t, func(base string, rep *progressReporter) error {
		pulled = append(pulled, base)
		return errors.New("registry unreachable")
	})
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "package.json"), `{"scripts":{"start":"node index.js"}}`)
	writeFile(t, filepath.Join(dir, "index.js"), "console.log(1)")
	err := Build([]string{"--builder", "packer", "-t", "jsapp:latest", dir})
	if err == nil || !strings.Contains(err.Error(), "auto-pull failed") || !strings.Contains(err.Error(), "never on the host") {
		t.Fatalf("err = %v", err)
	}
	if len(pulled) != 1 || pulled[0] != "node:22-alpine" {
		t.Fatalf("auto-pulled = %v, want [node:22-alpine]", pulled)
	}
}

func TestResolveBuilderRootfsAutoPullSuccess(t *testing.T) {
	installMockPackTools(t, "")
	t.Setenv("KOTO_HOME", t.TempDir())
	t.Setenv("KOTO_BUILDER_ROOTFS", "")
	// Fake pull: store the base image like `koto pull` would (rootfs is a
	// tar here; mock unsquashfs extracts it).
	stubPullBuilderBase(t, func(base string, rep *progressReporter) error {
		ref, err := ResolvePullRef(base)
		if err != nil {
			return err
		}
		img := &Image{Name: ref.Repo, Registry: ref.Registry, Tag: ref.Tag, RootfsFormat: "squashfs"}
		if err := os.MkdirAll(img.Dir(), 0o700); err != nil {
			return err
		}
		tarBytes := makeRawTarBytes(t, map[string]string{"bin/node": "#!/bin/sh\n", "usr/bin/npm": "#!/bin/sh\n"})
		if err := os.WriteFile(img.Rootfs(), tarBytes, 0o600); err != nil {
			return err
		}
		return SaveImage(img)
	})
	var progress bytes.Buffer
	rep := &progressReporter{w: &progress, event: "build"}
	dst, err := resolveBuilderRootfs("js", t.TempDir(), rep)
	if err != nil {
		t.Fatalf("resolveBuilderRootfs: %v", err)
	}
	if !fileExists(filepath.Join(dst, "bin", "node")) {
		t.Fatalf("builder rootfs missing bin/node: %s", dst)
	}
	if !strings.Contains(progress.String(), "pulling it now") || !strings.Contains(progress.String(), "ready") {
		t.Fatalf("progress = %q", progress.String())
	}
	// Cached now: second resolve must not pull again.
	stubPullBuilderBase(t, func(base string, rep *progressReporter) error {
		t.Fatalf("unexpected second pull of %s", base)
		return nil
	})
	if _, err := resolveBuilderRootfs("js", t.TempDir(), rep); err != nil {
		t.Fatalf("cached resolve: %v", err)
	}
	// PHP/Python bases map to their toolchain images.
	for provider, want := range map[string]string{"php": "php:8.3-cli-alpine", "python": "python:3.12-alpine"} {
		var got string
		stubPullBuilderBase(t, func(base string, rep *progressReporter) error {
			got = base
			return errors.New("nope")
		})
		if _, err := resolveBuilderRootfs(provider, t.TempDir(), rep); err == nil || !strings.Contains(err.Error(), "auto-pull failed") {
			t.Fatalf("%s err = %v", provider, err)
		}
		if got != want {
			t.Fatalf("%s pulled %q, want %q", provider, got, want)
		}
	}
}

// Mock koto-registry: OCI v2 shapes from koto-registry README.
func TestRegistryPushPullSearchMockKotoRegistry(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	var mu sync.Mutex
	blobs := map[string][]byte{}
	manifests := map[string][]byte{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.URL.Path == "/v2/":
			w.Header().Set("Docker-Distribution-Api-Version", "registry/2.0")
			_, _ = w.Write([]byte("{}"))
		case r.URL.Path == "/v2/_catalog":
			_ = json.NewEncoder(w).Encode(map[string]any{"repositories": []string{"myapp", "other"}})
		case strings.HasSuffix(r.URL.Path, "/tags/list"):
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "myapp", "tags": []string{"latest"}})
		case strings.Contains(r.URL.Path, "/blobs/uploads/") && r.Method == http.MethodPost:
			w.Header().Set("Location", "/v2/myapp/blobs/uploads/uuid-1")
			w.WriteHeader(http.StatusAccepted)
		case strings.Contains(r.URL.Path, "/blobs/uploads/") && r.Method == http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			blobs[r.URL.Query().Get("digest")] = b
			w.WriteHeader(http.StatusCreated)
		case strings.Contains(r.URL.Path, "/manifests/") && r.Method == http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			manifests[r.URL.Path] = b
			manifests["digest:"+shaHex(b)] = b
			w.Header().Set("Docker-Content-Digest", shaHex(b))
			w.WriteHeader(http.StatusCreated)
		case strings.Contains(r.URL.Path, "/manifests/") && r.Method == http.MethodGet:
			b, ok := manifests[r.URL.Path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			_, _ = w.Write(b)
		case strings.Contains(r.URL.Path, "/blobs/sha256:") && r.Method == http.MethodGet:
			d := "sha256:" + strings.TrimPrefix(r.URL.Path[strings.LastIndex(r.URL.Path, "/blobs/")+7:], "sha256:")
			b, ok := blobs[d]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write(b)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	t.Setenv("KOTO_REGISTRY", host)

	if ref, err := ResolveRegistryRef("myapp:latest"); err != nil || ref.Registry != host {
		t.Fatalf("resolve = %+v %v", ref, err)
	}
	t.Setenv("KOTO_REGISTRY", "")
	if ref, _ := ResolveRegistryRef("myapp"); ref.Registry != DefaultLocalRegistry {
		t.Fatalf("default registry = %q, want %q", ref.Registry, DefaultLocalRegistry)
	}
	t.Setenv("KOTO_REGISTRY", host)

	layer := makeGzipTar(t, map[string]string{"image.json": "{}", "rootfs.squashfs": "fake-rootfs", "bin/sh": "#!/bin/sh\n"})
	cfg, _ := json.Marshal(map[string]any{"architecture": "amd64", "os": "linux", "config": map[string]any{"Cmd": []string{"/bin/sh"}}})
	ref := ImageRef{Registry: host, Repo: "myapp", Tag: "latest"}
	if _, err := PushOCINative(ref, layer, cfg, "myapp:latest"); err != nil {
		t.Fatalf("push: %v", err)
	}
	bundle := filepath.Join(t.TempDir(), "bundle")
	if _, err := pullOCINative(ref, bundle, humanReporter("pull")); err != nil {
		t.Fatalf("pull: %v", err)
	}
	if !fileExists(filepath.Join(bundle, "rootfs", "rootfs.squashfs")) {
		t.Fatal("pulled bundle missing rootfs.squashfs")
	}
	if err := searchCatalog("myapp", false); err != nil {
		t.Fatalf("search: %v", err)
	}
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestBuildPlanJSONAndPackerStatic(t *testing.T) {
	installMockPackTools(t, "")
	t.Setenv("KOTO_HOME", t.TempDir())
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "index.html"), "<h1>hi</h1>")
	writeFile(t, filepath.Join(dir, "package.json"), `{"scripts":{"start":"node index.js"}}`)
	// packer JS provider: exec install step -> builder base auto-pulled;
	// stub the pull to fail (never host-exec, no network in tests).
	t.Setenv("KOTO_BUILDER_ROOTFS", "")
	stubPullBuilderBase(t, func(base string, rep *progressReporter) error {
		return errors.New("registry unreachable")
	})
	if err := Build([]string{"--builder", "packer", "-t", "site:latest", dir}); err == nil || !strings.Contains(err.Error(), "auto-pull failed") {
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
