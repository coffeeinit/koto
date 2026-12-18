package image

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coffeeinit/koto/internal/state"
)

// Slow/flaky registry: layer blob 500s twice, then drips slowly.
// Pull must retry per-layer (php stream-layer deadline regression)
// and not die on a total client timeout.
func TestPullRetriesFlakySlowLayer(t *testing.T) {
	t.Setenv("KOTO_INSECURE_REGISTRY", "1")
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	oldBackoff, oldIdle := pullBackoff, pullIdleTimeout
	pullBackoff, pullIdleTimeout = time.Millisecond, 5*time.Second
	defer func() { pullBackoff, pullIdleTimeout = oldBackoff, oldIdle }()

	body := make([]byte, 200000)
	for i := range body {
		body[i] = byte(i*31 + i>>3) // incompressible-ish
	}
	layer := makeGzipTar(t, map[string]string{"bin/sh": string(body)})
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
			if blobHits.Add(1) <= 2 {
				http.Error(w, "flaky", http.StatusInternalServerError)
				return
			}
			// Drip the body in chunks with pauses (slow registry).
			fl, _ := w.(http.Flusher)
			for i := 0; i < len(layer); i += 4096 {
				end := i + 4096
				if end > len(layer) {
					end = len(layer)
				}
				w.Write(layer[i:end])
				if fl != nil {
					fl.Flush()
				}
				time.Sleep(10 * time.Millisecond)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ref := ImageRef{Registry: strings.TrimPrefix(srv.URL, "http://"), Repo: "php", Tag: "8.3-cli-alpine"}
	if err := PullOCINative(ref, filepath.Join(t.TempDir(), "bundle")); err != nil {
		t.Fatalf("pull with flaky slow layer: %v", err)
	}
	if got := blobHits.Load(); got != 3 {
		t.Fatalf("blob hits=%d want 3 (2 failures + success)", got)
	}
}
