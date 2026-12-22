package vm

import (
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/util"
)

func validBootRecord() *KotoVM {
	return &KotoVM{
		Name: "web", CPUs: 2, MemoryMiB: 512, Network: "default",
		MAC: "AA:FC:00:00:00:01",
		Mounts: []VMMount{
			{DriveID: "data", Volume: "data", Dest: "/data"},
			{Volume: "api-data", Dest: "/api"},
		},
		Pmem:        []VMPmemConfig{{ID: "pmem0", PathOnHost: "/srv/pmem.img", ReadOnly: true}},
		Passthrough: []VMPassthroughConfig{{ID: "gpu0", PCIAddress: "0000:01:00.0"}},
		ExtraInterfaces: []VMInterface{
			{ID: "eth1", HostDev: "tap1", MAC: "AA:FC:00:00:00:02", MTU: 1500},
		},
		Balloon:       &BalloonConfig{TargetMiB: 128, DeflateOnOOM: true, StatsPollingIntervalS: 1},
		MemoryHotplug: &MemoryHotplugConfig{TotalSizeMiB: 1024, SlotSizeMiB: 128, BlockSizeMiB: 2, RequestedSizeMiB: 512},
		MMDS: &MMDSConfig{Enabled: true, Version: "V2", IPv4Address: "169.254.169.254",
			Interfaces: []string{"eth0", "eth1"}, Data: map[string]any{"region": "local"}},
		VsockID: "vsock0", VsockCID: 3,
	}
}

func TestValidateRecordForBootValidAndDefaults(t *testing.T) {
	if err := ValidateRecordForBoot(validBootRecord()); err != nil {
		t.Fatalf("valid record rejected: %v", err)
	}
	// Unset sizing/ids read as the create defaults.
	if err := ValidateRecordForBoot(&KotoVM{Name: "bare", Network: "none"}); err != nil {
		t.Fatalf("bare record rejected: %v", err)
	}
	if EffectiveCPUs(&KotoVM{}) != 1 || EffectiveMemoryMiB(&KotoVM{}) != 256 {
		t.Fatal("effective defaults changed")
	}
}

func TestValidateRecordForBootRejects(t *testing.T) {
	rl := func(size, refill, burst int64) *fc.RateLimiter {
		return &fc.RateLimiter{Bandwidth: &fc.TokenBucket{Size: size, RefillTime: refill, OneTimeBurst: burst}}
	}
	cases := []struct {
		name   string
		mutate func(v *KotoVM)
		want   string
	}{
		{"cpus negative", func(v *KotoVM) { v.CPUs = -1 }, "vcpu_count"},
		{"cpus too many", func(v *KotoVM) { v.CPUs = 65 }, "vcpu_count"},
		{"smt odd", func(v *KotoVM) { v.CPUs, v.SMT = 3, true }, "smt requires"},
		{"mem too small", func(v *KotoVM) { v.MemoryMiB = 8 }, "mem_size_mib"},
		{"mem too large", func(v *KotoVM) { v.MemoryMiB = util.MaxMemoryMiB + 2 }, "mem_size_mib"},
		{"huge 2M odd mem", func(v *KotoVM) { v.HugePages, v.MemoryMiB = "2M", 511 }, "even mem_size_mib"},
		{"balloon over mem", func(v *KotoVM) { v.Balloon.TargetMiB = 513 }, "balloon amount_mib"},
		{"balloon interval", func(v *KotoVM) { v.Balloon.StatsPollingIntervalS = 65536 }, "stats_polling_interval_s"},
		{"balloon interval negative", func(v *KotoVM) { v.Balloon.StatsPollingIntervalS = -1 }, "stats_polling_interval_s"},
		{"hotplug slot small", func(v *KotoVM) { v.MemoryHotplug.SlotSizeMiB = 64 }, "slot_size_mib"},
		{"hotplug block small", func(v *KotoVM) { v.MemoryHotplug.BlockSizeMiB = 1 }, "block_size_mib"},
		{"hotplug total alignment", func(v *KotoVM) { v.MemoryHotplug.TotalSizeMiB = 1000 }, "multiple of slot_size_mib"},
		{"hotplug requested over total", func(v *KotoVM) { v.MemoryHotplug.RequestedSizeMiB = 2048 }, "requested_size_mib"},
		{"hotplug requested alignment", func(v *KotoVM) { v.MemoryHotplug.RequestedSizeMiB = 511 }, "multiple of block_size_mib"},
		{"hotplug negative", func(v *KotoVM) { v.MemoryHotplug.TotalSizeMiB = -1024 }, "total_size_mib"},
		{"drive id charset", func(v *KotoVM) { v.Mounts[0].DriveID = "api-data" }, "must match [A-Za-z0-9_]+"},
		{"drive id reserved", func(v *KotoVM) { v.Mounts[0].DriveID = "rootfs" }, "reserved"},
		{"drive id post-sanitize dup", func(v *KotoVM) { v.Mounts[0].DriveID = "api_data" }, "duplicates"},
		{"second root drive", func(v *KotoVM) { v.Mounts[0].IsRoot = true }, "second root"},
		{"second root pmem", func(v *KotoVM) { v.Pmem[0].RootDevice = true }, "second root"},
		{"drive no source", func(v *KotoVM) { v.Mounts[0].Volume = "" }, "exactly one drive source"},
		{"drive two sources", func(v *KotoVM) { v.Mounts[0].PathOnHost = "/srv/x.img" }, "exactly one drive source"},
		{"num queues negative", func(v *KotoVM) { v.Mounts[0].NumQueues = -1 }, "num_queues"},
		{"num queues over vcpu", func(v *KotoVM) { v.Mounts[0].NumQueues = 3 }, "num_queues"},
		{"blk size not power2", func(v *KotoVM) { v.Mounts[0].BlkSize = 768 }, "blk_size"},
		{"discard readonly", func(v *KotoVM) { v.Mounts[0].Discard, v.Mounts[0].RO = true, true }, "discard requires a writable"},
		{"discard async", func(v *KotoVM) { v.Mounts[0].Discard, v.Mounts[0].IOEngine = true, "Async" }, "discard requires the Sync"},
		{"drive dmb odd", func(v *KotoVM) { v.Mounts[0].DmbSizeMiB = 3 }, "dmb_size_mib"},
		{"pmem id empty", func(v *KotoVM) { v.Pmem[0].ID = "" }, "id is required"},
		{"pmem id charset", func(v *KotoVM) { v.Pmem[0].ID = "pmem-0" }, "must match"},
		{"pmem dup", func(v *KotoVM) { v.Pmem = append(v.Pmem, v.Pmem[0]) }, "duplicated"},
		{"passthrough id charset", func(v *KotoVM) { v.Passthrough[0].ID = "gpu-0" }, "must match"},
		{"passthrough sbdf", func(v *KotoVM) { v.Passthrough[0].PCIAddress = "gpu" }, "sbdf"},
		{"iface id empty", func(v *KotoVM) { v.ExtraInterfaces[0].ID = "" }, "iface_id is required"},
		{"iface id eth0 reserved", func(v *KotoVM) { v.ExtraInterfaces[0].ID = "eth0" }, "reserved"},
		{"iface id charset", func(v *KotoVM) { v.ExtraInterfaces[0].ID = "eth-1" }, "must match"},
		{"iface dup", func(v *KotoVM) { v.ExtraInterfaces = append(v.ExtraInterfaces, v.ExtraInterfaces[0]) }, "duplicated"},
		{"mac multicast", func(v *KotoVM) { v.MAC = "01:00:5E:00:00:01" }, "multicast"},
		{"mac broadcast", func(v *KotoVM) { v.ExtraInterfaces[0].MAC = "FF:FF:FF:FF:FF:FF" }, "multicast"},
		{"mac format", func(v *KotoVM) { v.MAC = "AA-FC-00-00-00-01" }, "not a MAC"},
		{"mtu negative", func(v *KotoVM) { v.Eth0MTU = -1 }, "mtu"},
		{"vsock id charset", func(v *KotoVM) { v.VsockID = "vsock-0" }, "vsock_id"},
		{"vsock cid small", func(v *KotoVM) { v.VsockCID = 2 }, "guest_cid"},
		{"vsock cid negative", func(v *KotoVM) { v.VsockCID = -3 }, "guest_cid"},
		{"vsock cid over u32", func(v *KotoVM) { v.VsockCID = 4294967296 }, "guest_cid"},
		{"vsock dmb odd", func(v *KotoVM) { v.VsockDmbMiB = 3 }, "dmb_size_mib"},
		{"mmds version", func(v *KotoVM) { v.MMDS.Version = "V3" }, "mmds version"},
		{"mmds not link local", func(v *KotoVM) { v.MMDS.IPv4Address = "10.0.0.1" }, "link-local"},
		{"mmds iface missing", func(v *KotoVM) { v.MMDS.Interfaces = []string{"eth9"} }, "does not exist"},
		{"mmds eth0 on none", func(v *KotoVM) { v.Network = "none"; v.MMDS.Interfaces = []string{"eth0"} }, "does not exist"},
		{"rate limiter negative", func(v *KotoVM) { v.RootRateLimiter = rl(-1, 1000, 0) }, "token bucket"},
		{"rate limiter zero refill", func(v *KotoVM) { v.RxRateLimiter = rl(1024, 0, 0) }, "refill_time"},
		{"rate limiter empty", func(v *KotoVM) { v.TxRateLimiter = &fc.RateLimiter{} }, "neither bandwidth nor ops"},
		{"serial ops", func(v *KotoVM) {
			v.Serial = &SerialConfig{RateLimiter: &fc.RateLimiter{Ops: &fc.TokenBucket{Size: 10, RefillTime: 1000}}}
		}, "serial rate_limiter is a single token bucket"},
	}
	for _, tc := range cases {
		v := validBootRecord()
		tc.mutate(v)
		err := ValidateRecordForBoot(v)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: want error containing %q, got %v", tc.name, tc.want, err)
		}
	}
}
