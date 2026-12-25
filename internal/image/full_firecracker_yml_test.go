package image

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/fc"
)

// examples/full-firecracker is split because not every official key
// can run in one VM: firecracker.yml is the runnable compatible
// subset, catalogue-enclave.yml / catalogue-passthrough.yml carry
// the conflicting keys in runnable shapes, and catalogue-all-keys.yml
// is the NON-RUNNABLE all-15-keys catalogue that validation must
// reject naming the incompatibilities. serial is separate
// PUT /serial, not a FullVmConfiguration key: fc struct round-trip
// variant below.
func TestFullFirecrackerYML(t *testing.T) {
	dir := filepath.Join("..", "..", "examples", "full-firecracker")

	// Runnable example parses, validates and folds.
	path := filepath.Join(dir, "firecracker.yml")
	y, err := LoadKotoYML(path)
	if err != nil {
		t.Fatal(err)
	}
	if issues := ValidateKotoYML(y); len(issues) > 0 {
		t.Fatalf("validate: %v", issues)
	}
	s := y.DefaultRun
	if s.CPUs != 2 || s.Kernel != "/var/koto/vmlinux" || len(s.Drives) != 2 {
		t.Fatalf("fold: cpus=%d kernel=%q drives=%d", s.CPUs, s.Kernel, len(s.Drives))
	}
	f := s.Firecracker
	if f == nil || f.Balloon == nil || f.CPUConfig == nil || f.Logger == nil || f.Metrics == nil || f.MemoryHotplug == nil || f.MMDS == nil || f.Vsock == nil || f.Entropy == nil || f.NetworkInterface == nil {
		t.Fatalf("firecracker fold incomplete: %+v", f)
	}
	if mode, out, _ := s.Firewall(); mode != "allowlist" || len(out) != 1 {
		t.Fatalf("firewall mode=%q out=%v", mode, out)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Unknown top key rejected.
	if _, err := LoadKotoYML(writeYML(t, "firecracker.yml", string(b)+"\nbogus-key: 1\n")); err == nil {
		t.Fatal("unknown top key accepted")
	}

	// Enclave and passthrough catalogues validate in their own
	// compatible shapes (host support is a boot concern, not parse).
	for _, name := range []string{"catalogue-enclave.yml", "catalogue-passthrough.yml"} {
		cy, err := LoadKotoYML(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if issues := ValidateKotoYML(cy); len(issues) > 0 {
			t.Fatalf("%s validate: %v", name, issues)
		}
	}
	enc, err := LoadKotoYML(filepath.Join(dir, "catalogue-enclave.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if enc.DefaultRun.Firecracker == nil || enc.DefaultRun.Firecracker.Enclave == nil ||
		enc.DefaultRun.Firecracker.Enclave.Enabled == nil || !*enc.DefaultRun.Firecracker.Enclave.Enabled {
		t.Fatalf("enclave catalogue fold: %+v", enc.DefaultRun.Firecracker)
	}
	pt, err := LoadKotoYML(filepath.Join(dir, "catalogue-passthrough.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(pt.DefaultRun.Passthrough) != 1 {
		t.Fatalf("passthrough catalogue fold: %+v", pt.DefaultRun.Passthrough)
	}

	// All-keys catalogue: every official top key present, labelled
	// NON-RUNNABLE, and validation rejects the combination.
	allPath := filepath.Join(dir, "catalogue-all-keys.yml")
	ab, err := os.ReadFile(allPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ab), "NON-RUNNABLE") {
		t.Fatal("catalogue-all-keys.yml must be labelled NON-RUNNABLE")
	}
	for _, k := range []string{"build:", "balloon:", "drives:", "boot-source:", "cpu-config:", "enclave:", "logger:", "machine-config:", "metrics:", "memory-hotplug:", "mmds-config:", "network-interfaces:", "pmem:", "vsock:", "entropy:", "device-passthrough:", "networking:"} {
		if !strings.Contains(string(ab), "\n"+k) && !strings.HasPrefix(string(ab), k) {
			t.Errorf("catalogue missing top key %s", k)
		}
	}
	if _, err := LoadKotoYML(allPath); err == nil ||
		!strings.Contains(err.Error(), "not compatible") {
		t.Fatalf("all-keys catalogue must be rejected as incompatible, got %v", err)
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
