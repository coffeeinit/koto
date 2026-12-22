package image

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadAndValidateKotoV1Manifest(t *testing.T) {
	dir := t.TempDir()
	ymlPath := filepath.Join(dir, "koto.yml")
	content := `koto: 1
networks:
  sandbox-net:
    driver: nat
    subnet: 172.20.0.0/24
    gateway: 172.20.0.1
    mtu: 1500
volumes:
  workspace:
    size: 2G
    format: ext4
kernels:
  fc-6.1:
    path: /var/lib/koto/kernels/vmlinux-6.1
    arch: x86_64
    default: true
images:
  agent-sandbox-base:
    from: alpine:3.20
    kernel: fc-6.1
    rootfs_format: squashfs
    packages: [busybox, socat, curl, git, ca-certificates, nodejs, tini]
    symlinks:
      /init: /sbin/tini
    labels:
      template.name: base
  py-sandbox:
    from: agent-sandbox-base:latest
    kernel: fc-6.1
    rootfs_format: squashfs
    packages: [python3, py3-pip, python3-dev, gcc, musl-dev]
    run:
      - "pip install --break-system-packages poetry"
    labels:
      template.name: python
      template.displayName: "Python 3.12"
      template.tools: "python3,pip,poetry,sh"
services:
  py-sandbox:
    image: py-sandbox:latest
    kernel: fc-6.1
    networks:
      - sandbox-net
    volumes:
      - workspace:/workspace
    vm:
      cpus: 2
      memory: 1G
      smt: true
      cpu_template: C3
      huge_pages: 2M
      track_dirty_pages: true
      pcie_hotplug_ports: 4
    boot:
      init: /init
      args: quiet
    enclave:
      enabled: false
    metadata:
      mmds:
        version: V2
        disable_host_get: true
    drives:
      - id: scratch
        volume: workspace
        mount: /workspace
        io_engine: Async
        cache_type: Writeback
        image_format: Raw
        num_queues: 2
        discard: true
    pmem:
      - id: pmem0
        path: /tmp/pmem0.img
        read_only: true
    devices:
      passthrough:
        - id: accel0
          type: vfio-pci
          pci_address: 0000:03:00.0
          msi_vectors: 2
`
	if err := os.WriteFile(ymlPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	y, err := LoadKotoYML(ymlPath)
	if err != nil {
		t.Fatalf("LoadKotoYML failed: %v", err)
	}
	if y.Koto != 1 {
		t.Fatalf("expected koto=1, got %d", y.Koto)
	}
	if len(y.Networks) != 1 || y.Networks[0].Driver != "nat" {
		t.Fatalf("unexpected networks: %+v", y.Networks)
	}
	if len(y.Images) != 2 {
		t.Fatalf("expected 2 images, got %d", len(y.Images))
	}
	if len(y.Services) != 1 {
		t.Fatalf("expected 1 service, got %d", len(y.Services))
	}
	s := y.Services[0]
	if s.CPUTemplate != "C3" || s.PCIeHotplugPorts != 4 || s.HugePages != "2M" || !s.TrackDirtyPages {
		t.Fatalf("unexpected service vm settings: %+v", s)
	}
	if s.MMDSVersion != "V2" || !s.MMDSDisableHost {
		t.Fatalf("unexpected mmds settings: %+v", s)
	}
	if len(s.Drives) != 1 || s.Drives[0].IOEngine != "Async" || s.Drives[0].ImageFormat != "Raw" {
		t.Fatalf("unexpected drives: %+v", s.Drives)
	}
	if len(s.Pmem) != 1 || len(s.Passthrough) != 1 {
		t.Fatalf("expected 1 pmem and 1 passthrough, got %d / %d", len(s.Pmem), len(s.Passthrough))
	}
}

func TestRejectDockerfileAndInvalidSettingsInKotoYML(t *testing.T) {
	dir := t.TempDir()
	dfYML := filepath.Join(dir, "df.yml")
	if err := os.WriteFile(dfYML, []byte("koto: 1\nimages:\n  app:\n    dockerfile: Dockerfile\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKotoYML(dfYML); err == nil || !strings.Contains(err.Error(), "YAML recipes only") {
		t.Fatalf("expected rejection of dockerfile directive, got %v", err)
	}

	badPath := filepath.Join(dir, "bad.yml")
	bad := `koto: 1
services:
  broken:
    image: py-sandbox:latest
    vm:
      cpu_template: BAD_TEMPLATE
      pcie_hotplug_ports: 99
`
	if err := os.WriteFile(badPath, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKotoYML(badPath); err == nil || !strings.Contains(err.Error(), "pcie_hotplug_ports") {
		t.Fatalf("expected validation error for cpu_template and pcie_hotplug_ports, got %v", err)
	}
}

func TestSimpleDockerLikeKotoYMLAndDefaults(t *testing.T) {
	dir := t.TempDir()
	simplePath := filepath.Join(dir, "simple-koto.yml")
	simpleYML := `name: py-sandbox
tag: latest
from: alpine:3.20
format: ext4
size: 512M
packages: [python3, py3-pip]
run:
  - "pip install --break-system-packages poetry"
workdir: /workspace
cpus: 2
memory: 1G
cpu_template: C3
tmpfs:
  - "/tmp:size=128M,mode=1777"
volumes:
  - "workspace:/workspace"
ports:
  - "127.0.0.1:8080:8080/tcp"
network: sandbox-net
networking:
  mode: allowlist
  allow_out: ["1.1.1.1/32:443"]
  allow_in: ["10.0.0.0/8:8080"]
isolate_localhost: true
jailer: true
seccomp: advanced
`
	if err := os.WriteFile(simplePath, []byte(simpleYML), 0o600); err != nil {
		t.Fatal(err)
	}
	y, err := LoadKotoYML(simplePath)
	if err != nil {
		t.Fatalf("LoadKotoYML simple mode failed: %v", err)
	}
	if len(y.Images) != 1 || y.Images[0].Name != "py-sandbox:latest" || y.Images[0].RootfsFormat != "ext4" || y.Images[0].Size != "512M" {
		t.Fatalf("unexpected simple image parsed: %+v", y.Images)
	}
	prof, ok := y.ResolveRunProfile("py-sandbox:latest")
	if !ok {
		t.Fatalf("expected ResolveRunProfile to hydrate top-level VM/network/security settings")
	}
	if prof.CPUs != 2 || prof.Memory != "1G" || prof.CPUTemplate != "C3" || prof.Seccomp != "advanced" || prof.Jailer == nil || !prof.Jailer.Enabled {
		t.Fatalf("unexpected simple runtime profile: %+v", prof)
	}
	if prof.Egress != "restricted" || len(prof.EgressAllow) != 1 || len(prof.Tmpfs) != 1 {
		t.Fatalf("unexpected simple network/tmpfs profile: %+v", prof)
	}

	fullPath := filepath.Join(dir, "full-defaults.yml")
	fullYML := `koto: 1
cpu_templates:
  custom-x86:
    kvm_capabilities: ["CAP_IRQCHIP"]
defaults:
  cpus: 2
  memory: 512M
  cpu_template: custom-x86
  seccomp: basic
  jailer: true
  networking:
    mode: deny
networks:
  isolated-net:
    driver: isolated
    subnet: 172.24.0.0/24
    isolate_localhost: true
    networking:
      mode: allowlist
      allow_out: ["1.1.1.1/32:443/tcp"]
      allow_in: ["10.1.0.0/16:8080"]
volumes:
  assets:
    format: squashfs
    seed: ./seed
    label: ASSETS
services:
  worker:
    image: py-sandbox:latest
    networks: [isolated-net]
`
	if err := os.WriteFile(fullPath, []byte(fullYML), 0o600); err != nil {
		t.Fatal(err)
	}
	yf, err := LoadKotoYML(fullPath)
	if err != nil {
		t.Fatalf("LoadKotoYML full defaults failed: %v", err)
	}
	if len(yf.Networks) != 1 || yf.Networks[0].Outbound != "restricted" || yf.Networks[0].NetworkingMode != "allowlist" {
		t.Fatalf("unexpected full network isolation fields: %+v", yf.Networks)
	}
	if len(yf.Volumes) != 1 || yf.Volumes[0].Format != "squashfs" || yf.Volumes[0].Label != "ASSETS" {
		t.Fatalf("unexpected squashfs volume fields: %+v", yf.Volumes)
	}
	ws := yf.Services[0]
	if ws.CPUs != 2 || ws.Memory != "512M" || ws.CPUTemplate != "custom-x86" || ws.Seccomp != "basic" || ws.Jailer == nil || !ws.Jailer.Enabled || ws.Egress != "none" {
		t.Fatalf("defaults inheritance failed: %+v", ws)
	}
}

// jailer: false (top-level, service, or defaults) is an explicit opt-out
// of the new-VM jailer default: it must parse to a non-nil disabled
// YMLJailer, not to "unspecified".
func TestKotoYMLJailerFalseIsExplicitOptOut(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"simple.yml":  "name: x\nfrom: alpine:3.20\njailer: false\n",
		"full.yml":    "koto: 1\ndefaults:\n  jailer: false\nservices:\n  worker:\n    image: alpine:3.20\n",
		"service.yml": "koto: 1\nservices:\n  worker:\n    image: alpine:3.20\n    jailer: false\n",
	}
	for file, content := range cases {
		p := filepath.Join(dir, file)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		y, err := LoadKotoYML(p)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		var prof YMLService
		if len(y.Services) > 0 {
			prof = y.Services[0]
		} else {
			var ok bool
			prof, ok = y.ResolveRunProfile("")
			if !ok {
				t.Fatalf("%s: no run profile", file)
			}
		}
		if prof.Jailer == nil || prof.Jailer.Enabled {
			t.Fatalf("%s: jailer: false must parse as explicit opt-out, got %+v", file, prof.Jailer)
		}
	}
}

func TestPCIePortsExplicitEnablePCIFalseRejected(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "pci.yml")
	bad := "koto: 1\nservices:\n  db:\n    image: db:latest\n    vm: {pcie_hotplug_ports: 4}\n    firecracker: {enable_pci: false}\n"
	if err := os.WriteFile(p, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKotoYML(p); err == nil || !strings.Contains(err.Error(), "requires --enable-pci") {
		t.Fatalf("expected plain enable_pci error, got %v", err)
	}
	// Ports without enable_pci is fine: supervisor auto-enables.
	ok := "koto: 1\nservices:\n  db:\n    image: db:latest\n    vm: {pcie_hotplug_ports: 4}\n"
	if err := os.WriteFile(p, []byte(ok), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKotoYML(p); err != nil {
		t.Fatalf("ports alone must load (auto --enable-pci): %v", err)
	}
}
