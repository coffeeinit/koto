package image

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// Shared layer pulled twice: second pull downloads zero layer bytes,
// cache holds exactly one physical copy.
func TestPullDedupSharedLayer(t *testing.T) {
	t.Setenv("KOTO_INSECURE_REGISTRY", "1")
	home := filepath.Join(t.TempDir(), "koto")
	t.Setenv("KOTO_HOME", home)
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	layer := makeGzipTar(t, map[string]string{"bin/sh": strings.Repeat("x", 100000)})
	digest := shaHex(layer)
	cfg, _ := json.Marshal(map[string]any{"architecture": "amd64", "os": "linux"})
	cfgDigest := shaHex(cfg)
	manifest, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"config":        map[string]any{"digest": cfgDigest, "size": len(cfg)},
		"layers":        []map[string]any{{"digest": digest, "size": len(layer)}},
	})
	var blobHits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/manifests/"):
			w.Write(manifest)
		case strings.HasSuffix(r.URL.Path, cfgDigest):
			w.Write(cfg)
		case strings.HasSuffix(r.URL.Path, digest):
			blobHits.Add(1)
			w.Write(layer)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ref := ImageRef{Registry: strings.TrimPrefix(srv.URL, "http://"), Repo: "a/b", Tag: "latest"}
	for i := 0; i < 2; i++ {
		if err := PullOCINative(ref, filepath.Join(t.TempDir(), "bundle")); err != nil {
			t.Fatal(err)
		}
	}
	if got := blobHits.Load(); got != 1 {
		t.Fatalf("layer downloaded %d times, want 1 (dedup)", got)
	}
	stored := util.DirSize(state.StatePath("blobs"))
	if stored > int64(len(layer))+64<<10 {
		t.Fatalf("blob cache stored %d bytes for one %d-byte layer", stored, len(layer))
	}
	// Corrupt/partial cache entry is dropped and re-fetched, not trusted.
	os.WriteFile(blobCachePath(digest), []byte("partial"), 0o600)
	if err := PullOCINative(ref, filepath.Join(t.TempDir(), "bundle")); err != nil {
		t.Fatal(err)
	}
	if got := blobHits.Load(); got != 2 {
		t.Fatalf("corrupt cache not re-fetched, hits=%d", got)
	}
}
