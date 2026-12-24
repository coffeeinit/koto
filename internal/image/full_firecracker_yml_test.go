package image

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/fc"
)

// Every official FullVmConfiguration top key (15) + build + networking.firewall
// in examples/full-firecracker/firecracker.yml parses, validates, round-trips.
// serial is separate PUT /serial, not a FullVmConfiguration key: fc struct
// round-trip variant below. enclave/pmem/passthrough parser-valid; host boot
// may reject without support.
func TestFullFirecrackerYML(t *testing.T) {
	path := filepath.Join("..", "..", "examples", "full-firecracker", "firecracker.yml")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"build:", "balloon:", "drives:", "boot-source:", "cpu-config:", "enclave:", "logger:", "machine-config:", "metrics:", "memory-hotplug:", "mmds-config:", "network-interfaces:", "pmem:", "vsock:", "entropy:", "device-passthrough:", "networking:"} {
		if !strings.Contains(string(b), "\n"+k) && !strings.HasPrefix(string(b), k) {
			t.Errorf("missing top key %s", k)
		}
	}
	y, err := LoadKotoYML(path)
	if err != nil {
		t.Fatal(err)
	}
	if issues := ValidateKotoYML(y); len(issues) > 0 {
		t.Fatalf("validate: %v", issues)
	}
	s := y.DefaultRun
	if s.CPUs != 2 || s.Kernel != "/var/koto/vmlinux" || len(s.Drives) != 2 || len(s.Pmem) != 1 || len(s.Passthrough) != 1 {
		t.Fatalf("fold: cpus=%d kernel=%q drives=%d pmem=%d passthrough=%d", s.CPUs, s.Kernel, len(s.Drives), len(s.Pmem), len(s.Passthrough))
	}
	f := s.Firecracker
	if f == nil || f.Balloon == nil || f.CPUConfig == nil || f.Enclave == nil || f.Logger == nil || f.Metrics == nil || f.MemoryHotplug == nil || f.MMDS == nil || f.Vsock == nil || f.Entropy == nil || f.NetworkInterface == nil {
		t.Fatalf("firecracker fold incomplete: %+v", f)
	}
	if mode, out, _ := s.Firewall(); mode != "allowlist" || len(out) != 1 {
		t.Fatalf("firewall mode=%q out=%v", mode, out)
	}
	// Unknown top key rejected.
	if _, err := LoadKotoYML(writeYML(t, "firecracker.yml", string(b)+"\nbogus-key: 1\n")); err == nil {
		t.Fatal("unknown top key accepted")
	}
	// API struct round-trip incl serial variant.
	cfg := fc.FullVmConfiguration{
		MachineConfig: &fc.MachineConfiguration{VcpuCount: 2, MemSizeMiB: 512},
		BootSource:    &fc.BootSource{KernelImagePath: "/var/koto/vmlinux"},
		Balloon:       &fc.Balloon{AmountMiB: 128, DeflateOnOOM: true},
		Vsock:         &fc.Vsock{GuestCID: 3, UDSPath: "/run/koto/full.vsock"},
		Entropy:       &fc.EntropyDevice{},
	}
	serial := fc.SerialConfig{SerialOutPath: "/var/log/koto/serial.log", RateLimiter: &fc.TokenBucket{Size: 1048576, RefillTime: 1000}}
	for name, v := range map[string]any{"full": cfg, "serial": serial} {
		jb, _ := json.Marshal(v)
		var back map[string]any
		if err := json.Unmarshal(jb, &back); err != nil || len(back) == 0 {
			t.Fatalf("%s round-trip: %v %s", name, err, jb)
		}
	}
}
