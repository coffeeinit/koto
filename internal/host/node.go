package host

import (
	"encoding/json"
	"fmt"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

// NodeDetail is the local node report (v1: single host only).
// Cluster registration/join is v1.1 roadmap and is not faked here:
// Role is always "standalone" and Cluster always "none (v1.1)".
type NodeDetail struct {
	Hostname        string `json:"hostname"`
	Role            string `json:"role"`
	Cluster         string `json:"cluster"`
	OS              string `json:"os"`
	Arch            string `json:"arch"`
	CPUs            int    `json:"cpus"`
	MemoryBytes     uint64 `json:"memory_bytes"`
	Memory          string `json:"memory"`
	KVM             bool   `json:"kvm"`
	KVMReadWrite    bool   `json:"kvm_read_write"`
	Firecracker     string `json:"firecracker"`
	FirecrackerWant string `json:"firecracker_target"`
	Kernel          string `json:"kernel"`
	KernelPresent   bool   `json:"kernel_present"`
	StateDir        string `json:"state_dir"`
	DiskFreeBytes   int64  `json:"disk_free_bytes"`
	DiskFree        string `json:"disk_free"`
	StorageBytes    int64  `json:"storage_bytes"`
	Storage         string `json:"storage"`
	VMsTotal        int    `json:"vms_total"`
	VMsRunning      int    `json:"vms_running"`
	VMsPaused       int    `json:"vms_paused"`
	VMsExited       int    `json:"vms_exited"`
	Images          int    `json:"images"`
	Volumes         int    `json:"volumes"`
	Networks        int    `json:"networks"`

	// Expanded detail (additive; the fields above keep their names,
	// types and meaning). Metrics carries the full rich report that
	// node metrics / metrics host / metrics node print; the scalars
	// below mirror its headline numbers at the top level.
	KernelRelease        string         `json:"kernel_release"`
	CollectedAt          string         `json:"collected_at"`
	CollectedAtUnix      int64          `json:"collected_at_unix"`
	FirecrackerPresent   bool           `json:"firecracker_present"`
	Load1                float64        `json:"load1"`
	Load5                float64        `json:"load5"`
	Load15               float64        `json:"load15"`
	UptimeSeconds        float64        `json:"uptime_seconds"`
	MemoryFreeBytes      uint64         `json:"memory_free_bytes"`
	MemoryAvailableBytes uint64         `json:"memory_available_bytes"`
	MemoryUsedBytes      uint64         `json:"memory_used_bytes"`
	MemoryUsedPercent    float64        `json:"memory_used_percent"`
	MemoryBuffersBytes   uint64         `json:"memory_buffers_bytes"`
	MemoryCachedBytes    uint64         `json:"memory_cached_bytes"`
	SwapTotalBytes       uint64         `json:"swap_total_bytes"`
	SwapFreeBytes        uint64         `json:"swap_free_bytes"`
	SwapUsedBytes        uint64         `json:"swap_used_bytes"`
	SwapUsedPercent      float64        `json:"swap_used_percent"`
	DiskTotalBytes       int64          `json:"disk_total_bytes"`
	DiskUsedBytes        int64          `json:"disk_used_bytes"`
	DiskUsedPercent      float64        `json:"disk_used_percent"`
	DiskInodesTotal      uint64         `json:"disk_inodes_total"`
	DiskInodesFree       uint64         `json:"disk_inodes_free"`
	DiskInodesUsed       uint64         `json:"disk_inodes_used"`
	VMsCreated           int            `json:"vms_created"`
	VMsOther             int            `json:"vms_other"`
	AllocatedVCPUs       int            `json:"allocated_vcpus"`
	AllocatedMemoryMiB   int            `json:"allocated_memory_mib"`
	AllocatedMemoryBytes int64          `json:"allocated_memory_bytes"`
	RunningVCPUs         int            `json:"running_vcpus"`
	RunningMemoryMiB     int            `json:"running_memory_mib"`
	JailerPresent        bool           `json:"jailer_present"`
	JailerUsable         bool           `json:"jailer_usable"`
	JailerPath           string         `json:"jailer_path"`
	JailerVersion        string         `json:"jailer_version"`
	JailedCount          int            `json:"jailed_count"`
	JailedRunningCount   int            `json:"jailed_running_count"`
	BridgeName           string         `json:"bridge_name"`
	BridgePresent        bool           `json:"bridge_present"`
	BridgeRxBytes        uint64         `json:"bridge_rx_bytes"`
	BridgeTxBytes        uint64         `json:"bridge_tx_bytes"`
	TapCount             int            `json:"tap_count"`
	TapsRxBytes          uint64         `json:"taps_rx_bytes"`
	TapsTxBytes          uint64         `json:"taps_tx_bytes"`
	IPForward            bool           `json:"ip_forward"`
	RouteLocalnet        bool           `json:"route_localnet"`
	BridgeRouteLocalnet  bool           `json:"bridge_route_localnet"`
	StorageBreakdown     []StorageEntry `json:"storage_breakdown"`
	Metrics              NodeMetrics    `json:"metrics"`
}

// CollectNodeDetail gathers the local node report: the legacy fields
// plus the full metrics report under Metrics (and mirrored scalars).
func CollectNodeDetail() NodeDetail {
	m := CollectNodeMetrics("")
	d := NodeDetail{
		Hostname: m.Hostname, Role: m.Role, Cluster: m.Cluster,
		OS: m.OS, Arch: m.Arch, CPUs: m.Host.CPUs,
		MemoryBytes: m.Host.Memory.TotalBytes, KVM: m.KVM, KVMReadWrite: m.KVMReadWrite,
		Firecracker: m.Firecracker, FirecrackerWant: m.FirecrackerTarget,
		Kernel: m.Kernel, KernelPresent: m.KernelPresent,
		StateDir: m.Storage.StateDir, DiskFreeBytes: m.Host.Disk.AvailableBytes,
		StorageBytes: m.Storage.TotalBytes,
		Images:       m.Images, Volumes: m.Volumes, Networks: m.Networks,

		KernelRelease: m.KernelRelease, CollectedAt: m.CollectedAt, CollectedAtUnix: m.CollectedAtUnix,
		FirecrackerPresent:   m.FirecrackerFound,
		Load1:                m.Host.CPU.Load1,
		Load5:                m.Host.CPU.Load5,
		Load15:               m.Host.CPU.Load15,
		UptimeSeconds:        m.Host.CPU.UptimeSeconds,
		MemoryFreeBytes:      m.Host.Memory.FreeBytes,
		MemoryAvailableBytes: m.Host.Memory.AvailableBytes,
		MemoryUsedBytes:      m.Host.Memory.UsedBytes,
		MemoryUsedPercent:    m.Host.Memory.UsedPercent,
		MemoryBuffersBytes:   m.Host.Memory.BuffersBytes,
		MemoryCachedBytes:    m.Host.Memory.CachedBytes,
		SwapTotalBytes:       m.Host.Memory.SwapTotalBytes,
		SwapFreeBytes:        m.Host.Memory.SwapFreeBytes,
		SwapUsedBytes:        m.Host.Memory.SwapUsedBytes,
		SwapUsedPercent:      m.Host.Memory.SwapUsedPercent,
		DiskTotalBytes:       m.Host.Disk.TotalBytes,
		DiskUsedBytes:        m.Host.Disk.UsedBytes,
		DiskUsedPercent:      m.Host.Disk.UsedPercent,
		DiskInodesTotal:      m.Host.Disk.InodesTotal,
		DiskInodesFree:       m.Host.Disk.InodesFree,
		DiskInodesUsed:       m.Host.Disk.InodesUsed,
		VMsCreated:           m.VMs.Created,
		VMsOther:             m.VMs.Other,
		AllocatedVCPUs:       m.VMs.AllocatedVCPUs,
		AllocatedMemoryMiB:   m.VMs.AllocatedMemoryMiB,
		AllocatedMemoryBytes: m.VMs.AllocatedMemoryBytes,
		RunningVCPUs:         m.VMs.RunningVCPUs,
		RunningMemoryMiB:     m.VMs.RunningMemoryMiB,
		JailerPresent:        m.Jailer.Present,
		JailerUsable:         m.Jailer.Usable,
		JailerPath:           m.Jailer.Path,
		JailerVersion:        m.Jailer.Version,
		JailedCount:          m.Jailer.JailedCount,
		JailedRunningCount:   m.Jailer.JailedRunningCount,
		BridgeName:           m.Network.BridgeName,
		BridgePresent:        m.Network.Bridge.Present,
		BridgeRxBytes:        m.Network.Bridge.RxBytes,
		BridgeTxBytes:        m.Network.Bridge.TxBytes,
		TapCount:             m.Network.TapCount,
		TapsRxBytes:          m.Network.TapsTotals.RxBytes,
		TapsTxBytes:          m.Network.TapsTotals.TxBytes,
		IPForward:            m.Network.IPForward,
		RouteLocalnet:        m.Network.RouteLocalnet,
		BridgeRouteLocalnet:  m.Network.BridgeRouteLocalnet,
		StorageBreakdown:     m.Storage.Breakdown,
		Metrics:              m,
	}
	d.Memory = util.HumanSize(int64(d.MemoryBytes))
	d.DiskFree = util.HumanSize(d.DiskFreeBytes)
	d.Storage = util.HumanSize(d.StorageBytes)
	d.VMsTotal = m.VMs.Total
	d.VMsRunning = m.VMs.Running
	d.VMsPaused = m.VMs.Paused
	// Legacy semantics: vms_exited counts every non-running/paused VM.
	d.VMsExited = m.VMs.Total - m.VMs.Running - m.VMs.Paused
	return d
}

// NodeCmd implements the node command group: detail (default), ls,
// metrics and logs. Cluster verbs are not faked in v1.
func NodeCmd(rest []string) error {
	verb := "detail"
	args := rest
	if len(rest) > 0 && rest[0] != "" && rest[0][0] != '-' {
		verb, args = rest[0], rest[1:]
	}
	switch verb {
	case "metrics":
		return NodeMetricsCmd(args)
	case "logs":
		return NodeLogsCmd(args)
	case "detail", "ls", "list", "show":
		pos, asJSON, err := parseJSONOutputFlags(args, cli.UsageByCmd["node"])
		if err != nil {
			return err
		}
		// Flags may precede the verb (node --json detail).
		if len(pos) == 1 && (pos[0] == "detail" || pos[0] == "ls" || pos[0] == "list" || pos[0] == "show") {
			pos = nil
		}
		if len(pos) != 0 {
			return errs.Fail(errs.ExitUsage, "%s", cli.UsageByCmd["node"])
		}
		d := CollectNodeDetail()
		if asJSON {
			b, _ := json.MarshalIndent(d, "", "  ")
			fmt.Println(string(b))
			return nil
		}
		util.Outf("node        %s (%s, %s) memory=%s disk_free=%s storage=%s", d.Hostname, d.Role, d.Cluster, d.Memory, d.DiskFree, d.Storage)
		util.Outf("vms         total=%d running=%d paused=%d exited=%d", d.VMsTotal, d.VMsRunning, d.VMsPaused, d.VMsExited)
		PrintNodeMetrics(d.Metrics)
		return nil
	}
	return errs.Fail(errs.ExitUsage, "%s", cli.UsageByCmd["node"])
}
