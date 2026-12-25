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
		Pmem: []VMPmemConfig{{ID: "pmem0", PathOnHost: "/srv/pmem.img", ReadOnly: true}},
		// No passthrough here: it is incompatible with the balloon,
		// pmem and memory-hotplug above (see matrix test).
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
		{"pmem dup", func(v *KotoVM) { v.Pmem = append(v.Pmem, v.Pmem[0]) }, "duplicated"},
		{"pmem post-sanitize dup", func(v *KotoVM) {
			v.Pmem[0].ID = "pmem_0"
			v.Pmem = append(v.Pmem, VMPmemConfig{ID: "pmem-0", PathOnHost: "/srv/q.img"})
		}, "duplicated"},
		{"iface post-sanitize dup", func(v *KotoVM) {
			v.ExtraInterfaces[0].ID = "eth_1"
			v.ExtraInterfaces = append(v.ExtraInterfaces, VMInterface{ID: "eth-1", HostDev: "tap2"})
		}, "duplicated"},
		{"passthrough sbdf", func(v *KotoVM) {
			v.Balloon, v.MemoryHotplug, v.Pmem = nil, nil, nil
			v.Passthrough = []VMPassthroughConfig{{ID: "gpu0", PCIAddress: "gpu"}}
		}, "sbdf"},
		{"iface id empty", func(v *KotoVM) { v.ExtraInterfaces[0].ID = "" }, "iface_id is required"},
		{"iface id eth0 reserved", func(v *KotoVM) { v.ExtraInterfaces[0].ID = "eth0" }, "reserved"},
		{"iface dup", func(v *KotoVM) { v.ExtraInterfaces = append(v.ExtraInterfaces, v.ExtraInterfaces[0]) }, "duplicated"},
		{"mac multicast", func(v *KotoVM) { v.MAC = "01:00:5E:00:00:01" }, "multicast"},
		{"mac broadcast", func(v *KotoVM) { v.ExtraInterfaces[0].MAC = "FF:FF:FF:FF:FF:FF" }, "multicast"},
		{"mac format", func(v *KotoVM) { v.MAC = "AA-FC-00-00-00-01" }, "not a MAC"},
		{"mtu negative", func(v *KotoVM) { v.Eth0MTU = -1 }, "mtu"},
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

// Incompatibility matrix + silent-drop fields (Firecracker v1.19.0
// upstream resources.rs / enclave_builder.rs / vhost-user config).
func TestValidateRecordForBootIncompatibilityMatrix(t *testing.T) {
	enclave := func(cfg map[string]any) *EnclaveConfig {
		return &EnclaveConfig{Enabled: true, Config: cfg}
	}
	// bare is a record with no balloon/hotplug/pmem/passthrough.
	bare := func() *KotoVM {
		return &KotoVM{Name: "web", CPUs: 2, MemoryMiB: 512, Network: "default"}
	}
	cases := []struct {
		name   string
		mutate func(v *KotoVM)
		want   string // "" = must be accepted
	}{
		{"passthrough+balloon", func(v *KotoVM) {
			v.Passthrough = []VMPassthroughConfig{{ID: "g", PCIAddress: "0000:01:00.0"}}
			v.Balloon = &BalloonConfig{TargetMiB: 64}
		}, "device-passthrough is not compatible with balloon"},
		{"passthrough+pmem", func(v *KotoVM) {
			v.Passthrough = []VMPassthroughConfig{{ID: "g", PCIAddress: "0000:01:00.0"}}
			v.Pmem = []VMPmemConfig{{ID: "p", PathOnHost: "/p.img"}}
		}, "device-passthrough is not compatible with pmem"},
		{"passthrough+hotplug", func(v *KotoVM) {
			v.Passthrough = []VMPassthroughConfig{{ID: "g", PCIAddress: "0000:01:00.0"}}
			v.MemoryHotplug = &MemoryHotplugConfig{TotalSizeMiB: 1024}
		}, "device-passthrough is not compatible with memory-hotplug"},
		{"passthrough alone ok", func(v *KotoVM) {
			v.Passthrough = []VMPassthroughConfig{{ID: "g", PCIAddress: "0000:01:00.0"}}
		}, ""},
		{"passthrough pci off", func(v *KotoVM) {
			v.Passthrough = []VMPassthroughConfig{{ID: "g", PCIAddress: "0000:01:00.0"}}
			v.BootArgs = "console=ttyS0 pci=off"
		}, "device-passthrough requires PCI"},
		{"enclave+balloon", func(v *KotoVM) {
			v.Enclave, v.Balloon = enclave(nil), &BalloonConfig{TargetMiB: 64}
		}, "enclave is not compatible with balloon"},
		{"enclave+pmem", func(v *KotoVM) {
			v.Enclave, v.Pmem = enclave(nil), []VMPmemConfig{{ID: "p", PathOnHost: "/p.img"}}
		}, "enclave is not compatible with pmem"},
		{"enclave+hotplug", func(v *KotoVM) {
			v.Enclave, v.MemoryHotplug = enclave(nil), &MemoryHotplugConfig{TotalSizeMiB: 1024}
		}, "enclave is not compatible with memory-hotplug"},
		{"enclave+passthrough", func(v *KotoVM) {
			v.Enclave = enclave(nil)
			v.Passthrough = []VMPassthroughConfig{{ID: "g", PCIAddress: "0000:01:00.0"}}
		}, "enclave is not compatible with device-passthrough"},
		{"enclave+huge_pages", func(v *KotoVM) { v.Enclave, v.HugePages = enclave(nil), "2M" },
			"enclave is not compatible with huge_pages"},
		{"enclave+track_dirty", func(v *KotoVM) { v.Enclave, v.TrackDirtyPages = enclave(nil), true },
			"enclave is not compatible with track_dirty_pages"},
		{"enclave+cpu_template", func(v *KotoVM) { v.Enclave, v.CPUTemplate = enclave(nil), "T2" },
			"enclave is not compatible with cpu_template"},
		{"enclave+cpu-config", func(v *KotoVM) {
			v.Enclave, v.CustomCPUConfig = enclave(nil), &fc.CpuConfig{KvmCapabilities: []string{"121"}}
		}, "enclave is not compatible with cpu-config"},
		{"enclave+smt", func(v *KotoVM) { v.Enclave, v.SMT = enclave(nil), true },
			"enclave is not compatible with smt"},
		{"enclave+pcie ports", func(v *KotoVM) { v.Enclave, v.PCIeHotplugPorts = enclave(nil), 4 },
			"enclave is not compatible with pcie_hotplug_ports"},
		{"enclave+socket drive", func(v *KotoVM) {
			v.Enclave = enclave(nil)
			v.Mounts = []VMMount{{DriveID: "d", Socket: "/run/vu.sock"}}
		}, "enclave is not compatible with vhost-user"},
		{"enclave confidential+entropy", func(v *KotoVM) {
			v.Enclave, v.Entropy = enclave(nil), &EntropyConfig{Enabled: true}
		}, "confidential mode is not compatible with entropy"},
		{"enclave direct+entropy ok", func(v *KotoVM) {
			v.Enclave = enclave(map[string]any{"direct_mode": true})
			v.Entropy = &EntropyConfig{Enabled: true}
		}, ""},
		{"enclave odd mem", func(v *KotoVM) { v.Enclave, v.MemoryMiB = enclave(nil), 511 },
			"enclave requires even mem_size_mib"},
		{"enclave config unknown key", func(v *KotoVM) {
			v.Enclave = enclave(map[string]any{"bogus_key": true})
		}, "enclave.config"},
		{"enclave cpu_ids count", func(v *KotoVM) {
			v.Enclave = enclave(map[string]any{"cpu_ids": []any{0.0}})
		}, "cpu_ids count 1 must equal vcpu_count 2"},
		{"enclave cpu_ids ok", func(v *KotoVM) {
			v.Enclave = enclave(map[string]any{"cpu_ids": []any{0.0, 1.0}})
		}, ""},
		{"enclave numa vcpu sum", func(v *KotoVM) {
			v.Enclave = enclave(map[string]any{"numa_nodes": []any{
				map[string]any{"parent_numa": 0.0, "vcpu_count": 1.0, "mem_size_mib": 512.0}}})
		}, "numa_nodes vcpu_count total 1 must equal vcpu_count 2"},
		{"enclave numa mem sum", func(v *KotoVM) {
			v.Enclave = enclave(map[string]any{"numa_nodes": []any{
				map[string]any{"parent_numa": 0.0, "vcpu_count": 2.0, "mem_size_mib": 256.0}}})
		}, "numa_nodes mem_size_mib total 256 must equal mem_size_mib 512"},
		{"enclave numa ok", func(v *KotoVM) {
			v.Enclave = enclave(map[string]any{"numa_nodes": []any{
				map[string]any{"parent_numa": 0.0, "vcpu_count": 1.0, "mem_size_mib": 256.0},
				map[string]any{"parent_numa": 1.0, "vcpu_count": 1.0, "mem_size_mib": 256.0}}})
		}, ""},
		{"dmb without enclave", func(v *KotoVM) { v.Eth0DmbSizeMiB = 16 },
			"dmb_size_mib 16 cannot be set without enclave"},
		{"dmb drive without enclave", func(v *KotoVM) {
			v.Mounts = []VMMount{{DriveID: "d", Volume: "d", DmbSizeMiB: 16}}
		}, "cannot be set without enclave"},
		{"dmb vsock without enclave", func(v *KotoVM) { v.VsockDmbMiB = 16 },
			"vsock dmb_size_mib 16 cannot be set without enclave"},
		{"dmb enclave direct", func(v *KotoVM) {
			v.Enclave = enclave(map[string]any{"direct_mode": true})
			v.Eth0DmbSizeMiB = 16
		}, "cannot be set in enclave direct_mode"},
		{"dmb enclave confidential ok", func(v *KotoVM) {
			v.Enclave, v.Eth0DmbSizeMiB = enclave(nil), 16
		}, ""},
		{"socket drive io_engine", func(v *KotoVM) {
			v.Mounts = []VMMount{{DriveID: "d", Socket: "/run/vu.sock", IOEngine: "Sync"}}
		}, "io_engine is not supported on a vhost-user"},
		{"socket drive rate_limiter", func(v *KotoVM) {
			v.Mounts = []VMMount{{DriveID: "d", Socket: "/run/vu.sock",
				RateLimiter: &fc.RateLimiter{Bandwidth: &fc.TokenBucket{Size: 1, RefillTime: 1}}}}
		}, "rate_limiter is not supported on a vhost-user"},
		{"socket drive num_queues", func(v *KotoVM) {
			v.Mounts = []VMMount{{DriveID: "d", Socket: "/run/vu.sock", NumQueues: 1}}
		}, "num_queues is not supported on a vhost-user"},
		{"socket drive blk_size", func(v *KotoVM) {
			v.Mounts = []VMMount{{DriveID: "d", Socket: "/run/vu.sock", BlkSize: 512}}
		}, "blk_size is not supported on a vhost-user"},
		{"socket drive image_format", func(v *KotoVM) {
			v.Mounts = []VMMount{{DriveID: "d", Socket: "/run/vu.sock", ImageFormat: "Raw"}}
		}, "image_format is not supported on a vhost-user"},
		{"socket drive dmb", func(v *KotoVM) {
			v.Mounts = []VMMount{{DriveID: "d", Socket: "/run/vu.sock", DmbSizeMiB: 16}}
		}, "dmb_size_mib is not supported on a vhost-user"},
		{"socket drive cache_type ok", func(v *KotoVM) {
			// Upstream VhostUserBlockConfig carries cache_type.
			v.Mounts = []VMMount{{DriveID: "d", Socket: "/run/vu.sock", CacheType: "Writeback"}}
		}, ""},
		{"passthrough alias type", func(v *KotoVM) {
			v.Passthrough = []VMPassthroughConfig{{ID: "g", PCIAddress: "0000:01:00.0", Type: "vfio-pci"}}
		}, "type is not a Firecracker device-passthrough field"},
		{"passthrough alias msi_vectors", func(v *KotoVM) {
			v.Passthrough = []VMPassthroughConfig{{ID: "g", PCIAddress: "0000:01:00.0", MSIVectors: 4}}
		}, "msi_vectors is not a Firecracker device-passthrough field"},
		{"passthrough alias bar_size_mib", func(v *KotoVM) {
			v.Passthrough = []VMPassthroughConfig{{ID: "g", PCIAddress: "0000:01:00.0", BarSizeMiB: 256}}
		}, "bar_size_mib is not a Firecracker device-passthrough field"},
		{"passthrough alias host_device", func(v *KotoVM) {
			v.Passthrough = []VMPassthroughConfig{{ID: "g", PCIAddress: "0000:01:00.0", HostDevice: "/dev/vfio/0"}}
		}, "host_device is not a Firecracker device-passthrough field"},
		{"passthrough alias iommu_group", func(v *KotoVM) {
			v.Passthrough = []VMPassthroughConfig{{ID: "g", PCIAddress: "0000:01:00.0", IOMMUGroup: "12"}}
		}, "iommu_group is not a Firecracker device-passthrough field"},
		{"entropy disabled with limiter", func(v *KotoVM) {
			v.Entropy = &EntropyConfig{Enabled: false,
				RateLimiter: &fc.RateLimiter{Bandwidth: &fc.TokenBucket{Size: 1, RefillTime: 1}}}
		}, "entropy is disabled"},
		{"cpu_template plus cpu-config", func(v *KotoVM) {
			v.CPUTemplate = "T2"
			v.CustomCPUConfig = &fc.CpuConfig{KvmCapabilities: []string{"121"}}
		}, "cpu_template \"T2\" and cpu-config"},
		{"cpu_template None plus cpu-config ok", func(v *KotoVM) {
			v.CPUTemplate = "None"
			v.CustomCPUConfig = &fc.CpuConfig{KvmCapabilities: []string{"121"}}
		}, ""},
		{"huge Transparent odd mem", func(v *KotoVM) { v.HugePages, v.MemoryMiB = "Transparent", 511 },
			"huge_pages Transparent requires even mem_size_mib"},
		{"pcie ports over", func(v *KotoVM) { v.PCIeHotplugPorts = 32 }, "pcie_hotplug_ports 32 must be 0..31"},
		{"cpu_template bogus", func(v *KotoVM) { v.CPUTemplate = "T3" }, "cpu_template \"T3\" is not a Firecracker template"},
	}
	for _, tc := range cases {
		v := bare()
		tc.mutate(v)
		err := ValidateRecordForBoot(v)
		if tc.want == "" {
			if err != nil {
				t.Errorf("%s: valid record rejected: %v", tc.name, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: want error containing %q, got %v", tc.name, tc.want, err)
		}
	}
}
