package image

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// CONFIG slice: cpu-config string path, incompatibility matrix,
// silent-drop fields, ranges/enums, metrics properties, balloon
// amount_mib, gdb_socket_path, enclave placement.
func TestCPUConfigStringPath(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "cpu.json")
	if err := os.WriteFile(cfgPath, []byte(`{"kvm_capabilities":["121"],"msr_modifiers":[{"addr":"0x10","bitmap":"0b1"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	yml := filepath.Join(dir, "firecracker.yml")
	body := "build: {name: app, from: scratch}\nmachine-config: {vcpu_count: 2, mem_size_mib: 512}\ncpu-config: cpu.json\n"
	if err := os.WriteFile(yml, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	y, err := LoadKotoYML(yml)
	if err != nil {
		t.Fatal(err)
	}
	f := y.DefaultRun.Firecracker
	if f == nil || f.CPUConfig == nil || len(f.CPUConfig.KvmCapabilities) != 1 ||
		len(f.CPUConfig.MsrModifiers) != 1 {
		t.Fatalf("cpu-config path not resolved: %+v", f)
	}
	// Unreadable path is a load error naming the path.
	if err := os.WriteFile(yml, []byte("build: {name: app, from: scratch}\ncpu-config: missing.json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKotoYML(yml); err == nil || !strings.Contains(err.Error(), "cannot read") ||
		!strings.Contains(err.Error(), "missing.json") {
		t.Fatalf("unreadable cpu-config: want cannot-read error, got %v", err)
	}
	// Invalid JSON / unknown field is a load error, not a silent drop.
	if err := os.WriteFile(cfgPath, []byte(`{"bogus_field": 1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(yml, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKotoYML(yml); err == nil || !strings.Contains(err.Error(), "cpu-config") {
		t.Fatalf("invalid cpu-config JSON: want error, got %v", err)
	}
	// Absolute path works too.
	if err := os.WriteFile(cfgPath, []byte(`{"kvm_capabilities":["121"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(yml, []byte("build: {name: app, from: scratch}\ncpu-config: "+cfgPath+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKotoYML(yml); err != nil {
		t.Fatalf("absolute cpu-config path: %v", err)
	}
}

func TestKotoYMLConfigSliceRejects(t *testing.T) {
	svc := func(body string) string {
		return "build: {name: web, from: scratch}\nmachine-config: {vcpu_count: 2, mem_size_mib: 512}\n" + body
	}
	cases := []struct{ name, body, want string }{
		{"enclave+balloon", svc("enclave: {direct_mode: true}\nballoon: {amount_mib: 64}\n"), "enclave is not compatible with balloon"},
		{"enclave+pmem", svc("enclave: {direct_mode: true}\npmem: [{id: p, path_on_host: /p.img}]\n"), "enclave is not compatible with pmem"},
		{"enclave+hotplug", svc("enclave: {direct_mode: true}\nmemory-hotplug: {total_size_mib: 1024}\n"), "enclave is not compatible with memory-hotplug"},
		{"enclave+passthrough", svc("enclave: {direct_mode: true}\ndevice-passthrough: [{id: g, sbdf: \"0000:01:00.0\"}]\n"), "enclave is not compatible with device-passthrough"},
		{"enclave+huge_pages", "build: {name: web, from: scratch}\nmachine-config: {vcpu_count: 2, mem_size_mib: 512, huge_pages: 2M}\nenclave: {direct_mode: true}\n", "enclave is not compatible with huge_pages"},
		{"enclave+track_dirty", "build: {name: web, from: scratch}\nmachine-config: {vcpu_count: 2, mem_size_mib: 512, track_dirty_pages: true}\nenclave: {direct_mode: true}\n", "enclave is not compatible with track_dirty_pages"},
		{"enclave+cpu_template", "build: {name: web, from: scratch}\nmachine-config: {vcpu_count: 2, mem_size_mib: 512, cpu_template: T2}\nenclave: {direct_mode: true}\n", "enclave is not compatible with cpu_template"},
		{"enclave+socket drive", svc("enclave: {direct_mode: true}\ndrives: [{drive_id: d, socket: /run/vu.sock}]\n"), "enclave is not compatible with vhost-user"},
		{"enclave confidential+entropy", svc("enclave: {cpu_ids: [0, 1]}\nentropy: {rate_limiter: {bandwidth: {size: 1024, refill_time: 1000}}}\n"), "confidential mode is not compatible with entropy"},
		{"passthrough+balloon", svc("device-passthrough: [{id: g, sbdf: \"0000:01:00.0\"}]\nballoon: {amount_mib: 64}\n"), "device-passthrough is not compatible with balloon"},
		{"passthrough+pmem", svc("device-passthrough: [{id: g, sbdf: \"0000:01:00.0\"}]\npmem: [{id: p, path_on_host: /p.img}]\n"), "device-passthrough is not compatible with pmem"},
		{"passthrough+hotplug", svc("device-passthrough: [{id: g, sbdf: \"0000:01:00.0\"}]\nmemory-hotplug: {total_size_mib: 1024}\n"), "device-passthrough is not compatible with memory-hotplug"},
		{"dmb without enclave", svc("vsock: {guest_cid: 3, dmb_size_mib: 16}\n"), "cannot be set without enclave"},
		{"dmb direct mode", svc("enclave: {direct_mode: true}\nvsock: {guest_cid: 3, dmb_size_mib: 16}\n"), "cannot be set in enclave direct_mode"},
		{"socket drive io_engine", svc("drives: [{drive_id: d, socket: /run/vu.sock, io_engine: Sync}]\n"), "io_engine is not supported on a vhost-user"},
		{"socket drive rate_limiter", svc("drives: [{drive_id: d, socket: /run/vu.sock, rate_limiter: {bandwidth: {size: 1024, refill_time: 1000}}}]\n"), "rate_limiter is not supported on a vhost-user"},
		{"socket drive num_queues", svc("drives: [{drive_id: d, socket: /run/vu.sock, num_queues: 1}]\n"), "num_queues is not supported on a vhost-user"},
		{"socket drive blk_size", svc("drives: [{drive_id: d, socket: /run/vu.sock, blk_size: 512}]\n"), "blk_size is not supported on a vhost-user"},
		{"socket drive image_format", svc("drives: [{drive_id: d, socket: /run/vu.sock, image_format: Raw}]\n"), "image_format is not supported on a vhost-user"},
		{"socket drive dmb", svc("drives: [{drive_id: d, socket: /run/vu.sock, dmb_size_mib: 16}]\n"), "dmb_size_mib is not supported on a vhost-user"},
		{"passthrough alias type", svc("device-passthrough: [{id: g, sbdf: \"0000:01:00.0\", type: vfio-pci}]\n"), "type is not a Firecracker device-passthrough field"},
		{"passthrough alias host_device", svc("device-passthrough: [{id: g, sbdf: \"0000:01:00.0\", host_device: /dev/vfio/0}]\n"), "host_device is not a Firecracker device-passthrough field"},
		{"passthrough alias iommu_group", svc("device-passthrough: [{id: g, sbdf: \"0000:01:00.0\", iommu_group: \"12\"}]\n"), "iommu_group is not a Firecracker device-passthrough field"},
		{"passthrough alias msi_vectors", svc("device-passthrough: [{id: g, sbdf: \"0000:01:00.0\", msi_vectors: 4}]\n"), "msi_vectors is not a Firecracker device-passthrough field"},
		{"passthrough alias bar_size_mib", svc("device-passthrough: [{id: g, sbdf: \"0000:01:00.0\", bar_size_mib: 256}]\n"), "bar_size_mib is not a Firecracker device-passthrough field"},
		{"entropy disabled with limiter", svc("entropy: {enabled: false, rate_limiter: {bandwidth: {size: 1024, refill_time: 1000}}}\n"), "enabled is false; the limiter would never apply"},
		{"gdb_socket_path", "build: {name: web, from: scratch}\nmachine-config: {vcpu_count: 2, mem_size_mib: 512, gdb_socket_path: /run/gdb.sock}\n", "gdb_socket_path is not supported"},
		{"pcie ports over", "build: {name: web, from: scratch}\nmachine-config: {vcpu_count: 2, mem_size_mib: 512, pcie_hotplug_ports: 32}\n", "pcie_hotplug_ports 32 must be 0..31"},
		{"pcie ports negative", "build: {name: web, from: scratch}\nmachine-config: {vcpu_count: 2, mem_size_mib: 512, pcie_hotplug_ports: -1}\n", "pcie_hotplug_ports -1 must be 0..31"},
		{"cpu_template bogus", "build: {name: web, from: scratch}\nmachine-config: {vcpu_count: 2, mem_size_mib: 512, cpu_template: T3}\n", "cpu_template \"T3\""},
		{"huge Transparent odd mem", "build: {name: web, from: scratch}\nmachine-config: {vcpu_count: 2, mem_size_mib: 511, huge_pages: Transparent}\n", "huge_pages Transparent requires even mem_size_mib"},
		{"balloon amount missing", svc("balloon: {deflate_on_oom: true}\n"), "balloon.amount_mib is required"},
		{"balloon empty", svc("balloon: {}\n"), "balloon.amount_mib is required"},
		{"cpu_template plus cpu-config", "build: {name: web, from: scratch}\nmachine-config: {vcpu_count: 2, mem_size_mib: 512, cpu_template: T2}\ncpu-config: {kvm_capabilities: [\"121\"]}\n", "cpu_template \"T2\" and cpu-config"},
		{"metrics property non-string", svc("metrics: {metrics_path: /m.json, properties: {app: {nested: x}}}\n"), "metrics.properties.app must be a string"},
		{"metrics property list", svc("metrics: {metrics_path: /m.json, properties: {app: [a, b]}}\n"), "metrics.properties.app must be a string"},
		{"enclave cpu_ids count", svc("enclave: {cpu_ids: [0]}\n"), "cpu_ids count 1 must equal vcpu_count 2"},
		{"enclave numa vcpu sum", svc("enclave: {numa_nodes: [{parent_numa: 0, vcpu_count: 1, mem_size_mib: 512}]}\n"), "numa_nodes vcpu_count total 1 must equal vcpu_count 2"},
		{"enclave numa mem sum", svc("enclave: {numa_nodes: [{parent_numa: 0, vcpu_count: 2, mem_size_mib: 256}]}\n"), "numa_nodes mem_size_mib total 256 must equal mem_size_mib 512"},
		{"enclave config unknown key", svc("enclave: {config: {direct_mode: true, bogus_key: true}}\n"), "unknown key \"bogus_key\" in top-level.firecracker.enclave.config"},
		{"passthrough pci off", "build: {name: web, from: scratch}\nboot-source: {kernel_image_path: /var/koto/vmlinux, boot_args: \"pci=off\"}\ndevice-passthrough: [{id: g, sbdf: \"0000:01:00.0\"}]\n", "device-passthrough requires PCI"},
	}
	for _, tc := range cases {
		if _, err := LoadKotoYML(writeYML(t, "firecracker.yml", tc.body)); err == nil ||
			!strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: want error containing %q, got %v", tc.name, tc.want, err)
		}
	}
}

func TestKotoYMLConfigSliceAccepts(t *testing.T) {
	cases := []struct{ name, body string }{
		{"enclave direct+entropy", "build: {name: web, from: scratch}\nmachine-config: {vcpu_count: 2, mem_size_mib: 512}\nenclave: {direct_mode: true, cpu_ids: [0, 1]}\nentropy: {rate_limiter: {bandwidth: {size: 1024, refill_time: 1000}}}\n"},
		{"enclave confidential+dmb", "build: {name: web, from: scratch}\nmachine-config: {vcpu_count: 2, mem_size_mib: 512}\nenclave: {cpu_ids: [0, 1], numa_nodes: [{parent_numa: 0, vcpu_count: 2, mem_size_mib: 512}]}\nvsock: {guest_cid: 3, dmb_size_mib: 16}\n"},
		{"socket drive cache_type", "build: {name: web, from: scratch}\ndrives: [{drive_id: d, socket: /run/vu.sock, cache_type: Writeback, is_root_device: false}]\n"},
		{"cpu_template V1N1 union", "build: {name: web, from: scratch}\nmachine-config: {vcpu_count: 2, mem_size_mib: 512, cpu_template: V1N1}\n"},
		{"cpu_template T2CL union", "build: {name: web, from: scratch}\nmachine-config: {vcpu_count: 2, mem_size_mib: 512, cpu_template: T2CL}\n"},
		{"balloon amount zero", "build: {name: web, from: scratch}\nmachine-config: {vcpu_count: 2, mem_size_mib: 512}\nballoon: {amount_mib: 0}\n"},
		{"metrics properties strings", "build: {name: web, from: scratch}\nmetrics: {metrics_path: /m.json, properties: {app: web, env: prod}}\n"},
		{"pcie ports 31", "build: {name: web, from: scratch}\nmachine-config: {vcpu_count: 2, mem_size_mib: 512, pcie_hotplug_ports: 31}\n"},
	}
	for _, tc := range cases {
		if _, err := LoadKotoYML(writeYML(t, "firecracker.yml", tc.body)); err != nil {
			t.Errorf("%s: valid yml rejected: %v", tc.name, err)
		}
	}
}
