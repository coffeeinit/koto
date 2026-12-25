package vm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeYMLFile(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "koto.yml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestValidCPUSet(t *testing.T) {
	for _, ok := range []string{"0", "0,2", "0-3", "0,2-3,7"} {
		if !validCPUSet(ok) {
			t.Errorf("validCPUSet(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "a", "3-1", "0-", "-1", "0,,1", "99999"} {
		if validCPUSet(bad) {
			t.Errorf("validCPUSet(%q) = true", bad)
		}
	}
}

// run -f must hydrate balloon/boot/firecracker exactly like apply:
// previously these parsed fields were silently dropped on run.
func TestCreateYMLFirecrackerHydration(t *testing.T) {
	setupJailerCreateTest(t, true)
	yml := writeYMLFile(t, "build: {name: alpine, tag: '3.20', from: alpine:3.20}\n"+
		"machine-config: {vcpu_count: 1, mem_size_mib: 512}\n"+
		"boot-source: {kernel_image_path: /var/koto/vmlinux, boot_args: \"quiet init=/sbin/init\", initrd_path: /tmp/initrd.img}\n"+
		"balloon: {amount_mib: 128, deflate_on_oom: false, stats_polling_interval_s: 5}\n"+
		"entropy: {rate_limiter: {bandwidth: {size: 1024, refill_time: 1000}}}\n"+
		"drives: [{drive_id: data, path_on_host: /tmp/data.ext4, is_read_only: true}]\n"+
		"pmem: [{id: pmem0, path_on_host: /tmp/pmem.img}]\n"+
		"memory-hotplug: {total_size_mib: 1024, slot_size_mib: 128}\n"+
		"mmds-config: {version: V2, network_interfaces: [eth0], data: {hostname: web}}\n"+
		"vsock: {guest_cid: 42}\nlogger: {level: Debug}\n"+
		"network-interfaces: [{iface_id: eth0, host_dev_name: tap0, guest_mac: \"06:00:AC:10:00:02\", mtu: 9000}]\n")
	if _, err := createVM(t, "-f", yml, "--name", "yml-fc", "alpine:3.20"); err != nil {
		t.Fatalf("create -f: %v", err)
	}
	v, err := Load("yml-fc")
	if err != nil {
		t.Fatal(err)
	}
	if v.Balloon == nil || v.Balloon.TargetMiB != 128 || v.Balloon.DeflateOnOOM ||
		v.Balloon.StatsPollingIntervalS != 5 {
		t.Errorf("balloon %+v", v.Balloon)
	}
	if v.BootArgs != "quiet init=/sbin/init" || v.Initrd != "/tmp/initrd.img" {
		t.Errorf("boot args=%q initrd=%q init=%q", v.BootArgs, v.Initrd, v.InitPath)
	}
	if v.MemoryHotplug == nil || v.MemoryHotplug.TotalSizeMiB != 1024 || v.MemoryHotplug.SlotSizeMiB != 128 {
		t.Errorf("hotplug %+v", v.MemoryHotplug)
	}
	if v.Entropy == nil || !v.Entropy.Enabled {
		t.Errorf("entropy %+v", v.Entropy)
	}
	if v.MMDS == nil || !v.MMDS.Enabled || v.MMDS.Version != "V2" || v.MMDS.Data["hostname"] != "web" {
		t.Errorf("mmds %+v", v.MMDS)
	}
	if v.VsockCID != 42 || v.Logger == nil || v.Logger.Level != "Debug" ||
		v.MAC != "06:00:AC:10:00:02" || v.Eth0MTU != 9000 {
		t.Errorf("vsock/logger/net: cid=%d logger=%+v mac=%q mtu=%d", v.VsockCID, v.Logger, v.MAC, v.Eth0MTU)
	}
	if len(v.Mounts) != 1 || v.Mounts[0].DriveID != "data" || !v.Mounts[0].RO {
		t.Errorf("drives %+v", v.Mounts)
	}
	if len(v.Pmem) != 1 || len(v.Passthrough) != 0 {
		t.Errorf("pmem %+v passthrough %+v", v.Pmem, v.Passthrough)
	}
	// Passthrough is incompatible with balloon/pmem/hotplug above:
	// separate VM hydrates id+sbdf only.
	ptYML := writeYMLFile(t, "build: {name: alpine, tag: '3.20', from: alpine:3.20}\n"+
		"machine-config: {vcpu_count: 1, mem_size_mib: 512}\n"+
		"device-passthrough: [{id: gpu0, pci_address: \"0000:01:00.0\"}]\n")
	if _, err := createVM(t, "-f", ptYML, "--name", "yml-pt", "alpine:3.20"); err != nil {
		t.Fatalf("create -f passthrough: %v", err)
	}
	vp, err := Load("yml-pt")
	if err != nil {
		t.Fatal(err)
	}
	if len(vp.Passthrough) != 1 || vp.Passthrough[0].ID != "gpu0" || vp.Passthrough[0].PCIAddress != "0000:01:00.0" {
		t.Errorf("passthrough hydration %+v", vp.Passthrough)
	}
	// CLI flags win over koto.yml.
	if _, err := createVM(t, "-f", yml, "--name", "yml-cli", "--balloon", "64M",
		"--kernel-arg", "loud", "alpine:3.20"); err != nil {
		t.Fatalf("create -f with CLI overrides: %v", err)
	}
	v2, err := Load("yml-cli")
	if err != nil {
		t.Fatal(err)
	}
	if v2.Balloon == nil || v2.Balloon.TargetMiB != 64 || v2.BootArgs != "loud" {
		t.Errorf("CLI must win: balloon %+v boot %q", v2.Balloon, v2.BootArgs)
	}
}

// No-effect guest flags and COMMAND clear-error with bake/MMDS
// guidance; -p clear-errors with allow_in/rebuild guidance.
func TestRunRejectsNoEffectFlagsAndCommand(t *testing.T) {
	setupJailerCreateTest(t, true)
	cases := [][]string{
		{"-e", "A=1", "alpine:3.20"},
		{"--env", "A=1", "alpine:3.20"},
		{"--env-file", "/tmp/env", "alpine:3.20"},
		{"-u", "root", "alpine:3.20"},
		{"--user", "root", "alpine:3.20"},
		{"-w", "/app", "alpine:3.20"},
		{"--workdir", "/app", "alpine:3.20"},
		{"--entrypoint", "/bin/sh", "alpine:3.20"},
		{"--tmpfs", "/cache", "alpine:3.20"},
		{"--hostname", "web", "alpine:3.20"},
		{"--stop-signal", "SIGTERM", "alpine:3.20"},
		{"--dns", "1.1.1.1", "alpine:3.20"},
		{"alpine:3.20", "echo", "hi"},
		{"alpine:3.20", "--", "echo", "hi"},
	}
	for _, args := range cases {
		_, err := createVM(t, args...)
		if err == nil || !strings.Contains(err.Error(), "bake") || !strings.Contains(err.Error(), "MMDS") {
			t.Errorf("create %v err = %v, want bake/MMDS clear error", args, err)
		}
	}
	_, err := createVM(t, "-p", "8080:80", "alpine:3.20")
	if err == nil || !strings.Contains(err.Error(), "no host port publishing/DNAT") ||
		!strings.Contains(err.Error(), "allow_in") || !strings.Contains(err.Error(), "rebuild") {
		t.Errorf("create -p err = %v", err)
	}
}

// Labels are host-only record metadata; -v host folder records a
// snapshot-pack mount (HostPath), explicit volume is preferred.
func TestRunLabelsHostOnlyAndHostFolderMount(t *testing.T) {
	setupJailerCreateTest(t, true)
	dir := t.TempDir()
	if _, err := createVM(t, "--name", "lbl", "--network", "none",
		"--label", "team=core", "-v", dir+":/data:ro", "alpine:3.20"); err != nil {
		t.Fatal(err)
	}
	v, err := Load("lbl")
	if err != nil {
		t.Fatal(err)
	}
	if v.Labels["team"] != "core" {
		t.Errorf("labels %+v", v.Labels)
	}
	if len(v.Mounts) != 1 || v.Mounts[0].HostPath != dir || v.Mounts[0].Dest != "/data" || !v.Mounts[0].RO {
		t.Errorf("host folder mount %+v, want snapshot-pack HostPath mount", v.Mounts)
	}
	if len(v.Ports) != 0 {
		t.Errorf("ports %+v, want none", v.Ports)
	}
}
