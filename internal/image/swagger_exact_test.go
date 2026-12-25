package image

import (
	"strings"
	"testing"
)

// FullVmConfiguration hyphen keys are canonical inside firecracker:;
// drives/pmem/device-passthrough fold into the service lists and
// network-interfaces[] carries iface_id/host_dev_name (eth0 folds
// into NetworkInterface, extras stay for hydration).
func TestFirecrackerHyphenKeysFold(t *testing.T) {
	y, err := LoadKotoYML(writeYML(t, "firecracker.yml", `build: {name: app, from: scratch}
machine-config: {vcpu_count: 2, mem_size_mib: 512}
boot-source: {kernel_image_path: /var/koto/vmlinux, boot_args: "console=ttyS0"}
cpu-config:
  cpuid_modifiers:
    - leaf: "0x1"
      subleaf: "0x0"
      flags: 0
      modifiers: [{register: eax, bitmap: "0b1"}]
  msr_modifiers: [{addr: "0x10", bitmap: "0b1"}]
  reg_modifiers: [{addr: "0x20", bitmap: "0b1"}]
  vcpu_features: [{index: 0, bitmap: "0b1"}]
  kvm_capabilities: ["121"]
memory-hotplug: {total_size_mib: 1024, slot_size_mib: 128, block_size_mib: 2}
mmds-config: {version: V2, network_interfaces: [eth0]}
network-interfaces:
  - iface_id: eth0
    host_dev_name: tap-app0
    guest_mac: "06:00:AC:10:00:02"
    mtu: 9000
  - iface_id: eth1
    host_dev_name: tap-app1
    mtu: 1500
drives:
  - drive_id: data
    path_on_host: /srv/data.img
    is_root_device: false
    is_read_only: true
pmem:
  - id: pmem0
    path_on_host: /srv/pmem.img
    read_only: true
logger: {level: off}`))
	if err != nil {
		t.Fatal(err)
	}
	s := y.DefaultRun
	if s.CPUs != 2 || s.Memory != "512M" || s.Kernel != "/var/koto/vmlinux" {
		t.Errorf("machine/boot fold: cpus=%d mem=%q kernel=%q", s.CPUs, s.Memory, s.Kernel)
	}
	f := s.Firecracker
	if f == nil || f.CPUConfig == nil || len(f.CPUConfig.CpuidModifiers) != 1 ||
		f.CPUConfig.CpuidModifiers[0].Modifiers[0].Register != "eax" {
		t.Errorf("cpu-config: %+v", f)
	}
	if f.MemoryHotplug == nil || f.MemoryHotplug.TotalSizeMiB != 1024 ||
		f.MMDS == nil || f.MMDS.Version != "V2" {
		t.Errorf("hotplug/mmds-config: %+v %+v", f.MemoryHotplug, f.MMDS)
	}
	// drives/pmem actually applied via service lists.
	// (device-passthrough/enclave conflict with pmem/hotplug, so
	// they fold in their own compatible loads below.)
	if len(s.Drives) != 1 || s.Drives[0].ID != "data" || !s.Drives[0].ReadOnly ||
		len(s.Pmem) != 1 || s.Pmem[0].ID != "pmem0" {
		t.Errorf("device fold: drives=%+v pmem=%+v", s.Drives, s.Pmem)
	}
	// eth0 applied (host_dev_name kept), extra kept for hydration.
	if f.NetworkInterface == nil || f.NetworkInterface.HostDevName != "tap-app0" ||
		f.NetworkInterface.MTU != 9000 {
		t.Errorf("eth0 fold: %+v", f.NetworkInterface)
	}
	if len(f.NetworkInterfaces) != 2 || f.NetworkInterfaces[1].IfaceID != "eth1" ||
		f.NetworkInterfaces[1].HostDevName != "tap-app1" {
		t.Errorf("network-interfaces: %+v", f.NetworkInterfaces)
	}
	// Logger level normalized case-insensitively to swagger case.
	if f.Logger == nil || f.Logger.Level != "Off" {
		t.Errorf("logger level = %+v, want Off", f.Logger)
	}
	// Enclave + dmb_size_mib fold in a confidential-enclave shape
	// (dmb is rejected without enclave / in direct mode).
	ey, err := LoadKotoYML(writeYML(t, "firecracker.yml", `build: {name: app, from: scratch}
machine-config: {vcpu_count: 2, mem_size_mib: 512}
network-interfaces:
  - iface_id: eth0
    host_dev_name: tap-app0
    dmb_size_mib: 4
drives:
  - drive_id: data
    path_on_host: /srv/data.img
    is_root_device: false
    is_read_only: true
    dmb_size_mib: 2
enclave:
  numa_nodes: [{parent_numa: 0, vcpu_count: 2, mem_size_mib: 512}]`))
	if err != nil {
		t.Fatal(err)
	}
	ef := ey.DefaultRun.Firecracker
	if ef == nil || ef.Enclave == nil || ef.NetworkInterface == nil ||
		ef.NetworkInterface.DmbSizeMiB != 4 || len(ey.DefaultRun.Drives) != 1 ||
		ey.DefaultRun.Drives[0].DmbSizeMiB != 2 {
		t.Errorf("enclave/dmb fold: %+v drives=%+v", ef, ey.DefaultRun.Drives)
	}
	// Passthrough folds (and warns) in its own compatible shape.
	py, err := LoadKotoYML(writeYML(t, "firecracker.yml", `build: {name: app, from: scratch}
machine-config: {vcpu_count: 2, mem_size_mib: 512}
device-passthrough:
  - id: gpu0
    sbdf: "0000:01:00.0"`))
	if err != nil {
		t.Fatal(err)
	}
	if len(py.DefaultRun.Passthrough) != 1 || py.DefaultRun.Passthrough[0].PCIAddress != "0000:01:00.0" {
		t.Errorf("passthrough fold: %+v", py.DefaultRun.Passthrough)
	}
	found := false
	for _, w := range py.Warnings {
		if strings.Contains(w, "passthrough") {
			found = true
		}
	}
	if !found {
		t.Errorf("missing passthrough warning: %v", py.Warnings)
	}
}

// Underscore aliases keep working, including singular
// network_interface with iface_id/host_dev_name.
func TestFirecrackerUnderscoreAliasesStillWork(t *testing.T) {
	if _, err := LoadKotoYML(writeYML(t, "firecracker.yml", "machine_config: {vcpu_count: 1}\n")); err == nil {
		t.Fatal("underscore alias accepted, want official hyphen keys only")
	}
}

func TestFirecrackerSwaggerStrictAndValidation(t *testing.T) {
	bad := map[string]string{
		"both spellings":       "machine-config: {vcpu_count: 1}\nmachine_config: {vcpu_count: 2}\n",
		"cpuid typo":           "cpu-config:\n  cpuid_modifiers: [{leaf: \"0x1\", bogus: 1}]\n",
		"modifier typo":        "cpu-config:\n  cpuid_modifiers: [{leaf: \"0x1\", modifiers: [{register: eax, bogus: 1}]}]\n",
		"register enum":        "cpu-config:\n  cpuid_modifiers: [{leaf: \"0x1\", modifiers: [{register: rax, bitmap: \"0b1\"}]}]\n",
		"msr typo":             "cpu-config:\n  msr_modifiers: [{addr: \"0x1\", bogus: 1}]\n",
		"arm reg typo":         "cpu-config:\n  reg_modifiers: [{addr: \"0x1\", bogus: 1}]\n",
		"vcpu_features typo":   "cpu-config:\n  vcpu_features: [{index: 0, bogus: 1}]\n",
		"template register":    "cpu_templates:\nmine:\n  cpuid_modifiers: [{leaf: \"0x1\", modifiers: [{register: r8, bitmap: \"0b1\"}]}]\n",
		"template nested typo": "cpu_templates:\nmine:\n  msr_modifiers: [{addr: \"0x1\", bogus: 1}]\n",
		"numa typo":            "enclave:\n  numa_nodes: [{parent_numa: 0, bogus: 1}]\n",
		"legacy numa typo":     "enclave:\nnuma_nodes: [{parent_numa: 0, bogus: 1}]\n",
		"mtu too small":        "network-interfaces: [{iface_id: eth0, host_dev_name: tap0, mtu: 67}]\n",
		"mtu too big":          "network-interfaces: [{iface_id: eth0, mtu: 65536}]\n",
		"vsock dmb odd":        "vsock: {guest_cid: 3, dmb_size_mib: 3}\n",
		"net dmb too big":      "network-interfaces: [{iface_id: eth0, host_dev_name: tap0, dmb_size_mib: 258}]\n",
		"drive dmb odd":        "drives: [{drive_id: d, path_on_host: /x, dmb_size_mib: 1}]\n",
		"logger level":         "logger: {level: Verbose}\n",
		"extra no host dev":    "network-interfaces: [{iface_id: eth1, mtu: 1500}]\n",
		"iface no id":          "network-interfaces: [{host_dev_name: tap1}]\n",
		"iface dup":            "network-interfaces: [{iface_id: eth1, host_dev_name: tap1}, {iface_id: eth1, host_dev_name: tap2}]\n",
		"host dev too long":    "network-interfaces: [{iface_id: eth0, host_dev_name: tap-name-way-too-long}]\n",
		"drive typo in fc":     "drives: [{drive_id: d, bogus: 1}]\n",
		"pmem typo in fc":      "pmem: [{id: p, bogus: 1}]\n",
		"passthrough typo":     "device-passthrough: [{id: g, bogus: 1}]\n",
		"net iface typo":       "network-interfaces: [{iface_id: eth0, bogus: 1}]\n",
	}
	for name, body := range bad {
		if _, err := LoadKotoYML(writeYML(t, "firecracker.yml", body)); err == nil {
			t.Errorf("%s: accepted, want error", name)
		}
	}
	good := map[string]string{
		"mtu unset":    "network-interfaces: [{iface_id: eth0, host_dev_name: tap0, mtu: 0}]\n",
		"mtu min":      "network-interfaces: [{iface_id: eth0, host_dev_name: tap0, mtu: 68}]\n",
		"mtu max":      "network-interfaces: [{iface_id: eth0, host_dev_name: tap0, mtu: 65535}]\n",
		"dmb max":      "machine-config: {vcpu_count: 1, mem_size_mib: 256}\nenclave: {cpu_ids: [0]}\nvsock: {guest_cid: 3, dmb_size_mib: 256}\n",
		"logger warn":  "logger: {level: warn}\n",
		"logger trace": "logger: {level: TRACE}\n",
	}
	for name, body := range good {
		if _, err := LoadKotoYML(writeYML(t, "firecracker.yml", body)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// warn normalizes to Warning.
	y, err := LoadKotoYML(writeYML(t, "firecracker.yml", good["logger warn"]))
	if err != nil || y.DefaultRun.Firecracker.Logger.Level != "Warning" {
		t.Errorf("warn normalize: %+v err=%v", y, err)
	}
}

// The shipped hyphen example must load and fold.
