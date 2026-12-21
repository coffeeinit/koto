package image

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	fnErr := fn()
	_ = w.Close()
	os.Stdout = old
	out, _ := io.ReadAll(r)
	return string(out), fnErr
}

func parseNDJSON(t *testing.T, out string) []progressEvent {
	t.Helper()
	var events []progressEvent
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}
		var ev progressEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("stdout line is not JSON: %q (%v)\nfull output:\n%s", line, err, out)
		}
		if ev.Event == "" || ev.Stage == "" || ev.Status == "" {
			t.Fatalf("event missing event/stage/status: %+v", ev)
		}
		events = append(events, ev)
	}
	return events
}

func TestProgressReporterModes(t *testing.T) {
	var human bytes.Buffer
	rep := &progressReporter{w: &human, event: "build"}
	rep.step("step", 1, 3, "Step 1/3 : FROM scratch")
	rep.failed("build", errTest)
	if human.String() != "Step 1/3 : FROM scratch\n" {
		t.Fatalf("human output changed: %q", human.String())
	}

	var nd bytes.Buffer
	rep = &progressReporter{w: &nd, json: true, event: "build", image: "app:latest"}
	rep.step("step", 1, 3, "Step 1/3 : FROM scratch")
	rep.failed("build", errTest)
	events := parseNDJSON(t, nd.String())
	if len(events) != 2 || events[0].Stage != "step" || events[0].Status != "progress" ||
		events[0].Step != 1 || events[0].Total != 3 || events[0].Image != "app:latest" ||
		events[1].Status != "failed" || events[1].Error == "" {
		t.Fatalf("events: %+v", events)
	}
}

var errTest = &testError{"boom"}

type testError struct{ s string }

func (e *testError) Error() string { return e.s }

// kotoNativeRegistry serves a one-layer koto-native image (image.json +
// rootfs.squashfs in the layer), so pull succeeds without mksquashfs.
func kotoNativeRegistry(t *testing.T) string {
	t.Helper()
	layer := makeGzipTar(t, map[string]string{
		"bin/sh":          "#!/bin/sh\n",
		"image.json":      `{"Name":"base","Tag":"latest","GuestInitDigest":"` + guestInitDigest() + `"}`,
		"rootfs.squashfs": "fake-squashfs-bytes",
	})
	layerDigest := shaHex(layer)
	cfg := []byte(`{"architecture":"amd64","os":"linux","config":{}}`)
	cfgDigest := shaHex(cfg)
	manifest, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.manifest.v1+json",
		"config":        map[string]any{"digest": cfgDigest, "size": len(cfg)},
		"layers":        []map[string]any{{"digest": layerDigest, "size": len(layer)}},
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/sandbox/base/manifests/latest":
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			_, _ = w.Write(manifest)
		case "/v2/sandbox/base/blobs/" + cfgDigest:
			_, _ = w.Write(cfg)
		case "/v2/sandbox/base/blobs/" + layerDigest:
			_, _ = w.Write(layer)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://") + "/sandbox/base:latest"
}

func TestPullJSONProgress(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	t.Setenv("KOTO_INSECURE_REGISTRY", "1")
	ref := kotoNativeRegistry(t)

	out, err := captureStdout(t, func() error { return PullCmd([]string{"--json", ref}) })
	if err != nil {
		t.Fatalf("pull --json: %v\n%s", err, out)
	}
	events := parseNDJSON(t, out)
	var stages []string
	for _, ev := range events {
		if ev.Event != "pull" {
			t.Fatalf("event = %q, want pull: %+v", ev.Event, events)
		}
		stages = append(stages, ev.Stage+"/"+ev.Status)
	}
	want := "pull/started,fetch/progress,layer/progress,layer/progress,layer/progress,unpack/progress,prepare/progress,verify/progress,pull/completed"
	if strings.Join(stages, ",") != want {
		t.Fatalf("stages = %s, want %s", strings.Join(stages, ","), want)
	}
	last := events[len(events)-1]
	if last.Digest == "" || last.Size == 0 || last.Image == "" {
		t.Fatalf("completed event: %+v", last)
	}

	// Human output is BuildKit-style (--force: a plain re-pull now skips
	// as already up to date, covered by TestPullAlreadyUpToDateCached).
	out, err = captureStdout(t, func() error { return PullCmd([]string{"--force", ref}) })
	if err != nil {
		t.Fatalf("pull: %v\n%s", err, out)
	}
	for _, line := range []string{
		"=> resolve ", "=> [internal] load metadata for ",
		"=> CACHED ", "=> extracting ", // --force re-pull: blob cache hit, truthfully CACHED "=> unpacked OCI rootfs",
		"=> [stage-0 1/1] INSTALL /koto-init", "=> verifying rootfs sha256",
	} {
		if !strings.Contains(out, line) {
			t.Fatalf("human pull output %q missing %q", out, line)
		}
	}
	if strings.Contains(out, `"stage"`) {
		t.Fatalf("human pull output must not be JSON:\n%s", out)
	}
}

func TestBuildJSONProgressFailure(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	ctx := t.TempDir() // no koto.yml
	out, err := captureStdout(t, func() error { return Build([]string{"--json", ctx}) })
	if err == nil {
		t.Fatal("build without koto.yml must fail")
	}
	events := parseNDJSON(t, out)
	if len(events) != 1 || events[0].Event != "build" || events[0].Status != "failed" || events[0].Error == "" {
		t.Fatalf("events: %+v\n%s", events, out)
	}
	// Human mode prints nothing to stdout on this failure (as before).
	out, err = captureStdout(t, func() error { return Build([]string{ctx}) })
	if err == nil || out != "" {
		t.Fatalf("human build failure: err=%v out=%q", err, out)
	}
	// A koto.yml that fails later (no images) also ends with a failed event.
	if err := os.WriteFile(filepath.Join(ctx, "koto.yml"), []byte("koto: 1\nname: empty\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = captureStdout(t, func() error { return Build([]string{"--json", ctx}) })
	if err == nil {
		t.Fatal("build with no images must fail")
	}
	events = parseNDJSON(t, out)
	if events[len(events)-1].Status != "failed" {
		t.Fatalf("events: %+v", events)
	}
}

func TestBuildJSONProgressSuccess(t *testing.T) {
	if _, err := exec.LookPath("mksquashfs"); err != nil {
		t.Skip("mksquashfs not installed")
	}
	t.Setenv("KOTO_HOME", t.TempDir())
	ctx := t.TempDir()
	yml := "koto: 1\nimages:\n  app:\n    from: scratch\n    labels:\n      tier: test\n"
	if err := os.WriteFile(filepath.Join(ctx, "koto.yml"), []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := captureStdout(t, func() error { return Build([]string{"--json", "-t", "app:latest", ctx}) })
	if err != nil {
		t.Fatalf("build --json: %v\n%s", err, out)
	}
	events := parseNDJSON(t, out)
	if events[0].Stage != "build" || events[0].Status != "started" {
		t.Fatalf("first event: %+v", events[0])
	}
	last := events[len(events)-1]
	if last.Stage != "build" || last.Status != "completed" || last.Digest == "" {
		t.Fatalf("last event: %+v\n%s", last, out)
	}
	sawStep := false
	for _, ev := range events {
		if ev.Stage == "step" && ev.Total > 0 {
			sawStep = true
		}
	}
	if !sawStep {
		t.Fatalf("no step events: %+v", events)
	}
}
