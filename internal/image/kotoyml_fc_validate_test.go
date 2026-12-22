package image

import (
	"strings"
	"testing"
)

// Negative/invalid firecracker: values must fail at load, not be
// silently dropped by overlay/fold logic (mem, hotplug, cid, mtu,
// balloon interval) or by the rate-limiter parser.
func TestLoadKotoYMLFCValidationRejects(t *testing.T) {
	svc := func(body string) string {
		return "koto: 1\nservices:\n  web:\n    image: alpine\n" + body
	}
	cases := []struct{ name, body, want string }{
		{"mem negative", svc("    firecracker:\n      machine-config: {mem_size_mib: -5}\n"), "mem_size_mib"},
		{"mem too small", svc("    firecracker:\n      machine-config: {mem_size_mib: 8}\n"), "mem_size_mib"},
		{"mem too large", svc("    firecracker:\n      machine-config: {mem_size_mib: 2097152}\n"), "mem_size_mib"},
		{"smt odd", svc("    firecracker:\n      machine-config: {vcpu_count: 3, smt: true}\n"), "smt requires"},
		{"huge 2M odd mem", svc("    firecracker:\n      machine-config: {mem_size_mib: 511, huge_pages: 2M}\n"), "even mem_size_mib"},
		{"balloon interval negative", svc("    firecracker:\n      balloon: {amount_mib: 64, stats_polling_interval_s: -1}\n"), "stats_polling_interval_s"},
		{"balloon interval large", svc("    firecracker:\n      balloon: {amount_mib: 64, stats_polling_interval_s: 65536}\n"), "stats_polling_interval_s"},
		{"balloon over mem", svc("    firecracker:\n      machine-config: {mem_size_mib: 256}\n      balloon: {amount_mib: 512}\n"), "exceeds mem_size_mib"},
		{"hotplug total negative", svc("    firecracker:\n      memory-hotplug: {total_size_mib: -1024}\n"), "total_size_mib"},
		{"hotplug slot small", svc("    firecracker:\n      memory-hotplug: {total_size_mib: 1024, slot_size_mib: 64}\n"), "slot_size_mib"},
		{"hotplug block small", svc("    firecracker:\n      memory-hotplug: {total_size_mib: 1024, block_size_mib: 1}\n"), "block_size_mib"},
		{"hotplug block not power of 2", svc("    firecracker:\n      memory-hotplug: {total_size_mib: 1024, block_size_mib: 3}\n"), "power of 2"},
		{"hotplug requested over", svc("    firecracker:\n      memory-hotplug: {total_size_mib: 1024, requested_size_mib: 2048}\n"), "requested_size_mib"},
		{"hotplug alignment", svc("    firecracker:\n      memory-hotplug: {total_size_mib: 1000}\n"), "multiple of slot_size_mib"},
		{"cid negative", svc("    firecracker:\n      vsock: {guest_cid: -3}\n"), "guest_cid"},
		{"cid over u32", svc("    firecracker:\n      vsock: {guest_cid: 4294967296}\n"), "guest_cid"},
		{"mtu negative", svc("    firecracker:\n      network_interface: {mtu: -1}\n"), "mtu"},
		{"mac multicast", svc("    firecracker:\n      network_interface: {guest_mac: \"01:00:5E:00:00:01\"}\n"), "multicast"},
		{"mmds not link local", svc("    firecracker:\n      mmds-config: {version: V2, ipv4_address: 10.0.0.1, network_interfaces: [eth0]}\n"), "link-local"},
		{"mmds version", svc("    firecracker:\n      mmds-config: {version: V3, network_interfaces: [eth0]}\n"), "mmds.version"},
		{"mmds iface undeclared", svc("    firecracker:\n      mmds-config: {version: V2, network_interfaces: [eth9]}\n"), "not a declared interface"},
		{"mmds data scalar", svc("    firecracker:\n      mmds-config: {version: V2, network_interfaces: [eth0], data: hello}\n"), "data must be a mapping"},
		{"rate limiter negative size", svc("    firecracker:\n      entropy:\n        rate_limiter: {bandwidth: {size: -5, refill_time: 1000}}\n"), "size"},
		{"rate limiter zero size", svc("    firecracker:\n      entropy:\n        rate_limiter: {bandwidth: {size: 0, refill_time: 1000}}\n"), "size"},
		{"rate limiter missing refill", svc("    firecracker:\n      entropy:\n        rate_limiter: {bandwidth: {size: 1024}}\n"), "refill_time is required"},
		{"rate limiter negative refill", svc("    firecracker:\n      entropy:\n        rate_limiter: {bandwidth: {size: 1024, refill_time: -1000}}\n"), "refill_time"},
		{"rate limiter negative burst", svc("    firecracker:\n      entropy:\n        rate_limiter: {bandwidth: {size: 1024, refill_time: 1000, one_time_burst: -1}}\n"), "one_time_burst"},
		{"serial ops", svc("    firecracker:\n      serial:\n        rate_limiter: {ops: {size: 10, refill_time: 1000}}\n"), "serial.rate_limiter.ops is not supported"},
		{"drive id reserved", svc("    drives:\n      - drive_id: rootfs\n        path_on_host: /srv/x.img\n"), "reserved"},
		{"drive second root", svc("    drives:\n      - drive_id: data\n        path_on_host: /srv/x.img\n        is_root_device: true\n"), "second root"},
		{"drive two sources", svc("    drives:\n      - drive_id: data\n        volume: data\n        path_on_host: /srv/x.img\n"), "exactly one drive source"},
		{"drive no source", svc("    drives:\n      - drive_id: data\n        mount: /data\n"), "exactly one drive source"},
		{"drive blk size", svc("    drives:\n      - drive_id: data\n        path_on_host: /srv/x.img\n        blk_size: 768\n"), "blk_size"},
		{"drive discard async", svc("    drives:\n      - drive_id: data\n        path_on_host: /srv/x.img\n        discard: true\n        io_engine: Async\n"), "discard requires the Sync"},
		{"drive num queues negative", svc("    drives:\n      - drive_id: data\n        path_on_host: /srv/x.img\n        num_queues: -1\n"), "num_queues"},
		{"pmem id empty", svc("    pmem:\n      - path_on_host: /srv/p.img\n"), "id is required"},
		{"pmem second root", svc("    pmem:\n      - id: pmem0\n        path_on_host: /srv/p.img\n        root_device: true\n"), "second root"},
	}
	for _, tc := range cases {
		if _, err := loadStrictYML(t, tc.body); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: want error containing %q, got %v", tc.name, tc.want, err)
		}
	}
}

func TestLoadKotoYMLFCValidationAcceptsValid(t *testing.T) {
	body := "koto: 1\nservices:\n  web:\n    image: alpine\n    cpus: 2\n    firecracker:\n" +
		"      machine-config: {vcpu_count: 2, mem_size_mib: 512, smt: true, huge_pages: 2M}\n" +
		"      balloon: {amount_mib: 128, stats_polling_interval_s: 1}\n" +
		"      memory-hotplug: {total_size_mib: 1024, slot_size_mib: 128, block_size_mib: 2, requested_size_mib: 512}\n" +
		"      mmds-config: {version: V2, ipv4_address: 169.254.169.254, network_interfaces: [eth0], data: {region: local}}\n" +
		"      vsock: {guest_cid: 3, vsock_id: vsock0}\n" +
		"      serial: {rate_limiter: {size: 1048576, refill_time: 1000, one_time_burst: 0}}\n" +
		"      entropy: {rate_limiter: {bandwidth: {size: 1024, refill_time: 1000}}}\n" +
		"    drives:\n      - drive_id: data\n        path_on_host: /srv/x.img\n        num_queues: 2\n        blk_size: 512\n        discard: true\n" +
		"    pmem:\n      - id: pmem0\n        path_on_host: /srv/p.img\n        read_only: true\n"
	if _, err := loadStrictYML(t, body); err != nil {
		t.Fatalf("valid firecracker.yml rejected: %v", err)
	}
}

// Pmem may point at a declared volume instead of a host path; a
// size: key is not invented (koto never creates drive files).
func TestPmemVolumeAndNoSizeInvention(t *testing.T) {
	svc := func(body string) string {
		return "koto: 1\nservices:\n  web:\n    image: alpine\n" + body
	}
	y, err := loadStrictYML(t, svc("    pmem:\n      - id: pmem0\n        volume: api-pmem\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(y.Services) != 1 || len(y.Services[0].Pmem) != 1 || y.Services[0].Pmem[0].Volume != "api-pmem" {
		t.Fatalf("pmem volume not parsed: %+v", y.Services)
	}
	if _, err := loadStrictYML(t, svc("    drives:\n      - drive_id: d\n        path_on_host: /x.img\n        size: 1G\n")); err == nil {
		t.Fatal("drive size: must be rejected, not auto-create")
	}
	if _, err := loadStrictYML(t, svc("    pmem:\n      - id: pmem0\n        volume: v\n        path_on_host: /x.img\n")); err == nil {
		t.Fatal("pmem with two sources must fail")
	}
}

// Services sharing one image: exact service name wins, so migrate
// never resolves to api's profile (drives/pmem/ip).
func TestResolveRunProfileExactServiceWins(t *testing.T) {
	y := &KotoYML{Services: []YMLService{
		{Name: "api", Image: "app", IP: "10.20.0.12"},
		{Name: "migrate", Image: "app"},
	}}
	prof, ok := y.ResolveRunProfile("migrate")
	if !ok || prof.Name != "migrate" || prof.IP != "" {
		t.Fatalf("migrate profile = %+v ok=%v", prof, ok)
	}
}
