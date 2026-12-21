package image

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// Pull caching: an already-current image is skipped after a
// manifest-only check (zero blob downloads); --force, a changed
// manifest, or an outdated guest init re-pull through the blob cache.
func TestPullAlreadyUpToDateCached(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	t.Setenv("KOTO_INSECURE_REGISTRY", "1")

	makeImage := func(rootfs string) (manifest, cfg, layer []byte, cfgDigest, layerDigest string) {
		layer = makeGzipTar(t, map[string]string{
			"bin/sh":          "#!/bin/sh\n",
			"image.json":      fmt.Sprintf(`{"Name":"base","Tag":"latest","GuestInitDigest":%q}`, guestInitDigest()),
			"rootfs.squashfs": rootfs,
		})
		layerDigest = shaHex(layer)
		cfg = []byte(`{"architecture":"amd64","os":"linux","config":{}}`)
		cfgDigest = shaHex(cfg)
		manifest, _ = json.Marshal(map[string]any{
			"schemaVersion": 2,
			"mediaType":     "application/vnd.oci.image.manifest.v1+json",
			"config":        map[string]any{"digest": cfgDigest, "size": len(cfg)},
			"layers":        []map[string]any{{"digest": layerDigest, "size": len(layer)}},
		})
		return
	}
	manifest, cfg, layer, cfgDigest, layerDigest := makeImage("fake-squashfs-v1")
	var blobHits, manifestHits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/manifests/"):
			manifestHits.Add(1)
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			w.Header().Set("Docker-Content-Digest", shaHex(manifest))
			_, _ = w.Write(manifest)
		case strings.HasSuffix(r.URL.Path, cfgDigest):
			blobHits.Add(1)
			_, _ = w.Write(cfg)
		case strings.HasSuffix(r.URL.Path, layerDigest):
			blobHits.Add(1)
			_, _ = w.Write(layer)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ref := strings.TrimPrefix(srv.URL, "http://") + "/sandbox/base:latest"

	out, err := captureStdout(t, func() error { return PullCmd([]string{ref}) })
	if err != nil {
		t.Fatalf("first pull: %v\n%s", err, out)
	}
	if got := blobHits.Load(); got != 2 {
		t.Fatalf("first pull blob hits=%d, want 2 (config+layer)", got)
	}

	// Second pull: manifest check only, no blobs, cached message.
	blobs, mans := blobHits.Load(), manifestHits.Load()
	out, err = captureStdout(t, func() error { return PullCmd([]string{"--json", ref}) })
	if err != nil {
		t.Fatalf("second pull: %v\n%s", err, out)
	}
	if blobHits.Load() != blobs {
		t.Fatalf("cached pull downloaded blobs: %d -> %d", blobs, blobHits.Load())
	}
	if manifestHits.Load() == mans {
		t.Fatal("cached pull did not check the manifest")
	}
	events := parseNDJSON(t, out)
	last := events[len(events)-1]
	if !last.Cached || last.Status != "completed" || !strings.Contains(last.Message, "=> CACHED") || !strings.Contains(last.Message, "already up to date") {
		t.Fatalf("cached event: %+v\n%s", last, out)
	}

	// --force re-pulls/repacks (config blob fetched again; the layer
	// itself still dedups from the blob cache).
	out, err = captureStdout(t, func() error { return PullCmd([]string{"--force", ref}) })
	if err != nil {
		t.Fatalf("force pull: %v\n%s", err, out)
	}
	if blobHits.Load() == blobs {
		t.Fatal("--force did not re-pull")
	}
	if strings.Contains(out, "already up to date") {
		t.Fatalf("--force must not skip:\n%s", out)
	}

	// Manifest changed upstream: pull updates.
	manifest, cfg, layer, cfgDigest, layerDigest = makeImage("fake-squashfs-v2-longer")
	blobs = blobHits.Load()
	out, err = captureStdout(t, func() error { return PullCmd([]string{ref}) })
	if err != nil {
		t.Fatalf("changed-manifest pull: %v\n%s", err, out)
	}
	if !strings.Contains(out, "manifest changed") || blobHits.Load() == blobs {
		t.Fatalf("changed manifest not pulled:\n%s", out)
	}

	// Outdated guest init stamp: re-pack even though manifest is same.
	pullRef, err := ResolvePullRef(ref)
	if err != nil {
		t.Fatal(err)
	}
	img, err := LoadImage(pullRef)
	if err != nil {
		t.Fatal(err)
	}
	img.GuestInitDigest = "sha256:oldinit"
	if err := SaveImage(img); err != nil {
		t.Fatal(err)
	}
	blobs = blobHits.Load()
	out, err = captureStdout(t, func() error { return PullCmd([]string{ref}) })
	if err != nil {
		t.Fatalf("outdated-init pull: %v\n%s", err, out)
	}
	if !strings.Contains(out, "guest init updated") || blobHits.Load() == blobs {
		t.Fatalf("outdated init not re-packed:\n%s", out)
	}
	// And now it is current again.
	out, err = captureStdout(t, func() error { return PullCmd([]string{ref}) })
	if err != nil || !strings.Contains(out, "=> CACHED") {
		t.Fatalf("pull after re-pack: err=%v\n%s", err, out)
	}
}
