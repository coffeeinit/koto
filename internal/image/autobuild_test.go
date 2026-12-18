package image

import (
	"archive/tar"
	"bytes"
	"encoding/json"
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
	writeFile(t, filepath.Join(dir, "package.json"), `{"scripts":{"start":"node ."}}`)
	if k, d := detectBuildSource(dir); k != sourceRailpack || !strings.Contains(d, "node") {
		t.Fatalf("package.json = %q %q", k, d)
	}
	writeFile(t, filepath.Join(dir, "Dockerfile"), "FROM alpine\n")
	if k, _ := detectBuildSource(dir); k != sourceDockerfile {
		t.Fatalf("dockerfile precedence = %q", k)
	}
	writeFile(t, filepath.Join(dir, "koto.yml"), "name: x\nfrom: alpine:3.20\n")
	if k, _ := detectBuildSource(dir); k != sourceKoto {
		t.Fatalf("koto.yml precedence = %q", k)
	}
	for marker := range map[string]bool{"requirements.txt": true, "go.mod": true, "Cargo.toml": true, "Gemfile": true, "composer.json": true, "pom.xml": true} {
		d2 := t.TempDir()
		writeFile(t, filepath.Join(d2, marker), "x")
		if k, _ := detectBuildSource(d2); k != sourceRailpack {
			t.Fatalf("%s = %q", marker, k)
		}
	}
	if _, err := normalizeBuilder("bogus"); err == nil {
		t.Fatal("bogus builder accepted")
	}
}

func TestBuildNoSourceSuggestsKotoYML(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	err := Build([]string{t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "koto.yml") {
		t.Fatalf("err = %v", err)
	}
}

func TestBuildRailpackMissingBinaryActionable(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir()) // no railpack/buildkit/docker
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "package.json"), `{"scripts":{"start":"node ."}}`)
	err := Build([]string{dir})
	if err == nil || !strings.Contains(err.Error(), "railpack not found") {
		t.Fatalf("err = %v", err)
	}
}

func prependMockBin(t *testing.T, name, script string) {
	t.Helper()
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestBuildRailpackMockBinary(t *testing.T) {
	installMockPackTools(t, "")
	t.Setenv("KOTO_HOME", t.TempDir())
	prependMockBin(t, "buildctl", "#!/bin/sh\nexit 0\n")
	prependMockBin(t, "railpack", `#!/bin/sh
set -e
OUT=""
while [ $# -gt 0 ]; do case "$1" in --output) OUT="$2"; shift 2;; *) shift;; esac; done
mkdir -p "$OUT/bin" "$OUT/usr/bin" "$OUT/app"
printf '#!/bin/sh\n' > "$OUT/bin/sh"
echo hello > "$OUT/app/index.js"
`)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "package.json"), `{"scripts":{"start":"node index.js"}}`)
	if err := Build([]string{"-t", "railapp:latest", dir}); err != nil {
		t.Fatalf("railpack build: %v", err)
	}
	img, err := LoadImage(ImageRef{Repo: "railapp", Tag: "latest"})
	if err != nil {
		t.Fatal(err)
	}
	if img.RootfsFormat != "squashfs" || len(img.Config.Cmd) != 3 || img.Config.Cmd[2] != "node index.js" {
		t.Fatalf("img = %+v cmd=%v", img, img.Config.Cmd)
	}
}

func TestBuildDockerfileMockBuildctl(t *testing.T) {
	installMockPackTools(t, "")
	t.Setenv("KOTO_HOME", t.TempDir())
	// Fixture OCI archive the mock buildctl copies to --output dest.
	layer := makeGzipTar(t, map[string]string{"bin/sh": "#!/bin/sh\n", "usr/bin/app": "x"})
	cfg, _ := json.Marshal(map[string]any{"architecture": "amd64", "os": "linux",
		"config": map[string]any{"Cmd": []string{"/usr/bin/app"}}})
	manifest, _ := json.Marshal(map[string]any{"schemaVersion": 2,
		"mediaType": "application/vnd.oci.image.manifest.v1+json",
		"config":    map[string]any{"mediaType": "application/vnd.oci.image.config.v1+json", "digest": shaHex(cfg), "size": len(cfg)},
		"layers":    []map[string]any{{"mediaType": "application/vnd.oci.image.layer.v1.tar+gzip", "digest": shaHex(layer), "size": len(layer)}}})
	index, _ := json.Marshal(map[string]any{"schemaVersion": 2,
		"manifests": []map[string]any{{"mediaType": "application/vnd.oci.image.manifest.v1+json", "digest": shaHex(manifest), "size": len(manifest)}}})
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for name, body := range map[string][]byte{
		"oci-layout": []byte(`{"imageLayoutVersion":"1.0.0"}`), "index.json": index,
		"blobs/sha256/" + strings.TrimPrefix(shaHex(manifest), "sha256:"): manifest,
		"blobs/sha256/" + strings.TrimPrefix(shaHex(cfg), "sha256:"):      cfg,
		"blobs/sha256/" + strings.TrimPrefix(shaHex(layer), "sha256:"):    layer,
	} {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))})
		_, _ = tw.Write(body)
	}
	_ = tw.Close()
	fixture := filepath.Join(t.TempDir(), "fixture.oci.tar")
	if err := os.WriteFile(fixture, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	prependMockBin(t, "buildctl", `#!/bin/sh
set -e
for a in "$@"; do case "$a" in type=oci,dest=*) DEST=$(echo "$a" | sed 's/type=oci,dest=//;s/,.*//');; esac; done
cp "`+fixture+`" "$DEST"
`)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "Dockerfile"), "FROM alpine\nCMD [\"/usr/bin/app\"]\n")
	writeFile(t, filepath.Join(dir, "package.json"), `{}`) // dockerfile wins over railpack
	if err := Build([]string{"-t", "dockapp:latest", dir}); err != nil {
		t.Fatalf("dockerfile build: %v", err)
	}
	img, err := LoadImage(ImageRef{Repo: "dockapp", Tag: "latest"})
	if err != nil {
		t.Fatal(err)
	}
	if len(img.Config.Cmd) != 1 || img.Config.Cmd[0] != "/usr/bin/app" {
		t.Fatalf("cmd = %v", img.Config.Cmd)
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
	if err := pullOCINative(ref, bundle, humanReporter("pull")); err != nil {
		t.Fatalf("pull: %v", err)
	}
	if !fileExists(filepath.Join(bundle, "rootfs", "rootfs.squashfs")) {
		t.Fatal("pulled bundle missing rootfs.squashfs")
	}
	if err := searchCatalog("myapp"); err != nil {
		t.Fatalf("search: %v", err)
	}
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestBuildDockerfileLocalExporterDirect(t *testing.T) {
	installMockPackTools(t, "")
	t.Setenv("KOTO_HOME", t.TempDir())
	prependMockBin(t, "buildctl", `#!/bin/sh
set -e
for a in "$@"; do case "$a" in type=local,dest=*) DEST=$(echo "$a" | sed 's/type=local,dest=//');; type=oci*) echo "oci should not be used" >&2; exit 9;; esac; done
mkdir -p "$DEST/bin" "$DEST/usr/bin"
printf '#!/bin/sh\n' > "$DEST/bin/sh"
echo app > "$DEST/usr/bin/app"
`)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "Dockerfile"), "FROM alpine\nENV PORT=8080\nEXPOSE 8080\nCMD [\"/usr/bin/app\"]\n")
	if err := Build([]string{"-t", "localapp:latest", "--format", "ext4", dir}); err != nil {
		t.Fatalf("local exporter build: %v", err)
	}
	img, err := LoadImage(ImageRef{Repo: "localapp", Tag: "latest"})
	if err != nil {
		t.Fatal(err)
	}
	if img.RootfsFormat != "ext4" || len(img.Config.Cmd) != 1 || img.Config.Cmd[0] != "/usr/bin/app" || len(img.Config.Env) != 1 {
		t.Fatalf("img format=%s cmd=%v env=%v", img.RootfsFormat, img.Config.Cmd, img.Config.Env)
	}
}

func TestBuildPlanJSONAndPackerStatic(t *testing.T) {
	installMockPackTools(t, "")
	t.Setenv("KOTO_HOME", t.TempDir())
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "index.html"), "<h1>hi</h1>")
	writeFile(t, filepath.Join(dir, "package.json"), `{"scripts":{"start":"node index.js"}}`)
	// packer JS provider: exec install step -> external backend if present,
	// otherwise actionable error (never host-exec). Mock railpack present
	// in PATH from earlier tests is not guaranteed, so accept either a
	// built image or the actionable external-builder error.
	if err := Build([]string{"--builder", "packer", "-t", "site:latest", dir}); err != nil && !strings.Contains(err.Error(), "external builder") && !strings.Contains(err.Error(), "railpack") {
		t.Fatalf("packer js: %v", err)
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
	// exec plan without external builder: actionable, never host-exec
	t.Setenv("PATH", t.TempDir())
	writeFile(t, plan, `{"steps":[{"name":"build","inputs":[{"local":true}],"commands":["make"]}],"deploy":{"inputs":[{"step":"build"}],"startCommand":"./app"}}`)
	if err := Build([]string{"--plan", plan, dir}); err == nil || !strings.Contains(err.Error(), "never run on the host") {
		t.Fatalf("exec plan err=%v", err)
	}
}
