package jailer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJailerSpecAndBuildArgs(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))

	spec := DefaultSpec()
	spec.CPUQuotaUS = 50000
	spec.MemoryMiB = 512
	spec.PidsMax = 128
	spec.FSizeMiB = 1024
	spec.NetNS = "/var/run/netns/koto-iso"

	if err := SaveSpec("web-vm", spec); err != nil {
		t.Fatalf("SaveSpec: %v", err)
	}
	loaded, err := LoadSpec("web-vm")
	if err != nil || !loaded.Enabled || loaded.CPUQuotaUS != 50000 || loaded.NetNS != "/var/run/netns/koto-iso" {
		t.Fatalf("LoadSpec unexpected: %+v err=%v", loaded, err)
	}

	argv := BuildJailerArgs("/usr/local/bin/firecracker", "web-vm", "/run/fc.sock", loaded, []string{"--boot-timer"})
	joined := strings.Join(argv, " ")
	for _, want := range []string{
		"--id web-vm",
		"--exec-file /usr/local/bin/firecracker",
		"--cgroup-version 2",
		"--cgroup cpu.max=50000 100000",
		"--cgroup memory.max=536870912",
		"--cgroup pids.max=128",
		"--resource-limit no-file=2048",
		"--netns /var/run/netns/koto-iso",
		"--new-pid-ns",
		"-- --api-sock /run/fc.sock --boot-timer",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in jailer argv %q", want, joined)
		}
	}
}

func TestProbeAvailability(t *testing.T) {
	errMissing := &os.PathError{Op: "exec", Path: "jailer", Err: os.ErrNotExist}
	cases := []struct {
		name       string
		lookPath   func(string) (string, error)
		version    func(string) (string, error)
		wantUsable bool
		wantReason string
	}{
		{
			name:       "missing",
			lookPath:   func(string) (string, error) { return "", errMissing },
			version:    func(string) (string, error) { return "", nil },
			wantReason: "not found on PATH",
		},
		{
			name:       "not executable",
			lookPath:   func(string) (string, error) { return "/usr/local/bin/jailer", os.ErrPermission },
			version:    func(string) (string, error) { return "", nil },
			wantReason: "not executable",
		},
		{
			name:       "version fails",
			lookPath:   func(string) (string, error) { return "/usr/local/bin/jailer", nil },
			version:    func(string) (string, error) { return "", os.ErrInvalid },
			wantReason: "--version failed",
		},
		{
			name:       "version empty",
			lookPath:   func(string) (string, error) { return "/usr/local/bin/jailer", nil },
			version:    func(string) (string, error) { return " \n", nil },
			wantReason: "printed nothing",
		},
		{
			name:       "usable",
			lookPath:   func(string) (string, error) { return "/usr/local/bin/jailer", nil },
			version:    func(string) (string, error) { return "Jailer v1.19.0\n", nil },
			wantUsable: true,
		},
	}
	for _, tc := range cases {
		a := probe(tc.lookPath, tc.version)
		if a.Usable != tc.wantUsable {
			t.Errorf("%s: usable=%v, want %v (%+v)", tc.name, a.Usable, tc.wantUsable, a)
		}
		if tc.wantUsable && (a.Version != "Jailer v1.19.0" || a.Reason != "") {
			t.Errorf("%s: %+v", tc.name, a)
		}
		if !tc.wantUsable && !strings.Contains(a.Reason, tc.wantReason) {
			t.Errorf("%s: reason %q missing %q", tc.name, a.Reason, tc.wantReason)
		}
	}
}

func TestRemoveSpecClearsStaleConfig(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := SaveSpec("web-vm", DefaultSpec()); err != nil {
		t.Fatalf("SaveSpec: %v", err)
	}
	if err := RemoveSpec("web-vm"); err != nil {
		t.Fatalf("RemoveSpec: %v", err)
	}
	s, err := LoadSpec("web-vm")
	if err != nil || s.Enabled {
		t.Fatalf("spec after RemoveSpec: %+v err=%v", s, err)
	}
	// Removing again (no spec) is not an error.
	if err := RemoveSpec("web-vm"); err != nil {
		t.Fatalf("RemoveSpec absent: %v", err)
	}
}
