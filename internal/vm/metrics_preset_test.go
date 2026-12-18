package vm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/profile"
)

// Metrics: latest record is read from the per-VM metrics file; a VM
// with no file / empty file gets a clear error, never fabricated data.
func TestMetricsFileReadAndExport(t *testing.T) {
	writeVM(t, "web")
	if _, err := LatestMetrics("web"); err == nil ||
		!strings.Contains(err.Error(), "no metrics file") {
		t.Fatalf("missing metrics file: err=%v", err)
	}
	if err := PrepareMetricsFile("web"); err != nil {
		t.Fatal(err)
	}
	if _, err := LatestMetrics("web"); err == nil ||
		!strings.Contains(err.Error(), "no metrics recorded") {
		t.Fatalf("empty metrics file: err=%v", err)
	}
	records := "{\"api_server\":{\"process_startup_time_us\":10}}\n" +
		"{\"api_server\":{\"process_startup_time_us\":20}}\n\n"
	if err := os.WriteFile(MetricsPath("web"), []byte(records), 0o600); err != nil {
		t.Fatal(err)
	}
	latest, err := LatestMetrics("web")
	if err != nil || !strings.Contains(latest, `"process_startup_time_us":20`) {
		t.Fatalf("latest = %q err=%v", latest, err)
	}
	out := filepath.Join(t.TempDir(), "metrics.json")
	if err := MetricsCmd([]string{"web", "-o", out}, true); err != nil {
		t.Fatalf("metrics export: %v", err)
	}
	data, err := os.ReadFile(out)
	if err != nil || string(data) != latest+"\n" {
		t.Fatalf("exported = %q err=%v", data, err)
	}
	// Flush on a stopped VM is a clear error, not a silent success.
	v, _ := Load("web")
	if err := FlushMetrics(v); err == nil || !strings.Contains(err.Error(), "only be flushed") {
		t.Fatalf("flush stopped vm: err=%v", err)
	}
	if _, err := FirecrackerMetrics("web", true); err == nil {
		t.Fatal("firecracker metrics --flush on stopped VM succeeded")
	}
}

// Metrics rotation: an oversized file moves to metrics.json.1 and a
// fresh empty file is created.
func TestPrepareMetricsFileRotates(t *testing.T) {
	writeVM(t, "web")
	if err := os.MkdirAll(Dir("web"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(MetricsPath("web"), []byte(strings.Repeat("x", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepareMetricsFile("web", 10); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(MetricsPath("web") + ".1"); err != nil || info.Size() != 100 {
		t.Fatalf("rotated file: info=%v err=%v", info, err)
	}
	if info, err := os.Stat(MetricsPath("web")); err != nil || info.Size() != 0 {
		t.Fatalf("fresh metrics file: info=%v err=%v", info, err)
	}
	// Below the threshold the file is preserved (append across restarts).
	if err := os.WriteFile(MetricsPath("web"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepareMetricsFile("web", 1024); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(MetricsPath("web")); string(data) != "{}\n" {
		t.Fatalf("metrics file truncated below threshold: %q", data)
	}
}

// Preset apply: kernel/rootfs/rootfs-format/boot-args/network/drives
// all land on the VM record; mismatches and running VMs are refused
// without mutating the record.
func TestPresetApplyAllFields(t *testing.T) {
	writeVM(t, "web") // stopped, network "default", no image
	home := os.Getenv("KOTO_HOME")

	// Fixtures: ext4 image, a second network, a drive file, a kernel file.
	img := &image.Image{Name: "py", Tag: "latest", RootfsFormat: "ext4"}
	if err := image.SaveImage(img); err != nil {
		t.Fatal(err)
	}
	if _, err := network.EnsureDefault(); err != nil {
		t.Fatal(err)
	}
	other := &network.Network{
		Name: "sandbox-net", Driver: "nat", Subnet: "172.20.0.0/24",
		Gateway: "172.20.0.1", Bridge: "kt-sandbox", Outbound: "nat",
	}
	if err := network.Save(other); err != nil {
		t.Fatal(err)
	}
	drivePath := filepath.Join(home, "data.ext4")
	if err := os.WriteFile(drivePath, []byte("drive"), 0o600); err != nil {
		t.Fatal(err)
	}
	kernelPath := filepath.Join(home, "vmlinux")
	if err := os.WriteFile(kernelPath, []byte("kernel"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := profile.PresetGroup([]string{"create", "big",
		"--cpus", "4", "--memory", "2GiB",
		"--kernel", kernelPath, "--rootfs", "py:latest",
		"--rootfs-format", "ext4", "--boot-args", "quiet",
		"--network", "sandbox-net",
		"--drive", "data=" + drivePath + "@/data:ro",
	}); err != nil {
		t.Fatalf("preset create: %v", err)
	}
	if err := PresetCmd([]string{"apply", "web", "big"}); err != nil {
		t.Fatalf("preset apply: %v", err)
	}
	v, err := Load("web")
	if err != nil {
		t.Fatal(err)
	}
	if v.CPUs != 4 || v.MemoryMiB != 2048 || v.Preset != "big" ||
		v.Kernel != kernelPath || v.Image != "py:latest" ||
		v.RootfsFormat != "ext4" || v.BootArgs != "quiet" ||
		v.Network != "sandbox-net" || v.IP == "" {
		t.Fatalf("preset not fully applied: %+v", v)
	}
	if len(v.Mounts) != 1 || v.Mounts[0].DriveID != "data" ||
		v.Mounts[0].PathOnHost != drivePath || v.Mounts[0].Dest != "/data" || !v.Mounts[0].RO {
		t.Fatalf("preset drive not applied: %+v", v.Mounts)
	}
	n, err := network.Load("sandbox-net")
	if err != nil || len(n.Members) != 1 || n.Members[0] != "web" {
		t.Fatalf("network membership: %+v err=%v", n, err)
	}

	// Rootfs-format mismatch is refused and leaves the VM unchanged.
	if err := profile.PresetGroup([]string{"create", "wrongfmt",
		"--rootfs", "py:latest", "--rootfs-format", "squashfs"}); err != nil {
		t.Fatal(err)
	}
	if err := PresetCmd([]string{"apply", "web", "wrongfmt"}); err == nil ||
		!strings.Contains(err.Error(), "does not match") {
		t.Fatalf("format mismatch: err=%v", err)
	}
	if v, _ := Load("web"); v.Preset != "big" || v.RootfsFormat != "ext4" {
		t.Fatalf("VM mutated by refused preset: %+v", v)
	}

	// Unknown kernel / network / drive are refused before mutation.
	for name, args := range map[string][]string{
		"badkernel":  {"create", "badkernel", "--kernel", "no-such-kernel"},
		"badnetwork": {"create", "badnetwork", "--network", "no-such-net"},
		"baddrive":   {"create", "baddrive", "--drive", "d=/no/such/file"},
	} {
		if err := profile.PresetGroup(args); err != nil {
			t.Fatalf("%s create: %v", name, err)
		}
		if err := PresetCmd([]string{"apply", "web", name}); err == nil {
			t.Fatalf("apply %s succeeded", name)
		}
	}
	if v, _ := Load("web"); v.Preset != "big" {
		t.Fatalf("VM mutated by refused presets: %+v", v)
	}

	// Running VMs refuse preset apply. (PID 0/alive check: use our own
	// pid so Refresh keeps the running state.)
	v, _ = Load("web")
	v.State, v.PID = "running", fakeSupervisor(t, "web")
	if err := Save(v); err != nil {
		t.Fatal(err)
	}
	if err := PresetCmd([]string{"apply", "web", "big"}); err == nil ||
		!strings.Contains(err.Error(), "stop vm") {
		t.Fatalf("apply to running VM: err=%v", err)
	}
}
