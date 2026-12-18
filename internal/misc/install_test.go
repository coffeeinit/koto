package misc

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/errs"
)

func writeFakeBinary(t *testing.T, dir, name, content string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// Install copies koto + sibling koto-init into a temp prefix, creates
// state dirs, is idempotent, and never touches a real prefix.
func TestInstallToTempPrefix(t *testing.T) {
	srcDir := t.TempDir()
	src := writeFakeBinary(t, srcDir, "koto", "fake-koto-v1")
	writeFakeBinary(t, srcDir, "koto-init", "fake-init")
	prefix := filepath.Join(t.TempDir(), "bin")
	home := filepath.Join(t.TempDir(), "state")
	doctorRan := false
	o := installOptions{
		prefix: prefix, source: src, stateHome: home,
		doctor: func() error { doctorRan = true; return nil },
	}
	if err := doInstall(o); err != nil {
		t.Fatalf("install: %v", err)
	}
	if !doctorRan {
		t.Fatal("doctor checks were not run")
	}
	for name, want := range map[string]string{"koto": "fake-koto-v1", "koto-init": "fake-init"} {
		data, err := os.ReadFile(filepath.Join(prefix, name))
		if err != nil || string(data) != want {
			t.Fatalf("%s = %q err=%v", name, data, err)
		}
		info, _ := os.Stat(filepath.Join(prefix, name))
		if info.Mode().Perm() != 0o755 {
			t.Fatalf("%s mode = %v, want 0755", name, info.Mode().Perm())
		}
	}
	for _, d := range []string{"images", "vms", "kernels", "profiles"} {
		if _, err := os.Stat(filepath.Join(home, d)); err != nil {
			t.Fatalf("state dir %s missing: %v", d, err)
		}
	}
	// Idempotent second install.
	if err := doInstall(o); err != nil {
		t.Fatalf("reinstall: %v", err)
	}
}

// Doctor failure is reported (exit 4) but does not roll back the install.
func TestInstallDoctorFailureKeepsBinary(t *testing.T) {
	src := writeFakeBinary(t, t.TempDir(), "koto", "fake")
	prefix := filepath.Join(t.TempDir(), "bin")
	o := installOptions{
		prefix: prefix, source: src, stateHome: filepath.Join(t.TempDir(), "state"),
		doctor: func() error { return errors.New("host check failed") },
	}
	err := doInstall(o)
	if errs.CodeOf(err) != errs.ExitHost {
		t.Fatalf("err = %v (code %d), want exit 4", err, errs.CodeOf(err))
	}
	if _, serr := os.Stat(filepath.Join(prefix, "koto")); serr != nil {
		t.Fatalf("binary rolled back on doctor failure: %v", serr)
	}
}

func TestInstallRejectsBadPrefixAndMissingInit(t *testing.T) {
	src := writeFakeBinary(t, t.TempDir(), "koto", "fake")
	for _, prefix := range []string{"", "relative/bin", "/", "/usr"} {
		o := installOptions{prefix: prefix, source: src, skipDoctor: true}
		if err := doInstall(o); err == nil {
			t.Fatalf("prefix %q accepted", prefix)
		}
	}
	o := installOptions{
		prefix: filepath.Join(t.TempDir(), "bin"), source: src,
		initSource: filepath.Join(t.TempDir(), "nope"), initGiven: true, skipDoctor: true,
	}
	if err := doInstall(o); errs.CodeOf(err) != errs.ExitNotFound {
		t.Fatalf("missing explicit koto-init: err=%v", err)
	}
}

// Uninstall removes binaries, preserves state by default, purges only
// with --purge, and refuses while a VM is recorded running.
func TestUninstallPreservesStateUnlessPurge(t *testing.T) {
	prefix := filepath.Join(t.TempDir(), "bin")
	writeFakeBinary(t, prefix, "koto", "fake")
	writeFakeBinary(t, prefix, "koto-init", "fake")
	home := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(filepath.Join(home, "vms", "web"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "vms", "web", "vm.json"),
		[]byte(`{"Name":"web","State":"running"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := doUninstall(uninstallOptions{prefix: prefix, stateHome: home}); err == nil ||
		!strings.Contains(err.Error(), "still running") {
		t.Fatalf("uninstall with running VM: err=%v", err)
	}
	// Stop the VM record, then uninstall without purge.
	if err := os.WriteFile(filepath.Join(home, "vms", "web", "vm.json"),
		[]byte(`{"Name":"web","State":"exited"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := doUninstall(uninstallOptions{prefix: prefix, stateHome: home}); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	if _, err := os.Stat(filepath.Join(prefix, "koto")); !os.IsNotExist(err) {
		t.Fatal("koto binary not removed")
	}
	if _, err := os.Stat(home); err != nil {
		t.Fatalf("state not preserved: %v", err)
	}
	// Second uninstall: nothing installed.
	if err := doUninstall(uninstallOptions{prefix: prefix, stateHome: home}); errs.CodeOf(err) != errs.ExitNotFound {
		t.Fatalf("repeat uninstall: err=%v", err)
	}
	// Purge removes state; reinstall a binary first so uninstall proceeds.
	writeFakeBinary(t, prefix, "koto", "fake")
	if err := doUninstall(uninstallOptions{prefix: prefix, stateHome: home, purge: true}); err != nil {
		t.Fatalf("uninstall --purge: %v", err)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatal("state not purged")
	}
}

func TestPurgeRefusesDangerousTargets(t *testing.T) {
	prefix := filepath.Join(t.TempDir(), "bin")
	for _, home := range []string{"/", "/var", "relative/state"} {
		if err := validatePurgeTarget(home, prefix); err == nil {
			t.Fatalf("purge target %q accepted", home)
		}
	}
	if err := validatePurgeTarget(filepath.Dir(prefix), prefix); err == nil {
		t.Fatal("purge target containing prefix accepted")
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
		ok   bool
	}{
		{"1.0.0", "1.0.0", 0, true},
		{"v1.1.0", "1.0.9", 1, true},
		{"1.0", "1.0.1", -1, true},
		{"2.0.0-beta", "1.9.9", 1, true},
		{"dev", "1.0.0", 0, false},
		{"", "1.0.0", 0, false},
	}
	for _, c := range cases {
		got, ok := compareVersions(c.a, c.b)
		if got != c.want || ok != c.ok {
			t.Errorf("compareVersions(%q,%q) = %d,%v want %d,%v", c.a, c.b, got, ok, c.want, c.ok)
		}
	}
}

// Upgrade: remote form is a clear deferral (exit 2); --from installs a
// newer binary, refuses a downgrade without --force, and is a no-op at
// the same version.
func TestUpgradeFromLocalBinary(t *testing.T) {
	prefix := filepath.Join(t.TempDir(), "bin")
	writeFakeBinary(t, prefix, "koto", "old")
	versions := map[string]string{filepath.Join(prefix, "koto"): "1.0.0"}
	versionOf := func(path string) (string, error) {
		if v, ok := versions[path]; ok {
			return v, nil
		}
		return "", errors.New("unknown")
	}
	base := upgradeOptions{versionOf: versionOf}
	base.prefix = prefix
	base.skipDoctor = true
	base.stateHome = filepath.Join(t.TempDir(), "state")

	// No --from: clear beta deferral.
	if err := doUpgrade(base); errs.CodeOf(err) != errs.ExitUsage ||
		!strings.Contains(err.Error(), "not built") {
		t.Fatalf("remote upgrade: err=%v", err)
	}
	// --check succeeds and reports local state.
	check := base
	check.check = true
	if err := doUpgrade(check); err != nil {
		t.Fatalf("upgrade --check: %v", err)
	}
	// Downgrade refused.
	old := writeFakeBinary(t, t.TempDir(), "koto", "older")
	versions[old] = "0.9.0"
	down := base
	down.source = old
	if err := doUpgrade(down); err == nil || !strings.Contains(err.Error(), "older") {
		t.Fatalf("downgrade: err=%v", err)
	}
	// Same version: no-op success.
	same := writeFakeBinary(t, t.TempDir(), "koto", "same")
	versions[same] = "1.0.0"
	noop := base
	noop.source = same
	if err := doUpgrade(noop); err != nil {
		t.Fatalf("same-version upgrade: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(prefix, "koto")); string(data) != "old" {
		t.Fatalf("same-version upgrade replaced binary: %q", data)
	}
	// Newer version installs.
	newer := writeFakeBinary(t, t.TempDir(), "koto", "new")
	versions[newer] = "1.1.0"
	up := base
	up.source = newer
	if err := doUpgrade(up); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(prefix, "koto")); string(data) != "new" {
		t.Fatalf("upgraded binary = %q", data)
	}
}

// binaryVersion reads `version --json` from a real executable.
func TestBinaryVersionScript(t *testing.T) {
	script := writeFakeBinary(t, t.TempDir(), "koto",
		"#!/bin/sh\necho '{\"Koto\":\"9.9.9\"}'\n")
	v, err := binaryVersion(script)
	if err != nil || v != "9.9.9" {
		t.Fatalf("binaryVersion = %q err=%v", v, err)
	}
	notKoto := writeFakeBinary(t, t.TempDir(), "other", "#!/bin/sh\necho hello\n")
	if _, err := binaryVersion(notKoto); err == nil {
		t.Fatal("non-koto binary accepted")
	}
}
