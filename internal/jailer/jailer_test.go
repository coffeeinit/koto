package jailer

import (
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
