package vm

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/jailer"
)

// setupJailerCreateTest isolates KOTO_HOME and PATH (with or without a
// fake usable jailer binary) and installs a local alpine:3.20 image so
// `create --network none` needs no host tools or network.
func setupJailerCreateTest(t *testing.T, withJailer bool) {
	t.Helper()
	t.Setenv("KOTO_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	binDir := t.TempDir()
	if withJailer {
		script := "#!/bin/sh\necho \"Jailer v1.19.0\"\n"
		if err := os.WriteFile(filepath.Join(binDir, "jailer"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", binDir)
	ref, _ := image.ParseImageRef("alpine:3.20")
	img := &image.Image{Name: ref.Repo, Tag: ref.Tag, ID: "x", Digest: "sha256:x", Size: 3,
		Config: image.ImageConfig{Cmd: []string{"sh"}}}
	if err := os.MkdirAll(img.Dir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(img.Dir(), "rootfs.squashfs"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := image.SaveImage(img); err != nil {
		t.Fatal(err)
	}
}

func captureStderr(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	fnErr := fn()
	os.Stderr = old
	_ = w.Close()
	out := <-done
	_ = r.Close()
	return out, fnErr
}

func createVM(t *testing.T, args ...string) (string, error) {
	t.Helper()
	return captureStderr(t, func() error {
		return RunCmd(append([]string{"--network", "none"}, args...), false, Cmds{})
	})
}

func TestResolveJailer(t *testing.T) {
	usable := jailer.Availability{Path: "/usr/local/bin/jailer", Version: "Jailer v1.19.0", Usable: true}
	missing := jailer.Availability{Reason: "jailer binary not found on PATH"}
	cases := []struct {
		choice      jailerChoice
		avail       jailer.Availability
		wantEnabled bool
		wantWarning bool
		wantErrCode int
	}{
		{jailerDefault, usable, true, false, 0},
		{jailerDefault, missing, false, false, errs.ExitHost},
		{jailerOn, usable, true, false, 0},
		{jailerOn, missing, false, false, errs.ExitHost},
		{jailerOff, usable, false, false, 0},
		{jailerOff, missing, false, false, 0},
	}
	for _, tc := range cases {
		enabled, warning, err := resolveJailer(tc.choice, tc.avail)
		if enabled != tc.wantEnabled || (warning != "") != tc.wantWarning {
			t.Errorf("resolveJailer(%d, usable=%v) = enabled=%v warning=%q", tc.choice, tc.avail.Usable, enabled, warning)
		}
		if tc.wantErrCode == 0 && err != nil {
			t.Errorf("resolveJailer(%d, usable=%v) err=%v", tc.choice, tc.avail.Usable, err)
		}
		if tc.wantErrCode != 0 && errs.CodeOf(err) != tc.wantErrCode {
			t.Errorf("resolveJailer(%d, usable=%v) err code=%d, want %d (%v)", tc.choice, tc.avail.Usable, errs.CodeOf(err), tc.wantErrCode, err)
		}
		if err != nil && !strings.Contains(err.Error(), "--no-jailer") {
			t.Errorf("fail-closed error must mention --no-jailer: %v", err)
		}
	}
}

func TestCreateDefaultsToJailerWhenUsable(t *testing.T) {
	setupJailerCreateTest(t, true)
	stderr, err := createVM(t, "--name", "jailed", "alpine:3.20")
	if err != nil {
		t.Fatalf("create: %v (stderr %q)", err, stderr)
	}
	v, err := Load("jailed")
	if err != nil {
		t.Fatal(err)
	}
	// Per-VM jailer UID/GID from the allocation range, not shared 1000.
	if v.JailerOptOut {
		t.Fatal("jailed VM must not carry the opt-out marker")
	}
	if v.Jailer == nil || !v.Jailer.Enabled || v.Jailer.UID < JailerUIDBase || v.Jailer.GID != v.Jailer.UID {
		t.Fatalf("new VM must default to jailer on with per-VM uid: %+v", v.Jailer)
	}
	// A second VM gets a different uid.
	if _, err := createVM(t, "--name", "jailed2", "alpine:3.20"); err != nil {
		t.Fatalf("create second: %v", err)
	}
	v2, err := Load("jailed2")
	if err != nil {
		t.Fatal(err)
	}
	if v2.Jailer == nil || v2.Jailer.UID == v.Jailer.UID {
		t.Fatalf("jailer uids must differ per VM: %d vs %+v", v.Jailer.UID, v2.Jailer)
	}
	spec, err := jailer.LoadSpec("jailed")
	if err != nil || !spec.Enabled {
		t.Fatalf("sidecar spec must be enabled: %+v err=%v", spec, err)
	}
	if strings.Contains(stderr, "warn") {
		t.Fatalf("no warning expected with usable jailer: %q", stderr)
	}
}

func TestCreateDefaultJailerUnavailableFailsClosed(t *testing.T) {
	setupJailerCreateTest(t, false)
	// Default create with no usable jailer fails closed: no record,
	// never a silently unjailed VM.
	_, err := createVM(t, "--name", "fallback", "alpine:3.20")
	if err == nil || errs.CodeOf(err) != errs.ExitHost ||
		!strings.Contains(err.Error(), "jailer is required by default") ||
		!strings.Contains(err.Error(), "--no-jailer") {
		t.Fatalf("default create without jailer: want fail-closed host error, got %v", err)
	}
	if _, err := Load("fallback"); err == nil {
		t.Fatal("fail-closed create must not leave a VM record")
	}
	// Empty-record create fails closed the same way.
	if err := createEmpty("empty-default"); err == nil || errs.CodeOf(err) != errs.ExitHost {
		t.Fatalf("createEmpty without jailer: want fail-closed, got %v", err)
	}
	// Explicit --no-jailer is the only way in, and the opt-out is
	// persisted so start can distinguish it from a legacy record.
	// A stale enabled sidecar must not re-enable the jailer.
	if err := jailer.SaveSpec("fallback", jailer.DefaultSpec()); err != nil {
		t.Fatal(err)
	}
	stderr, err := createVM(t, "--no-jailer", "--name", "fallback", "alpine:3.20")
	if err != nil {
		t.Fatalf("create --no-jailer without jailer binary: %v", err)
	}
	v, err := Load("fallback")
	if err != nil {
		t.Fatal(err)
	}
	if v.Jailer != nil && v.Jailer.Enabled {
		t.Fatalf("opt-out VM must be unjailed: %+v", v.Jailer)
	}
	if !v.JailerOptOut {
		t.Fatal("explicit --no-jailer must persist JailerOptOut marker")
	}
	if spec, _ := jailer.LoadSpec("fallback"); spec.Enabled {
		t.Fatalf("stale sidecar must be cleared: %+v", spec)
	}
	if strings.Contains(stderr, "warn") {
		t.Fatalf("explicit opt-out must not warn: %q", stderr)
	}
}

func TestCreateNoJailerOptOut(t *testing.T) {
	setupJailerCreateTest(t, true)
	if err := jailer.SaveSpec("optout", jailer.DefaultSpec()); err != nil {
		t.Fatal(err)
	}
	stderr, err := createVM(t, "--no-jailer", "--name", "optout", "alpine:3.20")
	if err != nil {
		t.Fatalf("create --no-jailer: %v", err)
	}
	v, err := Load("optout")
	if err != nil {
		t.Fatal(err)
	}
	if v.Jailer != nil && v.Jailer.Enabled {
		t.Fatalf("--no-jailer VM must be unjailed: %+v", v.Jailer)
	}
	if !v.JailerOptOut {
		t.Fatal("--no-jailer must persist JailerOptOut marker")
	}
	if spec, _ := jailer.LoadSpec("optout"); spec.Enabled {
		t.Fatalf("stale sidecar must be cleared on opt-out: %+v", spec)
	}
	if strings.Contains(stderr, "warn") {
		t.Fatalf("explicit opt-out must not warn: %q", stderr)
	}
	// --jailer=false is the same opt-out.
	if _, err := createVM(t, "--jailer=false", "--name", "optout2", "alpine:3.20"); err != nil {
		t.Fatalf("create --jailer=false: %v", err)
	}
	if v2, _ := Load("optout2"); (v2.Jailer != nil && v2.Jailer.Enabled) || !v2.JailerOptOut {
		t.Fatalf("--jailer=false VM must be unjailed with opt-out marker: %+v optout=%v", v2.Jailer, v2.JailerOptOut)
	}
}

func TestCreateExplicitJailerUnavailableFailsClosed(t *testing.T) {
	setupJailerCreateTest(t, false)
	for _, args := range [][]string{
		{"--jailer", "--name", "explicit", "alpine:3.20"},
		{"--jailer-uid", "1200", "--name", "explicit2", "alpine:3.20"},
	} {
		_, err := createVM(t, args...)
		if err == nil || errs.CodeOf(err) != errs.ExitHost || !strings.Contains(err.Error(), "jailer was requested but is unavailable") {
			t.Fatalf("create %v: want fail-closed host error, got %v", args, err)
		}
	}
	if _, err := Load("explicit"); err == nil {
		t.Fatal("explicit-jailer failure must not leave a VM record")
	}
}

func TestCreateJailerFlagConflicts(t *testing.T) {
	setupJailerCreateTest(t, true)
	for _, args := range [][]string{
		{"--jailer", "--no-jailer", "--name", "c1", "alpine:3.20"},
		{"--no-jailer", "--cpuset", "0", "--name", "c2", "alpine:3.20"},
		{"--no-jailer", "--jailer-uid", "1200", "--name", "c3", "alpine:3.20"},
	} {
		_, err := createVM(t, args...)
		if err == nil || errs.CodeOf(err) != errs.ExitUsage {
			t.Fatalf("create %v: want usage error, got %v", args, err)
		}
	}
}

func TestCreateYMLJailerChoiceAndCLIOverride(t *testing.T) {
	setupJailerCreateTest(t, true)
	p := filepath.Join(t.TempDir(), "firecracker.yml")
	content := "build: {name: ymlvm, from: alpine:3.20}\n"
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(t.TempDir(), "firecracker.yml")
	_ = os.WriteFile(bad, []byte("jailer: false\n"), 0o600)
	if _, err := createVM(t, "-f", bad, "--name", "yml-bad", "alpine:3.20"); err == nil {
		t.Fatal("jailer shorthand accepted")
	}
	if _, err := createVM(t, "-f", p, "--no-jailer", "--name", "yml-off", "alpine:3.20"); err != nil {
		t.Fatal(err)
	}
	if v, _ := Load("yml-off"); (v.Jailer != nil && v.Jailer.Enabled) || !v.JailerOptOut {
		t.Fatalf("--no-jailer must opt out with marker: %+v optout=%v", v.Jailer, v.JailerOptOut)
	}
	if _, err := createVM(t, "-f", p, "--jailer", "--name", "yml-on", "alpine:3.20"); err != nil {
		t.Fatal(err)
	}
	if v, _ := Load("yml-on"); v.Jailer == nil || !v.Jailer.Enabled {
		t.Fatalf("--jailer must enable: %+v", v.Jailer)
	}
}

func TestExistingRecordUnchangedByJailerDefault(t *testing.T) {
	setupJailerCreateTest(t, true)
	// A pre-existing unjailed record (created before the default, or
	// with --no-jailer) is not upgraded by a later create attempt or
	// by loading it.
	writeRecord(t, &KotoVM{Name: "old", Image: "alpine:3.20", State: "created", Network: "none"})
	if _, err := createVM(t, "--name", "old", "alpine:3.20"); err == nil {
		t.Fatal("create over existing VM must fail")
	}
	v, err := Load("old")
	if err != nil {
		t.Fatal(err)
	}
	if v.Jailer != nil && v.Jailer.Enabled {
		t.Fatalf("existing record must stay unjailed: %+v", v.Jailer)
	}
}

func TestCreateEmptyJailerDefaultAndOptOut(t *testing.T) {
	setupJailerCreateTest(t, true)
	if err := createEmpty("empty-jailed"); err != nil {
		t.Fatalf("createEmpty: %v", err)
	}
	if v, _ := Load("empty-jailed"); v.Jailer == nil || !v.Jailer.Enabled || v.JailerOptOut {
		t.Fatalf("empty VM must default to jailer on: %+v", v.Jailer)
	}
	if err := VMGroup([]string{"create", "--no-jailer", "empty-off"}, Cmds{}); err != nil {
		t.Fatalf("vm create --no-jailer: %v", err)
	}
	if v, _ := Load("empty-off"); (v.Jailer != nil && v.Jailer.Enabled) || !v.JailerOptOut {
		t.Fatalf("vm create --no-jailer must be unjailed with marker: %+v optout=%v", v.Jailer, v.JailerOptOut)
	}
	if err := VMGroup([]string{"create", "--jailer", "--no-jailer", "empty-conflict"}, Cmds{}); err == nil ||
		errs.CodeOf(err) != errs.ExitUsage {
		t.Fatalf("vm create --jailer --no-jailer: want usage error, got %v", err)
	}
	// Flagged image form still routes to RunCmd (handled=false).
	if _, _, handled, _ := parseEmptyCreate([]string{"--no-jailer", "--name", "x", "alpine:3.20"}); handled {
		t.Fatal("vm create with --name/IMAGE must route to RunCmd")
	}
}
