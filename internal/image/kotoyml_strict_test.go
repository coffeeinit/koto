package image

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadStrictYML(t *testing.T, body string) (*KotoYML, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "firecracker.yml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return LoadKotoYML(path)
}

func TestStrictUnknownKeys(t *testing.T) {
	cases := []struct{ body, want string }{
		{"build: {name: a, from: scratch}\nbogus_key: 1\n", `unknown key "bogus_key" in top-level`},
		{"services:\n  web:\n    image: alpine\n", `unknown key "services" in top-level`},
		{"command: [\"/app\"]\n", `unknown key "command" in top-level`},
		{"env: {A: \"1\"}\n", `unknown key "env" in top-level`},
		{"user: root\n", `unknown key "user" in top-level`},
		{"ports: [\"8080:80\"]\n", `unknown key "ports" in top-level`},
		{"volumes: [\"data:/data\"]\n", `unknown key "volumes" in top-level`},
		{"tmpfs: [\"/tmp\"]\n", `unknown key "tmpfs" in top-level`},
		{"networks: [back]\n", `unknown key "networks" in top-level`},
		{"cpus: 2\n", `unknown key "cpus" in top-level`},
		{"memory: 512M\n", `unknown key "memory" in top-level`},
		{"vm: {cpus: 2}\n", `unknown key "vm" in top-level`},
		{"boot: {args: quiet}\n", `unknown key "boot" in top-level`},
		{"security: {seccomp: advanced}\n", `unknown key "security" in top-level`},
		{"jailer: true\n", `unknown key "jailer" in top-level`},
		{"machine-config: {vcpu_count: 1, bogus: 1}\n", `unknown key "bogus"`},
		{"build: {name: a, from: scratch, bogus: 1}\n", `unknown key "bogus" in build`},
		{"networking: {mode: deny}\n", `unknown key "mode" in networking`},
		{"networking: {firewall: {mode: deny, bogus: 1}}\n", `unknown key "bogus" in networking.firewall`},
	}
	for _, tc := range cases {
		if _, err := loadStrictYML(t, tc.body); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("body %q: want %q, got %v", tc.body, tc.want, err)
		}
	}
}

func TestFirecrackerBlockParseAndDefaultsInheritance(t *testing.T) {
	y, err := loadStrictYML(t, "build: {name: demo, from: scratch, format: squashfs}\n"+
		"machine-config: {vcpu_count: 4, mem_size_mib: 512, smt: true, mem_backend: {backend_type: SharedMemfd, backend_path: /dev/shm/vm}}\n"+
		"boot-source: {kernel_image_path: /var/koto/vmlinux, boot_args: \"console=ttyS0 panic=1\", initrd_path: /tmp/initrd.img}\n"+
		"cpu-config: {kvm_capabilities: [\"121\"]}\n"+
		"balloon: {amount_mib: 128, stats_polling_interval_s: 5, deflate_on_oom: false, free_page_reporting: true}\n"+
		"memory-hotplug: {total_size_mib: 1024, slot_size_mib: 128, requested_size_mib: 256}\n"+
		"entropy: {rate_limiter: {bandwidth: {size: 1048576, refill_time: 1000}}}\n"+
		"logger: {level: Warning}\nmetrics: {emit_id: true, properties: {service: web}}\n"+
		"mmds-config: {version: V2, ipv4_address: 169.254.169.254, network_interfaces: [eth0], disable_host_get: false, data: {latest: {meta-data: {hostname: web}}}}\n"+
		"vsock: {guest_cid: 42, vsock_id: vsock9}\n"+
		"network-interfaces: [{iface_id: eth0, host_dev_name: tap0, guest_mac: \"06:00:AC:10:00:02\", mtu: 9000, rx_rate_limiter: {bandwidth: {size: 12500000, refill_time: 1000}}}]\n"+
		"networking: {firewall: {mode: deny}}\n")
	if err != nil {
		t.Fatal(err)
	}
	s := y.DefaultRun
	if s.CPUs != 4 || s.Memory != "512M" || !s.SMT || s.Kernel != "/var/koto/vmlinux" || s.Initrd != "/tmp/initrd.img" {
		t.Fatalf("official fold: %+v", s)
	}
	f := s.Firecracker
	if f == nil || f.Logger.Level != "Warning" || f.Balloon.AmountMiB == nil || *f.Balloon.AmountMiB != 128 ||
		f.CPUConfig == nil || f.MMDS == nil || f.Vsock.GuestCID != 42 || f.NetworkInterface.MTU != 9000 ||
		f.Machine.MemBackendType != "SharedMemfd" {
		t.Fatalf("official blocks: %+v", f)
	}
}

func TestNetworkingFirewallCanonicalAndDeprecatedAlias(t *testing.T) {
	y, err := loadStrictYML(t, "build: {name: web, from: scratch}\nnetworking:\n  firewall:\n    mode: allowlist\n    allow_out: [\"pypi.org:443\"]\n    allow_in: []\n")
	if err != nil {
		t.Fatal(err)
	}
	mode, out, _ := y.DefaultRun.Firewall()
	if mode != "allowlist" || len(out) != 1 || out[0] != "pypi.org:443" || len(y.Warnings) != 0 {
		t.Fatalf("canonical firewall mode=%q out=%v warnings=%v", mode, out, y.Warnings)
	}
	if _, err := loadStrictYML(t, "networking:\n  mode: allowlist\n  allow_out: [\"pypi.org:443\"]\n"); err == nil {
		t.Fatal("flat networking alias accepted")
	}
}

func TestNetworksPlumbingVsNetworkingFirewall(t *testing.T) {
	if _, err := loadStrictYML(t, "networks:\n  back:\n    driver: nat\n"); err == nil {
		t.Fatal("networks accepted")
	}
}
