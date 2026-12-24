package image

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"io"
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

// Local import path: docker save tarball -> koto convert.
func TestConvertDockerSaveTarballLocal(t *testing.T) {
	installMockPackTools(t, "")
	t.Setenv("KOTO_HOME", t.TempDir())
	layer := makeGzipTar(t, map[string]string{"bin/sh": "#!/bin/sh\n", "etc/os-release": "ID=alpine\n"})
	cfg := []byte(`{"architecture":"amd64","os":"linux","config":{"Cmd":["/bin/sh"]}}`)
	manifest := []byte(`[{"Config":"config.json","RepoTags":["myapp:latest"],"Layers":["layer.tar"]}]`)
	// docker save tar: manifest.json + config.json + layer.tar (raw tar entries)
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for name, body := range map[string][]byte{"manifest.json": manifest, "config.json": cfg, "layer.tar": layer} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	_ = tw.Close()
	archive := filepath.Join(t.TempDir(), "myapp.tar")
	if err := os.WriteFile(archive, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ConvertCmd([]string{archive}); err != nil {
		t.Fatalf("convert docker save tarball: %v", err)
	}
	img, err := ResolveImage("myapp:latest")
	if err != nil {
		t.Fatalf("converted image not in local store: %v", err)
	}
	if img.Digest == "" || img.Size == 0 {
		t.Fatalf("converted image incomplete: %+v", img)
	}
	// oci:// refs pull from the named registry (disabled here).
	t.Setenv("KOTO_NO_PULL", "1")
	if err := ConvertCmd([]string{"oci://docker.io/library/alpine:3.20"}); err == nil ||
		!strings.Contains(err.Error(), "KOTO_NO_PULL") {
		t.Fatalf("oci:// convert err = %v, want pull-disabled error", err)
	}
	// Own-registry commands stay removed, pointing at public pull.
	if err := RegistryRemoved("push"); err == nil || !strings.Contains(err.Error(), "koto pull") {
		t.Fatalf("RegistryRemoved err = %v", err)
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
	// A firecracker.yml that fails later (no images) also ends with a failed event.
	if err := os.WriteFile(filepath.Join(ctx, "firecracker.yml"), []byte("machine-config: {vcpu_count: 1}\n"), 0o600); err != nil {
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
	yml := "build:\n  name: app\n  from: scratch\n  labels:\n    tier: test\n"
	if err := os.WriteFile(filepath.Join(ctx, "firecracker.yml"), []byte(yml), 0o600); err != nil {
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
