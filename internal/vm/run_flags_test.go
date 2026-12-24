package vm

import (
	"os"
	"path/filepath"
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
	yml := writeYMLFile(t, `koto: 1
name: demo
services:
  web:
    image: alpine:3.20
    memory: 512M
    boot:
      args: quiet
      initrd: /tmp/initrd.img
      init: /sbin/init
    balloon:
      amount_mib: 128
      deflate_on_oom: false
      stats_polling_interval_s: 5
    entropy:
      enabled: true
    enclave:
      enabled: true
    drives:
      - id: data
        path: /tmp/data.ext4
        mount: /data
        read_only: true
    pmem:
      - id: pmem0
        path: /tmp/pmem.img
    devices:
      passthrough:
        - id: gpu0
          pci_address: 0000:01:00.0
    firecracker:
      memory_hotplug:
        total_size_mib: 1024
        slot_size_mib: 128
      mmds:
        version: V2
        data:
          hostname: web
      vsock:
        guest_cid: 42
      logger:
        level: Debug
      network_interface:
        guest_mac: "06:00:AC:10:00:02"
        mtu: 9000
      jailer:
        uid: 12345
        cgroups: {pids.max: "512"}
        resource_limits: {no_file: 4096, fsize: 2G}
`)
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
	if v.BootArgs != "quiet" || v.Initrd != "/tmp/initrd.img" || v.InitPath != "/sbin/init" {
		t.Errorf("boot args=%q initrd=%q init=%q", v.BootArgs, v.Initrd, v.InitPath)
	}
	if v.MemoryHotplug == nil || v.MemoryHotplug.TotalSizeMiB != 1024 || v.MemoryHotplug.SlotSizeMiB != 128 {
		t.Errorf("hotplug %+v", v.MemoryHotplug)
	}
	if v.Entropy == nil || !v.Entropy.Enabled {
		t.Errorf("entropy %+v", v.Entropy)
	}
	if v.Enclave == nil || !v.Enclave.Enabled {
		t.Errorf("enclave %+v", v.Enclave)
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
	if len(v.Pmem) != 1 || len(v.Passthrough) != 1 || v.Passthrough[0].PCIAddress != "0000:01:00.0" {
		t.Errorf("pmem/passthrough %+v %+v", v.Pmem, v.Passthrough)
	}
	if v.Jailer == nil || v.Jailer.UID != 12345 || v.Jailer.NoFile != 4096 ||
		v.Jailer.FSizeBytes != 2<<30 || v.Jailer.Cgroups["pids.max"] != "512" {
		t.Errorf("jailer %+v", v.Jailer)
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
