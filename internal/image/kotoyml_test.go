package image

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadAndValidateKotoV1Manifest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "firecracker.yml")
	body := "build:\n  name: py-sandbox\n  tag: latest\n  from: alpine:3.20\n  format: squashfs\n  packages: [python3, py3-pip]\n" +
		"machine-config: {vcpu_count: 2, mem_size_mib: 1024, smt: true, cpu_template: C3, huge_pages: 2M, track_dirty_pages: true, pcie_hotplug_ports: 4}\n" +
		"boot-source: {kernel_image_path: /var/koto/vmlinux, boot_args: \"console=ttyS0 root=/dev/vda ro init=/sbin/init\"}\n" +
		"drives: [{drive_id: rootfs, path_on_host: py-sandbox.squashfs, is_root_device: true, is_read_only: true}, {drive_id: scratch, path_on_host: /tmp/scratch.ext4, io_engine: Async, cache_type: Writeback, image_format: Raw, num_queues: 2}]\n" +
		"pmem: [{id: pmem0, path_on_host: /tmp/pmem0.img, read_only: true}]\n" +
		"device-passthrough: [{id: accel0, type: vfio-pci, pci_address: \"0000:03:00.0\", msi_vectors: 2}]\n" +
		"mmds-config: {version: V2, disable_host_get: true, network_interfaces: [eth0]}\n" +
		"network-interfaces: [{iface_id: eth0, host_dev_name: tap0}]\n" +
		"networking: {firewall: {mode: deny}}\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	y, err := LoadKotoYML(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(y.Images) != 1 || y.DefaultRun.CPUs != 2 || y.DefaultRun.Kernel != "/var/koto/vmlinux" ||
		y.DefaultRun.CPUTemplate != "C3" || y.DefaultRun.PCIeHotplugPorts != 4 ||
		len(y.DefaultRun.Drives) != 2 || len(y.DefaultRun.Pmem) != 1 || len(y.DefaultRun.Passthrough) != 1 {
		t.Fatalf("official manifest: images=%+v run=%+v", y.Images, y.DefaultRun)
	}
}

func TestRejectDockerfileAndInvalidSettingsInKotoYML(t *testing.T) {
	dir := t.TempDir()
	df := filepath.Join(dir, "firecracker.yml")
	_ = os.WriteFile(df, []byte("build: {name: app, dockerfile: Dockerfile}\n"), 0o600)
	if _, err := LoadKotoYML(df); err == nil {
		t.Fatal("dockerfile accepted")
	}
	bad := filepath.Join(dir, "bad.yml")
	_ = os.WriteFile(bad, []byte("machine-config: {cpu_template: BAD_TEMPLATE, pcie_hotplug_ports: 99}\n"), 0o600)
	if _, err := LoadKotoYML(bad); err == nil || !strings.Contains(err.Error(), "cpu_template") {
		t.Fatalf("want pcie validation, got %v", err)
	}
}

func TestSimpleDockerLikeKotoYMLAndDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "firecracker.yml")
	body := "build: {name: py-sandbox, tag: latest, from: alpine:3.20, format: ext4, size: 512M, packages: [python3]}\n" +
		"machine-config: {vcpu_count: 2, mem_size_mib: 1024, cpu_template: C3}\n" +
		"boot-source: {kernel_image_path: /var/koto/vmlinux, boot_args: \"root=/dev/vda rw init=/sbin/init\"}\n" +
		"networking: {firewall: {mode: allowlist, allow_out: [\"1.1.1.1/32:443\"], allow_in: [\"10.0.0.0/8:8080\"]}}\n"
	_ = os.WriteFile(path, []byte(body), 0o600)
	y, err := LoadKotoYML(path)
	if err != nil {
		t.Fatal(err)
	}
	prof, ok := y.ResolveRunProfile("py-sandbox:latest")
	if !ok || prof.CPUs != 2 || prof.Memory != "1024M" || prof.CPUTemplate != "C3" || prof.Egress != "restricted" {
		t.Fatalf("profile ok=%v %+v", ok, prof)
	}
	for _, extra := range []string{"cpus: 2\n", "memory: 1G\n", "tmpfs: [\"/tmp\"]\n", "volumes: [\"w:/w\"]\n", "ports: [\"8080:80\"]\n", "jailer: true\n", "seccomp: advanced\n"} {
		p := filepath.Join(t.TempDir(), "firecracker.yml")
		_ = os.WriteFile(p, []byte(extra), 0o600)
		if _, err := LoadKotoYML(p); err == nil {
			t.Errorf("extra accepted: %q", extra)
		}
	}
}

func TestKotoYMLJailerFalseIsExplicitOptOut(t *testing.T) {
	path := filepath.Join(t.TempDir(), "firecracker.yml")
	_ = os.WriteFile(path, []byte("jailer: false\n"), 0o600)
	if _, err := LoadKotoYML(path); err == nil {
		t.Fatal("jailer shorthand accepted")
	}
}

func TestPCIePortsExplicitEnablePCIFalseRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "firecracker.yml")
	_ = os.WriteFile(path, []byte("machine-config: {pcie_hotplug_ports: 99}\nboot-source: {kernel_image_path: /var/koto/vmlinux, boot_args: \"pci=off\"}\n"), 0o600)
	if _, err := LoadKotoYML(path); err == nil {
		t.Fatal("pcie ports with pci=off accepted")
	}
}
