package image

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadStrictYML(t *testing.T, body string) (*KotoYML, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "koto.yml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return LoadKotoYML(path)
}

func TestStrictUnknownKeys(t *testing.T) {
	cases := []struct{ body, want string }{
		{"name: a\nfrom: scratch\nbogus_key: 1\n", `unknown key "bogus_key" in top-level`},
		{"koto: 1\nservices:\n  web:\n    image: alpine\n    bogus: 1\n", `unknown key "bogus" in services.web`},
		{"koto: 1\nservices:\n  web:\n    image: alpine\n    vm:\n      bogus: 1\n", `unknown key "bogus" in services.web.vm`},
		{"koto: 1\ndefaults:\n  bogus: 1\nservices:\n  web:\n    image: alpine\n", `unknown key "bogus" in defaults`},
		{"koto: 1\nimages:\n  app:\n    from: alpine\n    bogus: 1\n", `unknown key "bogus" in images.app`},
		{"koto: 1\nnetworks:\n  back:\n    bogus: 1\n", `unknown key "bogus" in networks.back`},
		{"koto: 1\nkernels:\n  k1:\n    bogus: 1\n", `unknown key "bogus" in kernels.k1`},
		{"koto: 1\nservices:\n  web:\n    image: alpine\n    boot:\n      bogus: 1\n", `unknown key "bogus" in services.web.boot`},
		{"koto: 1\nservices:\n  web:\n    image: alpine\n    balloon:\n      bogus: 1\n", `unknown key "bogus" in services.web.balloon`},
		{"koto: 1\nservices:\n  web:\n    image: alpine\n    metadata:\n      mmds:\n        bogus: 1\n", `unknown key "bogus" in services.web.metadata.mmds`},
		{"koto: 1\nservices:\n  web:\n    image: alpine\n    drives:\n      - id: d0\n        bogus: 1\n", `unknown key "bogus" in services.web.drives[0]`},
		{"koto: 1\nservices:\n  web:\n    image: alpine\n    devices:\n      passthrough:\n        - id: g0\n          bogus: 1\n", `unknown key "bogus" in services.web.devices.passthrough[0]`},
		{"koto: 1\nservices:\n  web:\n    image: alpine\n    firecracker:\n      bogus: 1\n", `unknown key "bogus" in services.web.firecracker`},
		{"koto: 1\nservices:\n  web:\n    image: alpine\n    firecracker:\n      machine_config:\n        bogus: 1\n", `unknown key "bogus" in services.web.firecracker.machine_config`},
		{"koto: 1\nservices:\n  web:\n    image: alpine\n    firecracker:\n      entropy:\n        rate_limiter:\n          bandwidth:\n            bogus: 1\n", `unknown key "bogus" in services.web.firecracker.entropy.rate_limiter.bandwidth`},
		{"koto: 1\nservices:\n  web:\n    image: alpine\n    firecracker:\n      jailer:\n        bogus: 1\n", `unknown key "bogus" in services.web.firecracker.jailer`},
	}
	for _, tc := range cases {
		if _, err := loadStrictYML(t, tc.body); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("body %q: want error containing %q, got %v", tc.body, tc.want, err)
		}
	}
	// x-* extension keys are allowed anywhere.
	if _, err := loadStrictYML(t, "name: a\nfrom: scratch\nx-team: core\nservices:\n  web:\n    image: alpine\n    x-note: hi\n    firecracker:\n      x-custom: 1\n      balloon:\n        amount_mib: 64\n"); err != nil {
		t.Errorf("x-* keys must be allowed: %v", err)
	}
	// Legacy networking keys keep the migration error, not "unknown key".
	if _, err := loadStrictYML(t, "name: a\nfrom: scratch\negress: nat\n"); err == nil ||
		!strings.Contains(err.Error(), "legacy networking fields") ||
		strings.Contains(err.Error(), "unknown key") {
		t.Errorf("legacy egress must give migration error, got %v", err)
	}
}

func TestFirecrackerBlockParseAndDefaultsInheritance(t *testing.T) {
	y, err := loadStrictYML(t, `koto: 1
name: demo
defaults:
  firecracker:
    logger:
      level: Warning
    balloon:
      amount_mib: 64
      stats_polling_interval_s: 5
services:
  web:
    image: alpine:3.20
    memory: 256M
    balloon:
      amount_mib: 32
    boot:
      args: quiet
      initrd: /tmp/initrd.img
    firecracker:
      machine_config:
        vcpu_count: 4
        mem_size_mib: 512
        smt: true
        mem_backend: {backend_type: SharedMemfd, backend_path: /dev/shm/vm}
      boot_source:
        kernel_image_path: /var/lib/koto/vmlinux
        boot_args: console=ttyS0 panic=1
      cpu_config:
        kvm_capabilities: ["121"]
      balloon:
        amount_mib: 128
        deflate_on_oom: false
        free_page_reporting: true
      memory_hotplug:
        total_size_mib: 1024
        slot_size_mib: 128
        requested_size_mib: 256
      entropy:
        enabled: true
        rate_limiter: {bandwidth: {size: 1048576, refill_time: 1000}}
      serial:
        serial_out_path: /tmp/serial.log
      metrics:
        emit_id: true
        properties: {service: web}
      mmds:
        version: V2
        ipv4_address: 169.254.169.254
        network_interfaces: [eth0]
        disable_host_get: false
        data:
          latest:
            meta-data:
              hostname: web
              replicas: 3
      vsock:
        guest_cid: 42
        vsock_id: vsock9
      enclave:
        enabled: true
        config: {debug: true}
      network_interface:
        guest_mac: "06:00:AC:10:00:02"
        mtu: 9000
        rx_rate_limiter: {bandwidth: {size: 12500000, refill_time: 1000}}
      root_drive:
        rate_limiter: {ops: {size: 1000, refill_time: 1000}}
      jailer:
        uid: 12345
        chroot_base_dir: /srv/jailer
        resource_limits: {no_file: 4096, fsize: 2G}
        cgroups: {pids.max: "512"}
      seccomp:
        mode: basic
        filter_path: /tmp/filter.json
`)
	if err != nil {
		t.Fatal(err)
	}
	if len(y.Services) != 1 {
		t.Fatalf("services %+v", y.Services)
	}
	s := y.Services[0]
	// machine_config folds into flat fields and wins over memory:.
	if s.CPUs != 4 || s.Memory != "512M" || !s.SMT {
		t.Errorf("machine fold: cpus=%d memory=%q smt=%v", s.CPUs, s.Memory, s.SMT)
	}
	// firecracker.boot_source wins over legacy boot:; initrd from legacy kept.
	if s.BootArgs != "console=ttyS0 panic=1" || s.Initrd != "/tmp/initrd.img" ||
		s.Kernel != "/var/lib/koto/vmlinux" {
		t.Errorf("boot fold: args=%q initrd=%q kernel=%q", s.BootArgs, s.Initrd, s.Kernel)
	}
	f := s.Firecracker
	if f == nil {
		t.Fatal("Firecracker nil")
	}
	// defaults inherited (logger level, balloon stats), service wins (amount).
	if f.Logger == nil || f.Logger.Level != "Warning" {
		t.Errorf("defaults logger not inherited: %+v", f.Logger)
	}
	if f.Balloon.AmountMiB == nil || *f.Balloon.AmountMiB != 128 ||
		f.Balloon.StatsPollingIntervalS == nil || *f.Balloon.StatsPollingIntervalS != 5 ||
		f.Balloon.DeflateOnOOM == nil || *f.Balloon.DeflateOnOOM {
		t.Errorf("balloon merge: %+v", f.Balloon)
	}
	if s.BalloonTarget != "128M" || s.MemHotplugTotal != "1024M" || !s.EntropyEnabled || !s.EnclaveEnabled {
		t.Errorf("legacy fields: balloon=%q hotplug=%q entropy=%v enclave=%v",
			s.BalloonTarget, s.MemHotplugTotal, s.EntropyEnabled, s.EnclaveEnabled)
	}
	if f.CPUConfig == nil || len(f.CPUConfig.KvmCapabilities) != 1 {
		t.Errorf("cpu_config inline: %+v", f.CPUConfig)
	}
	if f.MMDS == nil || f.MMDS.Data == nil {
		t.Fatal("mmds data nil")
	}
	latest, _ := f.MMDS.Data["latest"].(map[string]any)
	meta, _ := latest["meta-data"].(map[string]any)
	if meta["hostname"] != "web" || meta["replicas"] != 3 {
		t.Errorf("mmds data coercion: %+v", meta)
	}
	if s.MMDSVersion != "V2" || s.MMDSDisableHost {
		t.Errorf("mmds legacy fields: %q disableHost=%v", s.MMDSVersion, s.MMDSDisableHost)
	}
	if f.Vsock.GuestCID != 42 || f.NetworkInterface.MTU != 9000 ||
		f.NetworkInterface.RxRateLimit.Bandwidth.Size != 12500000 ||
		f.RootDrive.RateLimiter.Ops.Size != 1000 {
		t.Errorf("vsock/net/root: %+v %+v %+v", f.Vsock, f.NetworkInterface, f.RootDrive)
	}
	if s.Jailer == nil || !s.Jailer.Enabled || s.Jailer.UID != 12345 ||
		s.Jailer.ChrootDir != "/srv/jailer" || s.Jailer.NoFile != 4096 ||
		s.Jailer.FSizeBytes != 2<<30 || s.Jailer.Cgroups["pids.max"] != "512" {
		t.Errorf("jailer fold: %+v", s.Jailer)
	}
	if s.Seccomp != "basic" || s.SeccompFilter != "/tmp/filter.json" {
		t.Errorf("seccomp fold: %q %q", s.Seccomp, s.SeccompFilter)
	}
	if f.Machine.MemBackendType != "SharedMemfd" || f.Machine.MemBackendPath != "/dev/shm/vm" {
		t.Errorf("mem_backend: %+v", f.Machine)
	}
}

func TestNetworkingFirewallCanonicalAndDeprecatedAlias(t *testing.T) {
	// Canonical: networking.firewall {mode, allow_out, allow_in}.
	y, err := loadStrictYML(t, "koto: 1\nservices:\n  web:\n    image: alpine\n    networking:\n      firewall:\n        mode: allowlist\n        allow_out: [\"pypi.org:443\"]\n        allow_in: []\n")
	if err != nil {
		t.Fatal(err)
	}
	mode, out, _ := y.Services[0].Firewall()
	if mode != "allowlist" || len(out) != 1 || out[0] != "pypi.org:443" {
		t.Errorf("canonical firewall: mode=%q out=%v", mode, out)
	}
	if len(y.Warnings) != 0 {
		t.Errorf("canonical form must not warn: %v", y.Warnings)
	}
	// Deprecated flat alias still parses, with a warning.
	y, err = loadStrictYML(t, "koto: 1\nservices:\n  web:\n    image: alpine\n    networking:\n      mode: allowlist\n      allow_out: [\"pypi.org:443\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	if mode, _, _ := y.Services[0].Firewall(); mode != "allowlist" {
		t.Errorf("deprecated alias mode=%q", mode)
	}
	if len(y.Warnings) != 1 || !strings.Contains(y.Warnings[0], "deprecated") {
		t.Errorf("deprecated alias must warn: %v", y.Warnings)
	}
	// Both forms together, unknown networking key, and unknown
	// firewall subkey are errors.
	for body, want := range map[string]string{
		"koto: 1\nservices:\n  web:\n    image: alpine\n    networking:\n      mode: deny\n      firewall:\n        mode: deny\n": "not both",
		"koto: 1\nservices:\n  web:\n    image: alpine\n    networking:\n      bogus: 1\n":                                        `unknown key "bogus" in services.web.networking`,
		"koto: 1\nservices:\n  web:\n    image: alpine\n    networking:\n      firewall:\n        bogus: 1\n":                     `unknown key "bogus" in services.web.networking.firewall`,
	} {
		if _, err := loadStrictYML(t, body); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("body %q: want %q, got %v", body, want, err)
		}
	}
}

// networks: (plural) is IP plumbing; networking.firewall is the
// policy allowlist. A combined file must keep both straight:
// plumbing (driver/subnet/gateway/isolate_localhost, service
// networks:[name], static ip) and effective firewall policy.
func TestNetworksPlumbingVsNetworkingFirewall(t *testing.T) {
	y, err := loadStrictYML(t, `koto: 1
name: stack
networks:
  back:
    driver: nat
    subnet: 172.30.0.0/24
    gateway: 172.30.0.1
    isolate_localhost: true
    networking:
      firewall:
        mode: deny
services:
  app:
    image: alpine:3.20
    networks: [back]
    ip: 172.30.0.12
    networking:
      firewall:
        mode: allowlist
        allow_out: ["pypi.org:443", "172.30.0.10/32:5432/tcp"]
        allow_in: ["10.0.0.0/8:8080"]
`)
	if err != nil {
		t.Fatal(err)
	}
	if len(y.Warnings) != 0 {
		t.Errorf("canonical form must not warn: %v", y.Warnings)
	}
	if len(y.Networks) != 1 {
		t.Fatalf("networks %+v", y.Networks)
	}
	n := y.Networks[0]
	if n.Name != "back" || n.Driver != "nat" || n.Subnet != "172.30.0.0/24" ||
		n.Gateway != "172.30.0.1" || n.IsolateLocalhost == nil || !*n.IsolateLocalhost {
		t.Errorf("plumbing: %+v", n)
	}
	if n.NetworkingMode != "deny" {
		t.Errorf("network firewall mode %q", n.NetworkingMode)
	}
	if len(y.Services) != 1 {
		t.Fatalf("services %+v", y.Services)
	}
	s := y.Services[0]
	if len(s.Networks) != 1 || s.Networks[0] != "back" || s.IP != "172.30.0.12" {
		t.Errorf("service plumbing: networks=%v ip=%q", s.Networks, s.IP)
	}
	mode, allowOut, allowIn := s.Firewall()
	if mode != "allowlist" || len(allowOut) != 2 || allowOut[0] != "pypi.org:443" ||
		len(allowIn) != 1 || allowIn[0] != "10.0.0.0/8:8080" {
		t.Errorf("effective firewall policy: mode=%q out=%v in=%v", mode, allowOut, allowIn)
	}
	if s.Egress != "restricted" {
		t.Errorf("egress mapping %q", s.Egress)
	}
}
