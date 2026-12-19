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
	"strings"
	"sync"
	"testing"

	"github.com/coffeeinit/koto/internal/state"
)

func makeGzipTar(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for name, body := range entries {
		hdr := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("tar header %s: %v", name, err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatalf("tar write %s: %v", name, err)
		}
	}
	_ = tw.Close()
	_ = gw.Close()
	return buf.Bytes()
}

func shaHex(b []byte) string {
	s := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(s[:])
}

func TestPullOCINativeWithLayersAndWhiteouts(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	t.Setenv("KOTO_INSECURE_REGISTRY", "1")

	layer1 := makeGzipTar(t, map[string]string{
		"bin/sh":       "#!/bin/sh\n",
		"etc/old.conf": "stale",
		"tmp/a.txt":    "remove-via-whiteout",
	})
	layer2 := makeGzipTar(t, map[string]string{
		"etc/.wh.old.conf": "",
		"etc/app.conf":     "new=1\n",
	})
	l1Digest := shaHex(layer1)
	l2Digest := shaHex(layer2)

	cfgBytes, _ := json.Marshal(map[string]any{
		"architecture": "amd64",
		"os":           "linux",
		"config": map[string]any{
			"Cmd":        []string{"/bin/sh"},
			"WorkingDir": "/workspace",
			"Labels":     map[string]string{"template.name": "test"},
		},
	})
	cfgDigest := shaHex(cfgBytes)

	manifestBytes, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.manifest.v1+json",
		"config":        map[string]any{"digest": cfgDigest, "size": len(cfgBytes)},
		"layers": []map[string]any{
			{"digest": l1Digest, "size": len(layer1)},
			{"digest": l2Digest, "size": len(layer2)},
		},
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v2/sandbox/base/manifests/latest":
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			_, _ = w.Write(manifestBytes)
		case r.URL.Path == "/v2/sandbox/base/blobs/"+cfgDigest:
			_, _ = w.Write(cfgBytes)
		case r.URL.Path == "/v2/sandbox/base/blobs/"+l1Digest:
			_, _ = w.Write(layer1)
		case r.URL.Path == "/v2/sandbox/base/blobs/"+l2Digest:
			_, _ = w.Write(layer2)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	host := strings.TrimPrefix(srv.URL, "http://")
	ref := ImageRef{Registry: host, Repo: "sandbox/base", Tag: "latest"}
	bundle := filepath.Join(t.TempDir(), "bundle")
	if err := PullOCINative(ref, bundle); err != nil {
		t.Fatalf("PullOCINative: %v", err)
	}

	if _, err := os.Stat(filepath.Join(bundle, "rootfs", "bin", "sh")); err != nil {
		t.Fatalf("expected bin/sh: %v", err)
	}
	if _, err := os.Stat(filepath.Join(bundle, "rootfs", "etc", "old.conf")); !os.IsNotExist(err) {
		t.Fatalf("expected etc/old.conf removed by .wh.old.conf whiteout")
	}
	gotApp, err := os.ReadFile(filepath.Join(bundle, "rootfs", "etc", "app.conf"))
	if err != nil || string(gotApp) != "new=1\n" {
		t.Fatalf("unexpected etc/app.conf: %q err=%v", string(gotApp), err)
	}
}

func TestPushOCINative(t *testing.T) {
	t.Setenv("KOTO_INSECURE_REGISTRY", "1")
	uploadedBlobs := map[string][]byte{}
	var manifestBody []byte

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v2/sandbox/py/blobs/uploads/":
			w.Header().Set("Location", "/v2/sandbox/py/blobs/uploads/u-1")
			w.WriteHeader(http.StatusAccepted)
		case r.Method == http.MethodPut && r.URL.Path == "/v2/sandbox/py/blobs/uploads/u-1":
			dg := r.URL.Query().Get("digest")
			buf := new(bytes.Buffer)
			_, _ = buf.ReadFrom(r.Body)
			uploadedBlobs[dg] = buf.Bytes()
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPut && r.URL.Path == "/v2/sandbox/py/manifests/v1":
			buf := new(bytes.Buffer)
			_, _ = buf.ReadFrom(r.Body)
			manifestBody = buf.Bytes()
			w.WriteHeader(http.StatusCreated)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	host := strings.TrimPrefix(srv.URL, "http://")
	ref := ImageRef{Registry: host, Repo: "sandbox/py", Tag: "v1"}
	layer := makeGzipTar(t, map[string]string{"rootfs.squashfs": "fake-rootfs"})
	cfg := []byte(`{"Name":"sandbox/py","Tag":"v1"}`)

	mDigest, err := PushOCINative(ref, layer, cfg, "sandbox/py:v1")
	if err != nil {
		t.Fatalf("PushOCINative: %v", err)
	}
	if !strings.HasPrefix(mDigest, "sha256:") || len(uploadedBlobs) != 2 || len(manifestBody) == 0 {
		t.Fatalf("unexpected push artifacts: digest=%s blobs=%d manifest=%d", mDigest, len(uploadedBlobs), len(manifestBody))
	}
}

func TestBasicAuthAndSavedHTTPRegistryRoundTrip(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	if err := state.EnsureHome(); err != nil {
		t.Fatalf("EnsureHome: %v", err)
	}

	var mu sync.Mutex
	blobs := map[string][]byte{}
	manifests := map[string][]byte{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "koto" || p != "secret-pass" {
			w.Header().Set("WWW-Authenticate", `Basic realm="koto-registry"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v2/team/app/blobs/uploads/":
			w.Header().Set("Location", "/v2/team/app/blobs/uploads/u-1")
			w.WriteHeader(http.StatusAccepted)
		case r.Method == http.MethodPut && r.URL.Path == "/v2/team/app/blobs/uploads/u-1":
			dg := r.URL.Query().Get("digest")
			buf := new(bytes.Buffer)
			_, _ = buf.ReadFrom(r.Body)
			blobs[dg] = buf.Bytes()
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPut && r.URL.Path == "/v2/team/app/manifests/v1":
			buf := new(bytes.Buffer)
			_, _ = buf.ReadFrom(r.Body)
			manifests["v1"] = buf.Bytes()
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodGet && r.URL.Path == "/v2/team/app/manifests/v1":
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			_, _ = w.Write(manifests["v1"])
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v2/team/app/blobs/"):
			dg := strings.TrimPrefix(r.URL.Path, "/v2/team/app/blobs/")
			_, _ = w.Write(blobs[dg])
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Save registry explicitly as http:// without KOTO_INSECURE_REGISTRY set
	host := strings.TrimPrefix(srv.URL, "http://")
	if err := saveRegistries(map[string]RegistryEntry{"local": {Name: "local", URL: srv.URL}}); err != nil {
		t.Fatalf("saveRegistries: %v", err)
	}
	if base, _ := registryBaseURL(ImageRef{Registry: host, Repo: "team/app"}); base != srv.URL {
		t.Fatalf("expected registryBaseURL=%q, got %q", srv.URL, base)
	}
	if err := state.SaveTokens(map[string]state.RegistryToken{
		host: {Username: "koto", Token: "secret-pass"},
	}); err != nil {
		t.Fatalf("SaveTokens: %v", err)
	}

	rootfsPayload := []byte("ext4-fake-image-bytes")
	sum := sha256.Sum256(rootfsPayload)
	imgJSON, _ := json.Marshal(Image{
		Name:         "team/app",
		Tag:          "v1",
		Digest:       "sha256:" + hex.EncodeToString(sum[:]),
		RootfsFormat: "ext4",
	})
	layer := makeGzipTar(t, map[string]string{
		"image.json":  string(imgJSON),
		"rootfs.ext4": string(rootfsPayload),
	})
	ref := ImageRef{Registry: host, Repo: "team/app", Tag: "v1"}

	if _, err := PushOCINative(ref, layer, imgJSON, "team/app:v1"); err != nil {
		t.Fatalf("PushOCINative with BasicAuth: %v", err)
	}

	bundle := filepath.Join(t.TempDir(), "bundle")
	if err := PullOCINative(ref, bundle); err != nil {
		t.Fatalf("PullOCINative with BasicAuth: %v", err)
	}
	img, err := imageFromBundle(ref, bundle)
	if err != nil {
		t.Fatalf("imageFromBundle ext4: %v", err)
	}
	if img.RootfsFormat != "ext4" || img.Digest != "sha256:"+hex.EncodeToString(sum[:]) {
		t.Fatalf("unexpected ext4 image restored from bundle: %+v", img)
	}
}
