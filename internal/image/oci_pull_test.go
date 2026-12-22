package image

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func pullTestDigest(b []byte) string {
	s := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(s[:])
}

func pullTestLayer(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	_ = tw.Close()
	_ = gw.Close()
	return buf.Bytes()
}

// Public registry pull: bearer auth challenge (anonymous token
// endpoint, docker.io/ghcr.io style), multi-arch index resolution,
// config + layer download with digest check, rootfs extraction.
func TestPullPublicRegistryAuthChallenge(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	t.Setenv("KOTO_INSECURE_REGISTRY", "1")
	t.Setenv("KOTO_PULL_TOKEN", "")
	layer := pullTestLayer(t, map[string]string{"bin/sh": "#!/bin/sh\n", "etc/os-release": "ID=test\n"})
	layerDigest := pullTestDigest(layer)
	cfg, _ := json.Marshal(map[string]any{"architecture": runtime.GOARCH, "os": "linux",
		"config": map[string]any{"Cmd": []string{"/bin/sh"}}})
	cfgDigest := pullTestDigest(cfg)
	manifest, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.manifest.v1+json",
		"config":        map[string]any{"digest": cfgDigest, "size": len(cfg)},
		"layers":        []map[string]any{{"digest": layerDigest, "size": len(layer)}},
	})
	manifestDigest := pullTestDigest(manifest)
	index, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.index.v1+json",
		"manifests": []map[string]any{
			{"digest": "sha256:" + strings.Repeat("0", 64), "size": 1,
				"platform": map[string]any{"os": "linux", "architecture": "s390x"}},
			{"digest": manifestDigest, "size": len(manifest),
				"platform": map[string]any{"os": "linux", "architecture": runtime.GOARCH}},
		},
	})
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			if r.URL.Query().Get("service") != "registry.test" {
				t.Errorf("token service = %q", r.URL.Query().Get("service"))
			}
			_, _ = w.Write([]byte(`{"token":"anon-token"}`))
			return
		}
		if r.Header.Get("Authorization") != "Bearer anon-token" {
			w.Header().Set("WWW-Authenticate",
				`Bearer realm="`+srv.URL+`/token",service="registry.test",scope="repository:owner/app:pull"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v2/owner/app/manifests/v1":
			_, _ = w.Write(index)
		case "/v2/owner/app/manifests/" + manifestDigest:
			_, _ = w.Write(manifest)
		case "/v2/owner/app/blobs/" + cfgDigest:
			_, _ = w.Write(cfg)
		case "/v2/owner/app/blobs/" + layerDigest:
			_, _ = w.Write(layer)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")

	ref, err := ResolvePullRef(host + "/owner/app:v1")
	if err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "bundle")
	digest, err := pullOCINative(ref, bundle, humanReporter("pull"))
	if err != nil {
		t.Fatalf("pullOCINative: %v", err)
	}
	if digest != manifestDigest {
		t.Errorf("manifest digest = %s, want %s", digest, manifestDigest)
	}
	if b, err := os.ReadFile(filepath.Join(bundle, "rootfs", "etc", "os-release")); err != nil || !strings.Contains(string(b), "ID=test") {
		t.Errorf("rootfs not extracted: %v %q", err, b)
	}
	if _, err := os.Stat(filepath.Join(bundle, "config.json")); err != nil {
		t.Errorf("config.json missing: %v", err)
	}
	// Second pull: layer served from blob cache.
	if _, err := pullOCINative(ref, filepath.Join(t.TempDir(), "b2"), humanReporter("pull")); err != nil {
		t.Fatalf("cached pull: %v", err)
	}
}

func TestResolvePullRefRegistries(t *testing.T) {
	for in, wantReg := range map[string]string{
		"alpine:3.20":                   "docker.io",
		"docker.io/library/adminer:4":   "docker.io",
		"ghcr.io/owner/image:tag":       "ghcr.io",
		"quay.io/org/tool:latest":       "quay.io",
		"registry.example.com:5000/a/b": "registry.example.com:5000",
	} {
		ref, err := ResolvePullRef(in)
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if ref.Registry != wantReg {
			t.Errorf("%s registry = %q, want %q", in, ref.Registry, wantReg)
		}
	}
	// docker.io maps to registry-1 + library/ for unqualified repos.
	base, repo := registryBaseURL(ImageRef{Registry: "docker.io", Repo: "alpine", Tag: "latest"})
	if base != "https://registry-1.docker.io" || repo != "library/alpine" {
		t.Errorf("docker.io base/repo = %s %s", base, repo)
	}
	base, repo = registryBaseURL(ImageRef{Registry: "ghcr.io", Repo: "owner/image", Tag: "tag"})
	if base != "https://ghcr.io" || repo != "owner/image" {
		t.Errorf("ghcr.io base/repo = %s %s", base, repo)
	}
}

func TestPullOfflineAndEnvToken(t *testing.T) {
	t.Setenv("KOTO_NO_PULL", "1")
	if err := PullCmd([]string{"ghcr.io/owner/image:tag"}); err == nil ||
		!strings.Contains(err.Error(), "KOTO_NO_PULL") {
		t.Fatalf("offline pull err = %v", err)
	}
	t.Setenv("KOTO_PULL_TOKEN", "secret-token")
	if envPullToken() != "secret-token" {
		t.Fatal("env token not read")
	}
	t.Setenv("KOTO_PULL_USERNAME", "user")
	t.Setenv("KOTO_PULL_PASSWORD", "pass")
	if u, p, ok := envPullCreds(); !ok || u != "user" || p != "pass" {
		t.Fatalf("env creds = %q %q %v", u, p, ok)
	}
	// Own-registry commands stay removed.
	if err := RegistryRemoved("login"); err == nil || !strings.Contains(err.Error(), "no registry of its own") {
		t.Fatalf("RegistryRemoved err = %v", err)
	}
}
