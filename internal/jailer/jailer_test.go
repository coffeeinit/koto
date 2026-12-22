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

func TestBuildJailerArgsExactFullSpec(t *testing.T) {
	spec := Spec{
		Enabled: true, ID: "app-vm", ExecFile: "/opt/fc/firecracker",
		UID: 10001, GID: 10002, ChrootBaseDir: "/srv/jailer",
		CgroupVersion: "2", ParentCgroup: "koto", NetNS: "/var/run/netns/app",
		NewPidNS: true, Daemonize: true,
		Cgroups:    map[string]string{"memory.max": "536870912", "pids.max": "512"},
		NoFile:     4096,
		FSizeBytes: 2 << 30,
		ExtraArgs:  []string{"--cgroup", "cpu.weight=200"},
	}
	got := BuildJailerArgs("/usr/local/bin/firecracker", "ignored-name", "/run/api.sock", spec, []string{"--enable-pci"})
	want := []string{
		"--id", "app-vm",
		"--exec-file", "/opt/fc/firecracker",
		"--uid", "10001", "--gid", "10002",
		"--chroot-base-dir", "/srv/jailer",
		"--cgroup-version", "2",
		"--parent-cgroup", "koto",
		"--netns", "/var/run/netns/app",
		"--new-pid-ns", "--daemonize",
		"--resource-limit", "no-file=4096",
		"--resource-limit", "fsize=2147483648",
		"--cgroup", "memory.max=536870912",
		"--cgroup", "pids.max=512",
		"--cgroup", "cpu.weight=200",
		"--", "--api-sock", "/run/api.sock", "--enable-pci",
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("argv mismatch:\n got %q\nwant %q", got, want)
	}
	for _, bad := range [][]string{{"--uid=0"}, {"--id", "x"}, {"--", "--api-sock", "/x"}, {"--cgroup"}} {
		if err := ValidateExtraArgs(bad); err == nil {
			t.Errorf("extra_args %v accepted", bad)
		}
	}
	if err := ValidateExtraArgs([]string{"--cgroup=cpu.weight=200", "--daemonize"}); err != nil {
		t.Errorf("allowlisted extra_args rejected: %v", err)
	}
}
