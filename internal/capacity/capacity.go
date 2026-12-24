// Package capacity is the host capacity model: what the host has,
// what VM records have allocated, and whether one more VM fits.
// It is pure arithmetic over plain structs so admission, doctor,
// metrics, the node-agent heartbeat and the scheduler all share one
// model. See docs/SCALE.md for the math and the ceilings.
package capacity

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// Host is the physical (or VM) host koto runs on.
type Host struct {
	CPUs         int   `json:"cpus"`
	MemTotalMiB  int64 `json:"mem_total_mib"`
	MemAvailMiB  int64 `json:"mem_available_mib"`
	DiskTotalMiB int64 `json:"disk_total_mib,omitempty"`
	DiskFreeMiB  int64 `json:"disk_free_mib,omitempty"`
}

// Usage is one VM record's allocation. Exited VMs hold no allocation:
// their guest RAM is gone even though the record remains.
type Usage struct {
	Name      string
	CPUs      int
	MemoryMiB int
	State     string // created|running|paused|hibernated|exited
}

// Allocated sums the allocation of every resident VM. Hibernated
// VMs hold disk only (snapshot on disk, RAM released), like exited.
type Allocated struct {
	VMs       int   `json:"vms"` // non-exited VM count
	Running   int   `json:"running"`
	VCPUs     int   `json:"vcpus"`
	MemoryMiB int64 `json:"memory_mib"`
}

// SumAllocated totals usage records. Created VMs count: they are
// admitted capacity that will run, so ignoring them would let a
// burst of creates overcommit the host before any of them starts.
func SumAllocated(usages []Usage) Allocated {
	var a Allocated
	for _, u := range usages {
		if u.State == "exited" || u.State == "hibernated" {
			continue
		}
		a.VMs++
		if u.State == "running" || u.State == "paused" {
			a.Running++
		}
		a.VCPUs += u.CPUs
		a.MemoryMiB += int64(u.MemoryMiB)
	}
	return a
}

// Limits bound admission. Zero fields take the defaults in
// DefaultLimits; overcommit ratios multiply the physical host.
type Limits struct {
	MaxVMs         int     `json:"max_vms"`
	CPUOvercommit  float64 `json:"cpu_overcommit"`
	MemOvercommit  float64 `json:"mem_overcommit"`
	ReservedMemMiB int64   `json:"reserved_mem_mib"` // host + firecracker overhead headroom
}

// DefaultLimits: 1000 VMs per host (TAP/nft/supervisor ceiling, see
// docs/SCALE.md), 4 vCPU per physical CPU (agents are mostly idle
// waiting on a model API), memory 1.0x — guest RAM is real RAM,
// balloon aside, so memory is the hard wall. 512MiB stays reserved
// for the host itself.
func DefaultLimits() Limits {
	return Limits{MaxVMs: 1000, CPUOvercommit: 4, MemOvercommit: 1, ReservedMemMiB: 512}
}

// LimitsFromEnv applies KOTO_MAX_VMS, KOTO_CPU_OVERCOMMIT,
// KOTO_MEM_OVERCOMMIT and KOTO_RESERVED_MEM_MIB over the defaults.
// Invalid values are ignored (the default stays), never fatal.
func LimitsFromEnv() Limits {
	l := DefaultLimits()
	if n, err := strconv.Atoi(os.Getenv("KOTO_MAX_VMS")); err == nil && n > 0 {
		l.MaxVMs = n
	}
	if f, err := strconv.ParseFloat(os.Getenv("KOTO_CPU_OVERCOMMIT"), 64); err == nil && f > 0 {
		l.CPUOvercommit = f
	}
	if f, err := strconv.ParseFloat(os.Getenv("KOTO_MEM_OVERCOMMIT"), 64); err == nil && f > 0 {
		l.MemOvercommit = f
	}
	if n, err := strconv.ParseInt(os.Getenv("KOTO_RESERVED_MEM_MIB"), 10, 64); err == nil && n >= 0 {
		l.ReservedMemMiB = n
	}
	return l
}

// Report is host + allocated + limits + headroom, for doctor,
// `koto host capacity`, metrics and the heartbeat.
type Report struct {
	Host      Host      `json:"host"`
	Allocated Allocated `json:"allocated"`
	Limits    Limits    `json:"limits"`
	// Headroom for one more VM of the average size is not meaningful;
	// these are the raw remaining budgets.
	FreeVMs       int   `json:"free_vms"`
	FreeVCPUs     int   `json:"free_vcpus"`
	FreeMemoryMiB int64 `json:"free_memory_mib"`
}

// memBudget is the allocatable guest RAM under the limits.
func (l Limits) memBudget(h Host) int64 {
	return int64(float64(h.MemTotalMiB)*l.MemOvercommit) - l.ReservedMemMiB
}

func (l Limits) cpuBudget(h Host) int {
	return int(float64(h.CPUs) * l.CPUOvercommit)
}

// NewReport computes headroom. Unknown host memory (0) disables the
// memory budget rather than rejecting everything.
func NewReport(h Host, a Allocated, l Limits) Report {
	r := Report{Host: h, Allocated: a, Limits: l}
	r.FreeVMs = l.MaxVMs - a.VMs
	r.FreeVCPUs = l.cpuBudget(h) - a.VCPUs
	if h.MemTotalMiB > 0 {
		r.FreeMemoryMiB = l.memBudget(h) - a.MemoryMiB
	}
	return r
}

// Check admits one more VM of cpus/memoryMiB against the report.
// The error names the exceeded budget and the override, so an
// operator (or an agent) can act without reading source.
func (r Report) Check(cpus, memoryMiB int) error {
	if r.Allocated.VMs+1 > r.Limits.MaxVMs {
		return fmt.Errorf("host capacity: %d VMs already allocated, limit is %d (KOTO_MAX_VMS); remove VMs, raise the limit, or pass --force-capacity",
			r.Allocated.VMs, r.Limits.MaxVMs)
	}
	if r.Host.CPUs > 0 && r.Allocated.VCPUs+cpus > r.Limits.cpuBudget(r.Host) {
		return fmt.Errorf("host capacity: %d vCPUs allocated + %d requested exceeds %d (%d CPUs x %.1f overcommit, KOTO_CPU_OVERCOMMIT); shrink the VM or pass --force-capacity",
			r.Allocated.VCPUs, cpus, r.Limits.cpuBudget(r.Host), r.Host.CPUs, r.Limits.CPUOvercommit)
	}
	if r.Host.MemTotalMiB > 0 && r.Allocated.MemoryMiB+int64(memoryMiB) > r.Limits.memBudget(r.Host) {
		return fmt.Errorf("host capacity: %dMiB guest RAM allocated + %dMiB requested exceeds %dMiB budget (%dMiB host x %.2f overcommit - %dMiB reserved, KOTO_MEM_OVERCOMMIT); shrink the VM, stop others, or pass --force-capacity",
			r.Allocated.MemoryMiB, memoryMiB, r.Limits.memBudget(r.Host), r.Host.MemTotalMiB, r.Limits.MemOvercommit, r.Limits.ReservedMemMiB)
	}
	return nil
}

// Fits is Check as a bool, for the scheduler.
func (r Report) Fits(cpus, memoryMiB int) bool { return r.Check(cpus, memoryMiB) == nil }

// ProbeHost reads CPUs, /proc/meminfo and statfs(diskPath).
// Any unreadable source leaves its fields zero; probing never fails.
func ProbeHost(diskPath string) Host {
	h := Host{CPUs: runtime.NumCPU()}
	if data, err := os.ReadFile("/proc/meminfo"); err == nil {
		h.MemTotalMiB, h.MemAvailMiB = ParseMeminfo(string(data))
	}
	if diskPath != "" {
		var st syscall.Statfs_t
		if err := syscall.Statfs(diskPath, &st); err == nil {
			h.DiskTotalMiB = int64(st.Blocks) * int64(st.Bsize) / (1024 * 1024)
			h.DiskFreeMiB = int64(st.Bavail) * int64(st.Bsize) / (1024 * 1024)
		}
	}
	return h
}

// ParseMeminfo extracts MemTotal/MemAvailable (MiB) from
// /proc/meminfo content.
func ParseMeminfo(content string) (totalMiB, availMiB int64) {
	for _, line := range strings.Split(content, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		kb, _ := strconv.ParseInt(f[1], 10, 64)
		switch f[0] {
		case "MemTotal:":
			totalMiB = kb / 1024
		case "MemAvailable:":
			availMiB = kb / 1024
		}
	}
	return totalMiB, availMiB
}
