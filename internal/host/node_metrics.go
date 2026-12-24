package host

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/config"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/jailer"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
	"github.com/coffeeinit/koto/internal/volume"
)

// NodeMetrics is the full local-node metrics report. Every numeric
// value is a JSON number (never a human-formatted string); the human
// rendering prints the same fields, grouped, with raw values kept.
type NodeMetrics struct {
	Hostname          string             `json:"hostname"`
	RequestedNode     string             `json:"requested_node"`
	Role              string             `json:"role"`
	Cluster           string             `json:"cluster"`
	OS                string             `json:"os"`
	Arch              string             `json:"arch"`
	KernelRelease     string             `json:"kernel_release"`
	CollectedAt       string             `json:"collected_at"`
	CollectedAtUnix   int64              `json:"collected_at_unix"`
	KVM               bool               `json:"kvm"`
	KVMReadWrite      bool               `json:"kvm_read_write"`
	Firecracker       string             `json:"firecracker"`
	FirecrackerTarget string             `json:"firecracker_target"`
	FirecrackerFound  bool               `json:"firecracker_present"`
	Kernel            string             `json:"kernel"`
	KernelPresent     bool               `json:"kernel_present"`
	Images            int                `json:"images"`
	Volumes           int                `json:"volumes"`
	Networks          int                `json:"networks"`
	Host              HostMetrics        `json:"host"`
	VMs               VMNodeAggregate    `json:"vms"`
	Jailer            JailerNodeMetrics  `json:"jailer"`
	Network           NodeNetworkMetrics `json:"network"`
	Storage           StorageMetrics     `json:"storage"`
}

// HostMetrics groups host RAM/CPU/process/disk/interface metrics.
type HostMetrics struct {
	CPUs      int            `json:"cpus"`
	Memory    MemoryMetrics  `json:"memory"`
	CPU       CPUMetrics     `json:"cpu"`
	Processes ProcessMetrics `json:"processes"`
	Disk      DiskMetrics    `json:"disk"`
	Network   NetworkMetrics `json:"network"`
}

// MemoryMetrics is /proc/meminfo distilled, bytes and percents numeric.
// UsedBytes is total-available (the kernel's own notion of pressure);
// MeminfoBytes carries every kB field from /proc/meminfo verbatim.
type MemoryMetrics struct {
	TotalBytes       uint64            `json:"total_bytes"`
	FreeBytes        uint64            `json:"free_bytes"`
	AvailableBytes   uint64            `json:"available_bytes"`
	UsedBytes        uint64            `json:"used_bytes"`
	BuffersBytes     uint64            `json:"buffers_bytes"`
	CachedBytes      uint64            `json:"cached_bytes"`
	SharedBytes      uint64            `json:"shared_bytes"`
	ActiveBytes      uint64            `json:"active_bytes"`
	InactiveBytes    uint64            `json:"inactive_bytes"`
	DirtyBytes       uint64            `json:"dirty_bytes"`
	WritebackBytes   uint64            `json:"writeback_bytes"`
	SlabBytes        uint64            `json:"slab_bytes"`
	SwapTotalBytes   uint64            `json:"swap_total_bytes"`
	SwapFreeBytes    uint64            `json:"swap_free_bytes"`
	SwapUsedBytes    uint64            `json:"swap_used_bytes"`
	UsedPercent      float64           `json:"used_percent"`
	FreePercent      float64           `json:"free_percent"`
	AvailablePercent float64           `json:"available_percent"`
	BuffersPercent   float64           `json:"buffers_percent"`
	CachedPercent    float64           `json:"cached_percent"`
	SwapUsedPercent  float64           `json:"swap_used_percent"`
	SwapFreePercent  float64           `json:"swap_free_percent"`
	MeminfoBytes     map[string]uint64 `json:"meminfo_bytes"`
}

// CPUTimes is one /proc/stat cpu line: ticks, seconds and percents.
// Guest ticks are already included in user (guest_nice in nice), so
// TotalTicks sums user..steal only and never double-counts guests.
type CPUTimes struct {
	UserTicks        uint64  `json:"user_ticks"`
	NiceTicks        uint64  `json:"nice_ticks"`
	SystemTicks      uint64  `json:"system_ticks"`
	IdleTicks        uint64  `json:"idle_ticks"`
	IOWaitTicks      uint64  `json:"iowait_ticks"`
	IRQTicks         uint64  `json:"irq_ticks"`
	SoftIRQTicks     uint64  `json:"softirq_ticks"`
	StealTicks       uint64  `json:"steal_ticks"`
	GuestTicks       uint64  `json:"guest_ticks"`
	GuestNiceTicks   uint64  `json:"guest_nice_ticks"`
	TotalTicks       uint64  `json:"total_ticks"`
	UserSeconds      float64 `json:"user_seconds"`
	NiceSeconds      float64 `json:"nice_seconds"`
	SystemSeconds    float64 `json:"system_seconds"`
	IdleSeconds      float64 `json:"idle_seconds"`
	IOWaitSeconds    float64 `json:"iowait_seconds"`
	IRQSeconds       float64 `json:"irq_seconds"`
	SoftIRQSeconds   float64 `json:"softirq_seconds"`
	StealSeconds     float64 `json:"steal_seconds"`
	GuestSeconds     float64 `json:"guest_seconds"`
	GuestNiceSeconds float64 `json:"guest_nice_seconds"`
	TotalSeconds     float64 `json:"total_seconds"`
	UserPercent      float64 `json:"user_percent"`
	NicePercent      float64 `json:"nice_percent"`
	SystemPercent    float64 `json:"system_percent"`
	IdlePercent      float64 `json:"idle_percent"`
	IOWaitPercent    float64 `json:"iowait_percent"`
	IRQPercent       float64 `json:"irq_percent"`
	SoftIRQPercent   float64 `json:"softirq_percent"`
	StealPercent     float64 `json:"steal_percent"`
	GuestPercent     float64 `json:"guest_percent"`
	GuestNicePercent float64 `json:"guest_nice_percent"`
	BusyPercent      float64 `json:"busy_percent"`
}

// PerCPUMetrics is one cpuN line of /proc/stat.
type PerCPUMetrics struct {
	Name  string   `json:"name"`
	Index int      `json:"index"`
	Times CPUTimes `json:"times"`
}

// CPUMetrics is load, uptime and /proc/stat CPU accounting.
type CPUMetrics struct {
	Count           int             `json:"count"`
	Load1           float64         `json:"load1"`
	Load5           float64         `json:"load5"`
	Load15          float64         `json:"load15"`
	Load1PerCPU     float64         `json:"load1_per_cpu"`
	Load5PerCPU     float64         `json:"load5_per_cpu"`
	Load15PerCPU    float64         `json:"load15_per_cpu"`
	UptimeSeconds   float64         `json:"uptime_seconds"`
	IdleSeconds     float64         `json:"idle_seconds"`
	Times           CPUTimes        `json:"times"`
	PerCPU          []PerCPUMetrics `json:"per_cpu"`
	ContextSwitches uint64          `json:"context_switches"`
	Interrupts      uint64          `json:"interrupts"`
	BootTimeUnix    int64           `json:"boot_time_unix"`
}

// ProcessMetrics is host process accounting (/proc/loadavg + /proc/stat).
type ProcessMetrics struct {
	Running      int    `json:"running"`
	Total        int    `json:"total"`
	LastPID      int    `json:"last_pid"`
	CreatedTotal uint64 `json:"created_total"`
	ProcsRunning int    `json:"procs_running"`
	ProcsBlocked int    `json:"procs_blocked"`
}

// DiskMetrics is statfs of the state filesystem, bytes and inodes.
type DiskMetrics struct {
	Path              string  `json:"path"`
	TotalBytes        int64   `json:"total_bytes"`
	FreeBytes         int64   `json:"free_bytes"`
	AvailableBytes    int64   `json:"available_bytes"`
	UsedBytes         int64   `json:"used_bytes"`
	UsedPercent       float64 `json:"used_percent"`
	FreePercent       float64 `json:"free_percent"`
	AvailablePercent  float64 `json:"available_percent"`
	BlockSize         int64   `json:"block_size"`
	BlocksTotal       uint64  `json:"blocks_total"`
	BlocksFree        uint64  `json:"blocks_free"`
	BlocksAvailable   uint64  `json:"blocks_available"`
	InodesTotal       uint64  `json:"inodes_total"`
	InodesFree        uint64  `json:"inodes_free"`
	InodesUsed        uint64  `json:"inodes_used"`
	InodesUsedPercent float64 `json:"inodes_used_percent"`
	InodesFreePercent float64 `json:"inodes_free_percent"`
}

// NetIfaceMetrics is one /proc/net/dev interface row (all columns).
type NetIfaceMetrics struct {
	Name         string `json:"name"`
	Present      bool   `json:"present"`
	RxBytes      uint64 `json:"rx_bytes"`
	RxPackets    uint64 `json:"rx_packets"`
	RxErrors     uint64 `json:"rx_errors"`
	RxDrops      uint64 `json:"rx_drops"`
	RxFifo       uint64 `json:"rx_fifo"`
	RxFrame      uint64 `json:"rx_frame"`
	RxCompressed uint64 `json:"rx_compressed"`
	RxMulticast  uint64 `json:"rx_multicast"`
	TxBytes      uint64 `json:"tx_bytes"`
	TxPackets    uint64 `json:"tx_packets"`
	TxErrors     uint64 `json:"tx_errors"`
	TxDrops      uint64 `json:"tx_drops"`
	TxFifo       uint64 `json:"tx_fifo"`
	TxCollisions uint64 `json:"tx_collisions"`
	TxCarrier    uint64 `json:"tx_carrier"`
	TxCompressed uint64 `json:"tx_compressed"`
}

// NetTotals is the column-wise sum over a set of interfaces.
type NetTotals struct {
	RxBytes      uint64 `json:"rx_bytes"`
	RxPackets    uint64 `json:"rx_packets"`
	RxErrors     uint64 `json:"rx_errors"`
	RxDrops      uint64 `json:"rx_drops"`
	RxFifo       uint64 `json:"rx_fifo"`
	RxFrame      uint64 `json:"rx_frame"`
	RxCompressed uint64 `json:"rx_compressed"`
	RxMulticast  uint64 `json:"rx_multicast"`
	TxBytes      uint64 `json:"tx_bytes"`
	TxPackets    uint64 `json:"tx_packets"`
	TxErrors     uint64 `json:"tx_errors"`
	TxDrops      uint64 `json:"tx_drops"`
	TxFifo       uint64 `json:"tx_fifo"`
	TxCollisions uint64 `json:"tx_collisions"`
	TxCarrier    uint64 `json:"tx_carrier"`
	TxCompressed uint64 `json:"tx_compressed"`
}

// NetworkMetrics is every host interface plus totals.
type NetworkMetrics struct {
	InterfaceCount int               `json:"interface_count"`
	Interfaces     []NetIfaceMetrics `json:"interfaces"`
	Totals         NetTotals         `json:"totals"`
}

// VMPortMetrics is one published port of a VM.
type VMPortMetrics struct {
	HostIP string `json:"host_ip"`
	Host   int    `json:"host"`
	Guest  int    `json:"guest"`
	Proto  string `json:"proto"`
	String string `json:"string"`
}

// VMNodeMetrics is one VM as seen from the node: allocation, live
// supervisor/Firecracker process usage, jailer, network, file sizes.
type VMNodeMetrics struct {
	Name                  string          `json:"name"`
	State                 string          `json:"state"`
	Image                 string          `json:"image"`
	Network               string          `json:"network"`
	GuestIP               string          `json:"guest_ip"`
	MAC                   string          `json:"mac"`
	TapName               string          `json:"tap_name"`
	VCPUs                 int             `json:"vcpus"`
	MemoryMiB             int             `json:"memory_mib"`
	MemoryBytes           int64           `json:"memory_bytes"`
	PID                   int             `json:"pid"`
	SupervisorPID         int             `json:"supervisor_pid"`
	FirecrackerPID        int             `json:"firecracker_pid"`
	SupervisorPresent     bool            `json:"supervisor_process_present"`
	FirecrackerPresent    bool            `json:"firecracker_process_present"`
	SupervisorRSSBytes    int64           `json:"supervisor_rss_bytes"`
	SupervisorCPUSeconds  float64         `json:"supervisor_cpu_seconds"`
	FirecrackerRSSBytes   int64           `json:"firecracker_rss_bytes"`
	FirecrackerCPUSeconds float64         `json:"firecracker_cpu_seconds"`
	JailerEnabled         bool            `json:"jailer_enabled"`
	JailerUID             int             `json:"jailer_uid"`
	JailerGID             int             `json:"jailer_gid"`
	JailerChrootBaseDir   string          `json:"jailer_chroot_base_dir"`
	JailerNetNS           string          `json:"jailer_netns"`
	JailerNewPidNS        bool            `json:"jailer_new_pid_ns"`
	Ports                 []VMPortMetrics `json:"ports"`
	PortStrings           []string        `json:"port_strings"`
	PortsCount            int             `json:"ports_count"`
	MetricsPath           string          `json:"metrics_path"`
	MetricsBytes          int64           `json:"metrics_bytes"`
	ConsoleLogPath        string          `json:"console_log_path"`
	ConsoleLogBytes       int64           `json:"console_log_bytes"`
	FirecrackerLogPath    string          `json:"firecracker_log_path"`
	FirecrackerLogBytes   int64           `json:"firecracker_log_bytes"`
	SupervisorLogPath     string          `json:"supervisor_log_path"`
	SupervisorLogBytes    int64           `json:"supervisor_log_bytes"`
	LogBytesTotal         int64           `json:"log_bytes_total"`
	DirBytes              int64           `json:"dir_bytes"`
	CreatedAt             string          `json:"created_at"`
	StartedAt             string          `json:"started_at"`
	FinishedAt            string          `json:"finished_at"`
}

// VMNodeAggregate is per-state counts, allocation and usage totals
// over every VM, plus the per-VM list.
type VMNodeAggregate struct {
	Total                      int             `json:"total"`
	Created                    int             `json:"created"`
	Running                    int             `json:"running"`
	Paused                     int             `json:"paused"`
	Exited                     int             `json:"exited"`
	Other                      int             `json:"other"`
	AllocatedVCPUs             int             `json:"allocated_vcpus"`
	AllocatedMemoryMiB         int             `json:"allocated_memory_mib"`
	AllocatedMemoryBytes       int64           `json:"allocated_memory_bytes"`
	RunningVCPUs               int             `json:"running_vcpus"`
	RunningMemoryMiB           int             `json:"running_memory_mib"`
	RunningMemoryBytes         int64           `json:"running_memory_bytes"`
	PausedVCPUs                int             `json:"paused_vcpus"`
	PausedMemoryMiB            int             `json:"paused_memory_mib"`
	PausedMemoryBytes          int64           `json:"paused_memory_bytes"`
	FirecrackerRSSBytesTotal   int64           `json:"firecracker_rss_bytes_total"`
	FirecrackerCPUSecondsTotal float64         `json:"firecracker_cpu_seconds_total"`
	SupervisorRSSBytesTotal    int64           `json:"supervisor_rss_bytes_total"`
	SupervisorCPUSecondsTotal  float64         `json:"supervisor_cpu_seconds_total"`
	PortsTotal                 int             `json:"ports_total"`
	JailedCount                int             `json:"jailed_count"`
	JailedRunningCount         int             `json:"jailed_running_count"`
	MetricsBytesTotal          int64           `json:"metrics_bytes_total"`
	ConsoleLogBytesTotal       int64           `json:"console_log_bytes_total"`
	FirecrackerLogBytesTotal   int64           `json:"firecracker_log_bytes_total"`
	SupervisorLogBytesTotal    int64           `json:"supervisor_log_bytes_total"`
	LogBytesTotal              int64           `json:"log_bytes_total"`
	VMDirBytesTotal            int64           `json:"vm_dir_bytes_total"`
	List                       []VMNodeMetrics `json:"list"`
}

// JailerNodeMetrics is jailer binary presence plus jailed VM counts.
type JailerNodeMetrics struct {
	Present            bool   `json:"present"`
	Usable             bool   `json:"usable"`
	Path               string `json:"path"`
	Version            string `json:"version"`
	Reason             string `json:"reason"`
	ChrootBaseDir      string `json:"chroot_base_dir"`
	JailedCount        int    `json:"jailed_count"`
	JailedRunningCount int    `json:"jailed_running_count"`
}

// NodeNetworkMetrics is the koto bridge/taps and forwarding sysctls.
type NodeNetworkMetrics struct {
	BridgeName               string            `json:"bridge_name"`
	Bridge                   NetIfaceMetrics   `json:"bridge"`
	TapCount                 int               `json:"tap_count"`
	Taps                     []NetIfaceMetrics `json:"taps"`
	TapsTotals               NetTotals         `json:"taps_totals"`
	IPForward                bool              `json:"ip_forward"`
	IPForwardValue           int               `json:"ip_forward_value"`
	RouteLocalnet            bool              `json:"route_localnet"`
	RouteLocalnetValue       int               `json:"route_localnet_value"`
	BridgeRouteLocalnet      bool              `json:"bridge_route_localnet"`
	BridgeRouteLocalnetValue int               `json:"bridge_route_localnet_value"`
}

// StorageEntry is one top-level entry of the state dir.
type StorageEntry struct {
	Name    string  `json:"name"`
	Path    string  `json:"path"`
	Bytes   int64   `json:"bytes"`
	Files   int     `json:"files"`
	Percent float64 `json:"percent"`
}

// StorageMetrics is the state-dir size with a per-subdir breakdown.
type StorageMetrics struct {
	StateDir   string         `json:"state_dir"`
	TotalBytes int64          `json:"total_bytes"`
	Breakdown  []StorageEntry `json:"breakdown"`
}

func percentOf(part, total float64) float64 {
	if total <= 0 {
		return 0
	}
	return math.Round(part/total*100*100) / 100
}

func readFileString(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

// parseMeminfo parses /proc/meminfo content into MemoryMetrics.
func parseMeminfo(content string) MemoryMetrics {
	m := MemoryMetrics{MeminfoBytes: map[string]uint64{}}
	for _, line := range strings.Split(content, "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		if len(f) == 0 {
			continue
		}
		n, err := strconv.ParseUint(f[0], 10, 64)
		if err != nil {
			continue
		}
		// Fields with a unit are kB; unitless counters (HugePages_*)
		// are counts, kept out of the byte map.
		if len(f) >= 2 && f[1] == "kB" {
			m.MeminfoBytes[strings.TrimSpace(name)] = n * 1024
		}
	}
	get := func(k string) uint64 { return m.MeminfoBytes[k] }
	m.TotalBytes = get("MemTotal")
	m.FreeBytes = get("MemFree")
	m.AvailableBytes = get("MemAvailable")
	if m.TotalBytes > m.AvailableBytes {
		m.UsedBytes = m.TotalBytes - m.AvailableBytes
	}
	m.BuffersBytes = get("Buffers")
	m.CachedBytes = get("Cached")
	m.SharedBytes = get("Shmem")
	m.ActiveBytes = get("Active")
	m.InactiveBytes = get("Inactive")
	m.DirtyBytes = get("Dirty")
	m.WritebackBytes = get("Writeback")
	m.SlabBytes = get("Slab")
	m.SwapTotalBytes = get("SwapTotal")
	m.SwapFreeBytes = get("SwapFree")
	if m.SwapTotalBytes > m.SwapFreeBytes {
		m.SwapUsedBytes = m.SwapTotalBytes - m.SwapFreeBytes
	}
	t := float64(m.TotalBytes)
	m.UsedPercent = percentOf(float64(m.UsedBytes), t)
	m.FreePercent = percentOf(float64(m.FreeBytes), t)
	m.AvailablePercent = percentOf(float64(m.AvailableBytes), t)
	m.BuffersPercent = percentOf(float64(m.BuffersBytes), t)
	m.CachedPercent = percentOf(float64(m.CachedBytes), t)
	m.SwapUsedPercent = percentOf(float64(m.SwapUsedBytes), float64(m.SwapTotalBytes))
	m.SwapFreePercent = percentOf(float64(m.SwapFreeBytes), float64(m.SwapTotalBytes))
	return m
}

// parseLoadavg parses /proc/loadavg: load1 load5 load15 running/total lastpid.
func parseLoadavg(content string) (load1, load5, load15 float64, running, total, lastPID int) {
	f := strings.Fields(content)
	if len(f) >= 3 {
		load1, _ = strconv.ParseFloat(f[0], 64)
		load5, _ = strconv.ParseFloat(f[1], 64)
		load15, _ = strconv.ParseFloat(f[2], 64)
	}
	if len(f) >= 4 {
		r, t, ok := strings.Cut(f[3], "/")
		if ok {
			running, _ = strconv.Atoi(r)
			total, _ = strconv.Atoi(t)
		}
	}
	if len(f) >= 5 {
		lastPID, _ = strconv.Atoi(f[4])
	}
	return
}

// parseUptime parses /proc/uptime: uptime idle (seconds).
func parseUptime(content string) (uptime, idle float64) {
	f := strings.Fields(content)
	if len(f) >= 1 {
		uptime, _ = strconv.ParseFloat(f[0], 64)
	}
	if len(f) >= 2 {
		idle, _ = strconv.ParseFloat(f[1], 64)
	}
	return
}

const userHZ = 100.0 // Linux USER_HZ for /proc/stat tick accounting

func cpuTimesFromFields(f []string) CPUTimes {
	var v [10]uint64
	for i := 0; i < len(f) && i < len(v); i++ {
		v[i], _ = strconv.ParseUint(f[i], 10, 64)
	}
	t := CPUTimes{
		UserTicks: v[0], NiceTicks: v[1], SystemTicks: v[2], IdleTicks: v[3],
		IOWaitTicks: v[4], IRQTicks: v[5], SoftIRQTicks: v[6], StealTicks: v[7],
		GuestTicks: v[8], GuestNiceTicks: v[9],
	}
	t.TotalTicks = v[0] + v[1] + v[2] + v[3] + v[4] + v[5] + v[6] + v[7]
	sec := func(ticks uint64) float64 { return math.Round(float64(ticks)/userHZ*100) / 100 }
	t.UserSeconds, t.NiceSeconds, t.SystemSeconds, t.IdleSeconds = sec(v[0]), sec(v[1]), sec(v[2]), sec(v[3])
	t.IOWaitSeconds, t.IRQSeconds, t.SoftIRQSeconds, t.StealSeconds = sec(v[4]), sec(v[5]), sec(v[6]), sec(v[7])
	t.GuestSeconds, t.GuestNiceSeconds, t.TotalSeconds = sec(v[8]), sec(v[9]), sec(t.TotalTicks)
	tot := float64(t.TotalTicks)
	t.UserPercent = percentOf(float64(v[0]), tot)
	t.NicePercent = percentOf(float64(v[1]), tot)
	t.SystemPercent = percentOf(float64(v[2]), tot)
	t.IdlePercent = percentOf(float64(v[3]), tot)
	t.IOWaitPercent = percentOf(float64(v[4]), tot)
	t.IRQPercent = percentOf(float64(v[5]), tot)
	t.SoftIRQPercent = percentOf(float64(v[6]), tot)
	t.StealPercent = percentOf(float64(v[7]), tot)
	t.GuestPercent = percentOf(float64(v[8]), tot)
	t.GuestNicePercent = percentOf(float64(v[9]), tot)
	if t.TotalTicks > t.IdleTicks+t.IOWaitTicks {
		t.BusyPercent = percentOf(float64(t.TotalTicks-t.IdleTicks-t.IOWaitTicks), tot)
	}
	return t
}

// parseProcStat parses /proc/stat: aggregate + per-cpu times and counters.
func parseProcStat(content string) (agg CPUTimes, per []PerCPUMetrics, ctxt, intr, processes uint64, procsRunning, procsBlocked int, bootTime int64) {
	per = []PerCPUMetrics{}
	for _, line := range strings.Split(content, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		switch {
		case f[0] == "cpu":
			agg = cpuTimesFromFields(f[1:])
		case strings.HasPrefix(f[0], "cpu") && len(f[0]) > 3:
			idx, err := strconv.Atoi(f[0][3:])
			if err == nil {
				per = append(per, PerCPUMetrics{Name: f[0], Index: idx, Times: cpuTimesFromFields(f[1:])})
			}
		case f[0] == "ctxt" && len(f) >= 2:
			ctxt, _ = strconv.ParseUint(f[1], 10, 64)
		case f[0] == "intr" && len(f) >= 2:
			intr, _ = strconv.ParseUint(f[1], 10, 64)
		case f[0] == "processes" && len(f) >= 2:
			processes, _ = strconv.ParseUint(f[1], 10, 64)
		case f[0] == "procs_running" && len(f) >= 2:
			procsRunning, _ = strconv.Atoi(f[1])
		case f[0] == "procs_blocked" && len(f) >= 2:
			procsBlocked, _ = strconv.Atoi(f[1])
		case f[0] == "btime" && len(f) >= 2:
			bootTime, _ = strconv.ParseInt(f[1], 10, 64)
		}
	}
	sort.Slice(per, func(a, b int) bool { return per[a].Index < per[b].Index })
	return
}

// parseNetDev parses /proc/net/dev content, sorted by interface name.
func parseNetDev(content string) []NetIfaceMetrics {
	out := []NetIfaceMetrics{}
	for _, line := range strings.Split(content, "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		f := strings.Fields(rest)
		if name == "" || len(f) < 16 {
			continue
		}
		var v [16]uint64
		valid := true
		for i := 0; i < 16; i++ {
			n, err := strconv.ParseUint(f[i], 10, 64)
			if err != nil {
				valid = false
				break
			}
			v[i] = n
		}
		if !valid {
			continue
		}
		out = append(out, NetIfaceMetrics{
			Name: name, Present: true,
			RxBytes: v[0], RxPackets: v[1], RxErrors: v[2], RxDrops: v[3],
			RxFifo: v[4], RxFrame: v[5], RxCompressed: v[6], RxMulticast: v[7],
			TxBytes: v[8], TxPackets: v[9], TxErrors: v[10], TxDrops: v[11],
			TxFifo: v[12], TxCollisions: v[13], TxCarrier: v[14], TxCompressed: v[15],
		})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

func netTotals(ifaces []NetIfaceMetrics) NetTotals {
	var t NetTotals
	for _, n := range ifaces {
		t.RxBytes += n.RxBytes
		t.RxPackets += n.RxPackets
		t.RxErrors += n.RxErrors
		t.RxDrops += n.RxDrops
		t.RxFifo += n.RxFifo
		t.RxFrame += n.RxFrame
		t.RxCompressed += n.RxCompressed
		t.RxMulticast += n.RxMulticast
		t.TxBytes += n.TxBytes
		t.TxPackets += n.TxPackets
		t.TxErrors += n.TxErrors
		t.TxDrops += n.TxDrops
		t.TxFifo += n.TxFifo
		t.TxCollisions += n.TxCollisions
		t.TxCarrier += n.TxCarrier
		t.TxCompressed += n.TxCompressed
	}
	return t
}

// parsePIDStat parses /proc/<pid>/stat: RSS bytes and CPU seconds
// (utime+stime). comm may contain spaces/parens, so fields are taken
// after the last ')'.
func parsePIDStat(content string, pageSize int64) (rssBytes int64, cpuSeconds float64, ok bool) {
	i := strings.LastIndex(content, ")")
	if i < 0 {
		return 0, 0, false
	}
	// Fields after comm start at field 3 (state); utime is field 14,
	// stime 15, rss (pages) 24.
	f := strings.Fields(content[i+1:])
	if len(f) < 22 {
		return 0, 0, false
	}
	utime, err1 := strconv.ParseUint(f[11], 10, 64)
	stime, err2 := strconv.ParseUint(f[12], 10, 64)
	rssPages, err3 := strconv.ParseInt(f[21], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return 0, 0, false
	}
	if rssPages > 0 {
		rssBytes = rssPages * pageSize
	}
	cpuSeconds = math.Round(float64(utime+stime)/userHZ*100) / 100
	return rssBytes, cpuSeconds, true
}

func processUsage(pid int) (rssBytes int64, cpuSeconds float64, present bool) {
	if pid <= 0 {
		return 0, 0, false
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, 0, false
	}
	rss, cpu, ok := parsePIDStat(string(b), int64(os.Getpagesize()))
	return rss, cpu, ok
}

// parseSysctlInt parses a /proc/sys integer file ("1\n" -> 1).
func parseSysctlInt(content string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(content))
	return n
}

func fileSize(path string) int64 {
	if st, err := os.Stat(path); err == nil && !st.IsDir() {
		return st.Size()
	}
	return 0
}

func collectDisk(path string) DiskMetrics {
	d := DiskMetrics{Path: path}
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return d
	}
	d.BlockSize = st.Bsize
	d.BlocksTotal = st.Blocks
	d.BlocksFree = st.Bfree
	d.BlocksAvailable = st.Bavail
	d.TotalBytes = int64(st.Blocks) * st.Bsize
	d.FreeBytes = int64(st.Bfree) * st.Bsize
	d.AvailableBytes = int64(st.Bavail) * st.Bsize
	d.UsedBytes = d.TotalBytes - d.FreeBytes
	t := float64(d.TotalBytes)
	d.UsedPercent = percentOf(float64(d.UsedBytes), t)
	d.FreePercent = percentOf(float64(d.FreeBytes), t)
	d.AvailablePercent = percentOf(float64(d.AvailableBytes), t)
	d.InodesTotal = st.Files
	d.InodesFree = st.Ffree
	if st.Files > st.Ffree {
		d.InodesUsed = st.Files - st.Ffree
	}
	d.InodesUsedPercent = percentOf(float64(d.InodesUsed), float64(d.InodesTotal))
	d.InodesFreePercent = percentOf(float64(d.InodesFree), float64(d.InodesTotal))
	return d
}

// collectStorage walks the state dir once, charging allocated bytes
// (hardlinks once, like util.DirSize) to each top-level entry.
func collectStorage(root string) StorageMetrics {
	s := StorageMetrics{StateDir: root, Breakdown: []StorageEntry{}}
	byName := map[string]*StorageEntry{}
	seen := map[[2]uint64]bool{}
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		var size int64
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			key := [2]uint64{uint64(st.Dev), st.Ino}
			if seen[key] {
				return nil
			}
			seen[key] = true
			size = st.Blocks * 512
		} else {
			size = info.Size()
		}
		rel, rerr := filepath.Rel(root, p)
		name := "(files)"
		if rerr == nil {
			if parts := strings.Split(rel, string(filepath.Separator)); len(parts) > 1 {
				name = parts[0]
			}
		}
		e, ok := byName[name]
		if !ok {
			path := root
			if name != "(files)" {
				path = filepath.Join(root, name)
			}
			e = &StorageEntry{Name: name, Path: path}
			byName[name] = e
		}
		e.Bytes += size
		e.Files++
		s.TotalBytes += size
		return nil
	})
	// Keep known subdirs visible at zero when the state dir is fresh.
	for _, name := range []string{"images", "vms", "volumes", "networks", "network-groups", "kernels", "profiles", "jailer", "blobs", "tmp"} {
		if _, ok := byName[name]; !ok && util.FileExists(filepath.Join(root, name)) {
			byName[name] = &StorageEntry{Name: name, Path: filepath.Join(root, name)}
		}
	}
	for _, e := range byName {
		e.Percent = percentOf(float64(e.Bytes), float64(s.TotalBytes))
		s.Breakdown = append(s.Breakdown, *e)
	}
	sort.Slice(s.Breakdown, func(a, b int) bool {
		if s.Breakdown[a].Bytes != s.Breakdown[b].Bytes {
			return s.Breakdown[a].Bytes > s.Breakdown[b].Bytes
		}
		return s.Breakdown[a].Name < s.Breakdown[b].Name
	})
	return s
}

func collectVMs() VMNodeAggregate {
	agg := VMNodeAggregate{List: []VMNodeMetrics{}}
	for _, v := range vm.List() {
		m := VMNodeMetrics{
			Name: v.Name, State: v.State, Image: v.Image, Network: v.Network,
			GuestIP: v.IP, MAC: v.MAC, TapName: v.TapName(),
			VCPUs: v.CPUs, MemoryMiB: v.MemoryMiB, MemoryBytes: int64(v.MemoryMiB) * 1024 * 1024,
			PID: v.PID, SupervisorPID: v.PID, FirecrackerPID: v.FCPID,
			Ports: []VMPortMetrics{}, PortStrings: []string{},
			MetricsPath: vm.MetricsPathOf(v), ConsoleLogPath: vm.ConsolePath(v.Name),
			FirecrackerLogPath: vm.LogPath(v.Name), SupervisorLogPath: vm.SupLogPath(v.Name),
			CreatedAt: v.CreatedAt, StartedAt: v.StartedAt, FinishedAt: v.FinishedAt,
		}
		m.SupervisorRSSBytes, m.SupervisorCPUSeconds, m.SupervisorPresent = processUsage(v.PID)
		m.FirecrackerRSSBytes, m.FirecrackerCPUSeconds, m.FirecrackerPresent = processUsage(v.FCPID)
		if v.Jailer != nil {
			m.JailerEnabled = v.Jailer.Enabled
			m.JailerUID = v.Jailer.UID
			m.JailerGID = v.Jailer.GID
			m.JailerChrootBaseDir = v.Jailer.ChrootBaseDir
			m.JailerNetNS = v.Jailer.NetNS
			m.JailerNewPidNS = v.Jailer.NewPidNS
		}
		for _, p := range v.Ports {
			m.Ports = append(m.Ports, VMPortMetrics{HostIP: p.HostIP, Host: p.Host, Guest: p.Guest, Proto: p.Proto, String: p.String()})
			m.PortStrings = append(m.PortStrings, p.String())
		}
		m.PortsCount = len(m.Ports)
		m.MetricsBytes = fileSize(m.MetricsPath)
		m.ConsoleLogBytes = fileSize(m.ConsoleLogPath)
		m.FirecrackerLogBytes = fileSize(m.FirecrackerLogPath)
		m.SupervisorLogBytes = fileSize(m.SupervisorLogPath)
		m.LogBytesTotal = m.ConsoleLogBytes + m.FirecrackerLogBytes + m.SupervisorLogBytes
		m.DirBytes = util.DirSize(vm.Dir(v.Name))

		agg.Total++
		switch v.State {
		case "starting":
			agg.Created++ // in-flight start counts with created until running
		case "created":
			agg.Created++
		case "running":
			agg.Running++
			agg.RunningVCPUs += v.CPUs
			agg.RunningMemoryMiB += v.MemoryMiB
			agg.RunningMemoryBytes += m.MemoryBytes
		case "paused":
			agg.Paused++
			agg.PausedVCPUs += v.CPUs
			agg.PausedMemoryMiB += v.MemoryMiB
			agg.PausedMemoryBytes += m.MemoryBytes
		case "exited":
			agg.Exited++
		default:
			agg.Other++
		}
		agg.AllocatedVCPUs += v.CPUs
		agg.AllocatedMemoryMiB += v.MemoryMiB
		agg.AllocatedMemoryBytes += m.MemoryBytes
		agg.FirecrackerRSSBytesTotal += m.FirecrackerRSSBytes
		agg.FirecrackerCPUSecondsTotal += m.FirecrackerCPUSeconds
		agg.SupervisorRSSBytesTotal += m.SupervisorRSSBytes
		agg.SupervisorCPUSecondsTotal += m.SupervisorCPUSeconds
		agg.PortsTotal += m.PortsCount
		if m.JailerEnabled {
			agg.JailedCount++
			if v.State == "running" || v.State == "paused" {
				agg.JailedRunningCount++
			}
		}
		agg.MetricsBytesTotal += m.MetricsBytes
		agg.ConsoleLogBytesTotal += m.ConsoleLogBytes
		agg.FirecrackerLogBytesTotal += m.FirecrackerLogBytes
		agg.SupervisorLogBytesTotal += m.SupervisorLogBytes
		agg.LogBytesTotal += m.LogBytesTotal
		agg.VMDirBytesTotal += m.DirBytes
		agg.List = append(agg.List, m)
	}
	agg.FirecrackerCPUSecondsTotal = math.Round(agg.FirecrackerCPUSecondsTotal*100) / 100
	agg.SupervisorCPUSecondsTotal = math.Round(agg.SupervisorCPUSecondsTotal*100) / 100
	return agg
}

// CollectNodeMetrics gathers the full local node metrics report.
// requested is the optional NAME from `metrics node NAME` ("" for the
// local node spellings); it is echoed, never faked as a remote node.
func CollectNodeMetrics(requested string) NodeMetrics {
	now := time.Now().UTC()
	hostname, _ := os.Hostname()
	kvmRW := false
	if f, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0); err == nil {
		f.Close()
		kvmRW = true
	}
	fcVer := fc.Version()
	m := NodeMetrics{
		Hostname: hostname, RequestedNode: requested,
		Role: "standalone", Cluster: "none (cluster joins in v1.1)",
		OS: runtime.GOOS, Arch: runtime.GOARCH,
		KernelRelease:     strings.TrimSpace(readFileString("/proc/sys/kernel/osrelease")),
		CollectedAt:       now.Format(time.RFC3339),
		CollectedAtUnix:   now.Unix(),
		KVM:               util.FileExists("/dev/kvm"),
		KVMReadWrite:      kvmRW,
		Firecracker:       fcVer,
		FirecrackerTarget: fc.TargetVersion,
		FirecrackerFound:  fcVer != "",
		Kernel:            config.KernelPath(),
		KernelPresent:     util.FileExists(config.KernelPath()),
		Images:            len(image.ListImages()),
		Volumes:           len(volume.List()),
		Networks:          len(network.List()),
	}
	if m.Firecracker == "" {
		m.Firecracker = "not installed"
	}

	mem := parseMeminfo(readFileString("/proc/meminfo"))
	load1, load5, load15, running, total, lastPID := parseLoadavg(readFileString("/proc/loadavg"))
	uptime, idle := parseUptime(readFileString("/proc/uptime"))
	aggTimes, perCPU, ctxt, intr, created, procsRunning, procsBlocked, bootTime := parseProcStat(readFileString("/proc/stat"))
	cpus := runtime.NumCPU()
	if len(perCPU) > 0 {
		cpus = len(perCPU)
	}
	perCPUOf := func(load float64) float64 {
		if cpus == 0 {
			return 0
		}
		return math.Round(load/float64(cpus)*10000) / 10000
	}
	ifaces := parseNetDev(readFileString("/proc/net/dev"))
	m.Host = HostMetrics{
		CPUs:   cpus,
		Memory: mem,
		CPU: CPUMetrics{
			Count: cpus, Load1: load1, Load5: load5, Load15: load15,
			Load1PerCPU: perCPUOf(load1), Load5PerCPU: perCPUOf(load5), Load15PerCPU: perCPUOf(load15),
			UptimeSeconds: uptime, IdleSeconds: idle, Times: aggTimes, PerCPU: perCPU,
			ContextSwitches: ctxt, Interrupts: intr, BootTimeUnix: bootTime,
		},
		Processes: ProcessMetrics{
			Running: running, Total: total, LastPID: lastPID,
			CreatedTotal: created, ProcsRunning: procsRunning, ProcsBlocked: procsBlocked,
		},
		Disk:    collectDisk(state.Home()),
		Network: NetworkMetrics{InterfaceCount: len(ifaces), Interfaces: ifaces, Totals: netTotals(ifaces)},
	}

	m.VMs = collectVMs()

	probe := jailer.Probe()
	m.Jailer = JailerNodeMetrics{
		Present: probe.Path != "", Usable: probe.Usable, Path: probe.Path,
		Version: probe.Version, Reason: probe.Reason,
		ChrootBaseDir:      state.StatePath("jailer"),
		JailedCount:        m.VMs.JailedCount,
		JailedRunningCount: m.VMs.JailedRunningCount,
	}

	bridgeName := network.BridgeNameFor("default")
	nn := NodeNetworkMetrics{
		BridgeName: bridgeName,
		Bridge:     NetIfaceMetrics{Name: bridgeName},
		Taps:       []NetIfaceMetrics{},
	}
	for _, n := range ifaces {
		if n.Name == bridgeName {
			nn.Bridge = n
		}
		if strings.HasPrefix(n.Name, "kt-") || strings.HasPrefix(n.Name, "tap") {
			nn.Taps = append(nn.Taps, n)
		}
	}
	nn.TapCount = len(nn.Taps)
	nn.TapsTotals = netTotals(nn.Taps)
	nn.IPForwardValue = parseSysctlInt(readFileString("/proc/sys/net/ipv4/ip_forward"))
	nn.IPForward = nn.IPForwardValue != 0
	nn.RouteLocalnetValue = parseSysctlInt(readFileString("/proc/sys/net/ipv4/conf/all/route_localnet"))
	nn.RouteLocalnet = nn.RouteLocalnetValue != 0
	nn.BridgeRouteLocalnetValue = parseSysctlInt(readFileString("/proc/sys/net/ipv4/conf/" + bridgeName + "/route_localnet"))
	nn.BridgeRouteLocalnet = nn.BridgeRouteLocalnetValue != 0
	m.Network = nn

	m.Storage = collectStorage(state.Home())
	return m
}

func bytesHuman(b int64) string {
	return fmt.Sprintf("%s (%d bytes)", util.HumanSize(b), b)
}

func printCPUTimes(label string, t CPUTimes) {
	util.Outf("  %s total_ticks=%d total_seconds=%.2f busy_percent=%.2f%%", label, t.TotalTicks, t.TotalSeconds, t.BusyPercent)
	util.Outf("    user ticks=%d seconds=%.2f percent=%.2f%%  nice ticks=%d seconds=%.2f percent=%.2f%%", t.UserTicks, t.UserSeconds, t.UserPercent, t.NiceTicks, t.NiceSeconds, t.NicePercent)
	util.Outf("    system ticks=%d seconds=%.2f percent=%.2f%%  idle ticks=%d seconds=%.2f percent=%.2f%%", t.SystemTicks, t.SystemSeconds, t.SystemPercent, t.IdleTicks, t.IdleSeconds, t.IdlePercent)
	util.Outf("    iowait ticks=%d seconds=%.2f percent=%.2f%%  irq ticks=%d seconds=%.2f percent=%.2f%%", t.IOWaitTicks, t.IOWaitSeconds, t.IOWaitPercent, t.IRQTicks, t.IRQSeconds, t.IRQPercent)
	util.Outf("    softirq ticks=%d seconds=%.2f percent=%.2f%%  steal ticks=%d seconds=%.2f percent=%.2f%%", t.SoftIRQTicks, t.SoftIRQSeconds, t.SoftIRQPercent, t.StealTicks, t.StealSeconds, t.StealPercent)
	util.Outf("    guest ticks=%d seconds=%.2f percent=%.2f%%  guest_nice ticks=%d seconds=%.2f percent=%.2f%%", t.GuestTicks, t.GuestSeconds, t.GuestPercent, t.GuestNiceTicks, t.GuestNiceSeconds, t.GuestNicePercent)
}

func printNetIface(n NetIfaceMetrics) {
	util.Outf("  %s present=%v rx_bytes=%d rx_packets=%d rx_errors=%d rx_drops=%d rx_fifo=%d rx_frame=%d rx_compressed=%d rx_multicast=%d", n.Name, n.Present, n.RxBytes, n.RxPackets, n.RxErrors, n.RxDrops, n.RxFifo, n.RxFrame, n.RxCompressed, n.RxMulticast)
	util.Outf("  %s tx_bytes=%d tx_packets=%d tx_errors=%d tx_drops=%d tx_fifo=%d tx_collisions=%d tx_carrier=%d tx_compressed=%d", n.Name, n.TxBytes, n.TxPackets, n.TxErrors, n.TxDrops, n.TxFifo, n.TxCollisions, n.TxCarrier, n.TxCompressed)
}

func printNetTotals(label string, t NetTotals) {
	util.Outf("  %s rx_bytes=%d rx_packets=%d rx_errors=%d rx_drops=%d rx_fifo=%d rx_frame=%d rx_compressed=%d rx_multicast=%d", label, t.RxBytes, t.RxPackets, t.RxErrors, t.RxDrops, t.RxFifo, t.RxFrame, t.RxCompressed, t.RxMulticast)
	util.Outf("  %s tx_bytes=%d tx_packets=%d tx_errors=%d tx_drops=%d tx_fifo=%d tx_collisions=%d tx_carrier=%d tx_compressed=%d", label, t.TxBytes, t.TxPackets, t.TxErrors, t.TxDrops, t.TxFifo, t.TxCollisions, t.TxCarrier, t.TxCompressed)
}

// PrintNodeMetrics renders every field of m, grouped. It is the human
// form of node detail / node metrics / metrics host / metrics node:
// nothing in the JSON form is omitted here.
func PrintNodeMetrics(m NodeMetrics) {
	util.Outf("Node")
	util.Outf("  hostname=%s requested_node=%s role=%s cluster=%s", m.Hostname, m.RequestedNode, m.Role, m.Cluster)
	util.Outf("  os=%s arch=%s kernel_release=%s collected_at=%s collected_at_unix=%d", m.OS, m.Arch, m.KernelRelease, m.CollectedAt, m.CollectedAtUnix)
	util.Outf("  kvm=%v kvm_read_write=%v", m.KVM, m.KVMReadWrite)
	util.Outf("  firecracker=%s firecracker_target=%s firecracker_present=%v", m.Firecracker, m.FirecrackerTarget, m.FirecrackerFound)
	util.Outf("  kernel=%s kernel_present=%v", m.Kernel, m.KernelPresent)
	util.Outf("  images=%d volumes=%d networks=%d", m.Images, m.Volumes, m.Networks)

	util.Outf("Host CPU")
	c := m.Host.CPU
	util.Outf("  cpus=%d count=%d load1=%.2f load5=%.2f load15=%.2f load1_per_cpu=%.4f load5_per_cpu=%.4f load15_per_cpu=%.4f", m.Host.CPUs, c.Count, c.Load1, c.Load5, c.Load15, c.Load1PerCPU, c.Load5PerCPU, c.Load15PerCPU)
	util.Outf("  uptime_seconds=%.2f idle_seconds=%.2f context_switches=%d interrupts=%d boot_time_unix=%d", c.UptimeSeconds, c.IdleSeconds, c.ContextSwitches, c.Interrupts, c.BootTimeUnix)
	printCPUTimes("cpu", c.Times)
	for _, p := range c.PerCPU {
		printCPUTimes(fmt.Sprintf("%s index=%d", p.Name, p.Index), p.Times)
	}

	util.Outf("Host memory")
	mem := m.Host.Memory
	util.Outf("  total=%s free=%s (%.2f%%) available=%s (%.2f%%) used=%s (%.2f%%)", bytesHuman(int64(mem.TotalBytes)), bytesHuman(int64(mem.FreeBytes)), mem.FreePercent, bytesHuman(int64(mem.AvailableBytes)), mem.AvailablePercent, bytesHuman(int64(mem.UsedBytes)), mem.UsedPercent)
	util.Outf("  buffers=%s (%.2f%%) cached=%s (%.2f%%) shared=%s active=%s inactive=%s", bytesHuman(int64(mem.BuffersBytes)), mem.BuffersPercent, bytesHuman(int64(mem.CachedBytes)), mem.CachedPercent, bytesHuman(int64(mem.SharedBytes)), bytesHuman(int64(mem.ActiveBytes)), bytesHuman(int64(mem.InactiveBytes)))
	util.Outf("  dirty=%s writeback=%s slab=%s", bytesHuman(int64(mem.DirtyBytes)), bytesHuman(int64(mem.WritebackBytes)), bytesHuman(int64(mem.SlabBytes)))
	util.Outf("  swap_total=%s swap_free=%s (%.2f%%) swap_used=%s (%.2f%%)", bytesHuman(int64(mem.SwapTotalBytes)), bytesHuman(int64(mem.SwapFreeBytes)), mem.SwapFreePercent, bytesHuman(int64(mem.SwapUsedBytes)), mem.SwapUsedPercent)
	keys := make([]string, 0, len(mem.MeminfoBytes))
	for k := range mem.MeminfoBytes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		util.Outf("  meminfo %s=%d bytes", k, mem.MeminfoBytes[k])
	}

	util.Outf("Host processes")
	p := m.Host.Processes
	util.Outf("  running=%d total=%d last_pid=%d created_total=%d procs_running=%d procs_blocked=%d", p.Running, p.Total, p.LastPID, p.CreatedTotal, p.ProcsRunning, p.ProcsBlocked)

	util.Outf("Host disk (state filesystem)")
	d := m.Host.Disk
	util.Outf("  path=%s total=%s free=%s (%.2f%%) available=%s (%.2f%%) used=%s (%.2f%%)", d.Path, bytesHuman(d.TotalBytes), bytesHuman(d.FreeBytes), d.FreePercent, bytesHuman(d.AvailableBytes), d.AvailablePercent, bytesHuman(d.UsedBytes), d.UsedPercent)
	util.Outf("  block_size=%d blocks_total=%d blocks_free=%d blocks_available=%d", d.BlockSize, d.BlocksTotal, d.BlocksFree, d.BlocksAvailable)
	util.Outf("  inodes_total=%d inodes_free=%d (%.2f%%) inodes_used=%d (%.2f%%)", d.InodesTotal, d.InodesFree, d.InodesFreePercent, d.InodesUsed, d.InodesUsedPercent)

	util.Outf("Host network interfaces")
	util.Outf("  interface_count=%d", m.Host.Network.InterfaceCount)
	for _, n := range m.Host.Network.Interfaces {
		printNetIface(n)
	}
	printNetTotals("totals", m.Host.Network.Totals)

	util.Outf("VMs")
	a := m.VMs
	util.Outf("  total=%d created=%d running=%d paused=%d exited=%d other=%d", a.Total, a.Created, a.Running, a.Paused, a.Exited, a.Other)
	util.Outf("  allocated_vcpus=%d allocated_memory_mib=%d allocated_memory=%s", a.AllocatedVCPUs, a.AllocatedMemoryMiB, bytesHuman(a.AllocatedMemoryBytes))
	util.Outf("  running_vcpus=%d running_memory_mib=%d running_memory=%s paused_vcpus=%d paused_memory_mib=%d paused_memory=%s", a.RunningVCPUs, a.RunningMemoryMiB, bytesHuman(a.RunningMemoryBytes), a.PausedVCPUs, a.PausedMemoryMiB, bytesHuman(a.PausedMemoryBytes))
	util.Outf("  firecracker_rss_total=%s firecracker_cpu_seconds_total=%.2f supervisor_rss_total=%s supervisor_cpu_seconds_total=%.2f", bytesHuman(a.FirecrackerRSSBytesTotal), a.FirecrackerCPUSecondsTotal, bytesHuman(a.SupervisorRSSBytesTotal), a.SupervisorCPUSecondsTotal)
	util.Outf("  ports_total=%d jailed_count=%d jailed_running_count=%d", a.PortsTotal, a.JailedCount, a.JailedRunningCount)
	util.Outf("  metrics_bytes_total=%d console_log_bytes_total=%d firecracker_log_bytes_total=%d supervisor_log_bytes_total=%d log_bytes_total=%d vm_dir_bytes_total=%d", a.MetricsBytesTotal, a.ConsoleLogBytesTotal, a.FirecrackerLogBytesTotal, a.SupervisorLogBytesTotal, a.LogBytesTotal, a.VMDirBytesTotal)
	for _, v := range a.List {
		util.Outf("  vm %s state=%s image=%s network=%s guest_ip=%s mac=%s tap=%s", v.Name, v.State, v.Image, v.Network, v.GuestIP, v.MAC, v.TapName)
		util.Outf("    vcpus=%d memory_mib=%d memory=%s pid=%d supervisor_pid=%d firecracker_pid=%d", v.VCPUs, v.MemoryMiB, bytesHuman(v.MemoryBytes), v.PID, v.SupervisorPID, v.FirecrackerPID)
		util.Outf("    supervisor_process_present=%v supervisor_rss=%s supervisor_cpu_seconds=%.2f firecracker_process_present=%v firecracker_rss=%s firecracker_cpu_seconds=%.2f", v.SupervisorPresent, bytesHuman(v.SupervisorRSSBytes), v.SupervisorCPUSeconds, v.FirecrackerPresent, bytesHuman(v.FirecrackerRSSBytes), v.FirecrackerCPUSeconds)
		util.Outf("    jailer_enabled=%v jailer_uid=%d jailer_gid=%d jailer_chroot_base_dir=%s jailer_netns=%s jailer_new_pid_ns=%v", v.JailerEnabled, v.JailerUID, v.JailerGID, v.JailerChrootBaseDir, v.JailerNetNS, v.JailerNewPidNS)
		util.Outf("    ports_count=%d ports=%s", v.PortsCount, strings.Join(v.PortStrings, ","))
		for _, port := range v.Ports {
			util.Outf("    port host_ip=%s host=%d guest=%d proto=%s string=%s", port.HostIP, port.Host, port.Guest, port.Proto, port.String)
		}
		util.Outf("    metrics_path=%s metrics_bytes=%d console_log_path=%s console_log_bytes=%d", v.MetricsPath, v.MetricsBytes, v.ConsoleLogPath, v.ConsoleLogBytes)
		util.Outf("    firecracker_log_path=%s firecracker_log_bytes=%d supervisor_log_path=%s supervisor_log_bytes=%d log_bytes_total=%d dir_bytes=%d", v.FirecrackerLogPath, v.FirecrackerLogBytes, v.SupervisorLogPath, v.SupervisorLogBytes, v.LogBytesTotal, v.DirBytes)
		util.Outf("    created_at=%s started_at=%s finished_at=%s", v.CreatedAt, v.StartedAt, v.FinishedAt)
	}

	util.Outf("Jailer")
	j := m.Jailer
	util.Outf("  present=%v usable=%v path=%s version=%s reason=%s chroot_base_dir=%s jailed_count=%d jailed_running_count=%d", j.Present, j.Usable, j.Path, j.Version, j.Reason, j.ChrootBaseDir, j.JailedCount, j.JailedRunningCount)

	util.Outf("Bridge, taps and forwarding")
	n := m.Network
	util.Outf("  bridge_name=%s tap_count=%d ip_forward=%v ip_forward_value=%d route_localnet=%v route_localnet_value=%d bridge_route_localnet=%v bridge_route_localnet_value=%d", n.BridgeName, n.TapCount, n.IPForward, n.IPForwardValue, n.RouteLocalnet, n.RouteLocalnetValue, n.BridgeRouteLocalnet, n.BridgeRouteLocalnetValue)
	printNetIface(n.Bridge)
	for _, tap := range n.Taps {
		printNetIface(tap)
	}
	printNetTotals("taps_totals", n.TapsTotals)

	util.Outf("Storage")
	util.Outf("  state_dir=%s total=%s", m.Storage.StateDir, bytesHuman(m.Storage.TotalBytes))
	for _, e := range m.Storage.Breakdown {
		util.Outf("  %s path=%s bytes=%d (%s) files=%d percent=%.2f%%", e.Name, e.Path, e.Bytes, util.HumanSize(e.Bytes), e.Files, e.Percent)
	}
}

func printNodeMetricsJSON(m NodeMetrics) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}

// parseJSONOutputFlags handles --json / -o json shared by the node
// and metrics spellings. usage is the central help string.
func parseJSONOutputFlags(rest []string, usage string) (args []string, asJSON bool, err error) {
	var output string
	fs := cli.NewFlags()
	fs.Bool("json", &asJSON)
	fs.Str("o,output", &output)
	args, err = fs.Parse(rest, usage)
	if err != nil {
		return nil, false, err
	}
	if output == "json" {
		asJSON = true
	} else if output != "" && output != "table" && output != "wide" {
		return nil, false, errs.Fail(errs.ExitUsage, "invalid -o/--output %q (want table or json)", output)
	}
	return args, asJSON, nil
}

// NodeMetricsCmd implements the node-metrics spelling.
func NodeMetricsCmd(rest []string) error {
	args, asJSON, err := parseJSONOutputFlags(rest, cli.UsageNodeMetrics)
	if err != nil {
		return err
	}
	if len(args) != 0 {
		return errs.Fail(errs.ExitUsage, "%s", cli.UsageNodeMetrics)
	}
	m := CollectNodeMetrics("")
	if asJSON {
		return printNodeMetricsJSON(m)
	}
	PrintNodeMetrics(m)
	return nil
}

// MetricsHostCmd implements the metrics-host spelling: the full rich
// node report (host section included), human grouped or --json.
func MetricsHostCmd(rest []string) error {
	args, asJSON, err := parseJSONOutputFlags(rest, cli.UsageMetricsHost)
	if err != nil {
		return err
	}
	if len(args) != 0 {
		return errs.Fail(errs.ExitUsage, "%s", cli.UsageMetricsHost)
	}
	m := CollectNodeMetrics("")
	if asJSON {
		return printNodeMetricsJSON(m)
	}
	PrintNodeMetrics(m)
	return nil
}

// MetricsNodeCmd implements the metrics-node spelling. NAME is
// optional (the old required-NAME form keeps working); a given NAME is
// echoed as requested_node alongside the local hostname.
func MetricsNodeCmd(rest []string) error {
	args, asJSON, err := parseJSONOutputFlags(rest, cli.UsageMetricsNode)
	if err != nil {
		return err
	}
	if len(args) > 1 {
		return errs.Fail(errs.ExitUsage, "%s", cli.UsageMetricsNode)
	}
	requested := ""
	if len(args) == 1 {
		requested = args[0]
	}
	m := CollectNodeMetrics(requested)
	if asJSON {
		return printNodeMetricsJSON(m)
	}
	PrintNodeMetrics(m)
	return nil
}

// Node log tail bounds: per VM, capped lines and capped line length.
const (
	nodeLogsDefaultTail = 50
	nodeLogsMaxTail     = 1000
	nodeLogsMaxLine     = 4096
)

// readTailLines returns the last n lines of path, reading only a
// capped tail window of the file. Lines are truncated to
// nodeLogsMaxLine bytes.
func readTailLines(path string, n int) []string {
	if n <= 0 {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	window := int64(n) * nodeLogsMaxLine
	if window < 64*1024 {
		window = 64 * 1024
	}
	if window > 8*1024*1024 {
		window = 8 * 1024 * 1024
	}
	start := st.Size() - window
	if start < 0 {
		start = 0
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return nil
	}
	text := string(b)
	if start > 0 {
		// Drop the partial first line of the window.
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			text = text[i+1:]
		} else {
			return nil
		}
	}
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	for i, l := range lines {
		l = strings.TrimSuffix(l, "\r")
		if len(l) > nodeLogsMaxLine {
			l = l[:nodeLogsMaxLine] + "…[truncated]"
		}
		lines[i] = l
	}
	return lines
}

// nodeLogLines returns the prefixed console-log tail of every VM:
// "[vm-name] line", at most tail lines per VM (capped).
func nodeLogLines(tail int) []string {
	if tail > nodeLogsMaxTail {
		tail = nodeLogsMaxTail
	}
	var out []string
	for _, v := range vm.List() {
		for _, line := range readTailLines(vm.ConsolePath(v.Name), tail) {
			out = append(out, "["+v.Name+"] "+line)
		}
	}
	return out
}

// NodeLogsCmd implements the node-logs spelling.
func NodeLogsCmd(rest []string) error {
	tail := nodeLogsDefaultTail
	fs := cli.NewFlags()
	fs.Int("tail", &tail)
	args, err := fs.Parse(rest, cli.UsageNodeLogs)
	if err != nil {
		return err
	}
	if len(args) != 0 {
		return errs.Fail(errs.ExitUsage, "%s", cli.UsageNodeLogs)
	}
	if tail < 0 {
		return errs.Fail(errs.ExitUsage, "invalid --tail %d (a non-negative number, capped at %d per VM)", tail, nodeLogsMaxTail)
	}
	if tail > nodeLogsMaxTail {
		util.Logf("note: --tail capped at %d lines per VM", nodeLogsMaxTail)
		tail = nodeLogsMaxTail
	}
	for _, line := range nodeLogLines(tail) {
		util.Outf("%s", line)
	}
	return nil
}
