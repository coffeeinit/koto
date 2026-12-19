package nodeagent

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/coffeeinit/koto/internal/vm"
)

// NodeMetrics is the additive heartbeat metrics block. Every field is
// a JSON number. A missing /proc source leaves its fields at zero;
// collection never fails the heartbeat.
type NodeMetrics struct {
	Load1          float64 `json:"load1"`
	Load5          float64 `json:"load5"`
	Load15         float64 `json:"load15"`
	CPUPercent     float64 `json:"cpu_percent"`
	MemUsedBytes   uint64  `json:"mem_used_bytes"`
	MemTotalBytes  uint64  `json:"mem_total_bytes"`
	MemAvailBytes  uint64  `json:"mem_available_bytes"`
	MemUsedPercent float64 `json:"mem_used_percent"`
	DiskReadBytes  uint64  `json:"disk_read_bytes"`
	DiskWriteBytes uint64  `json:"disk_write_bytes"`
	DiskReadOps    uint64  `json:"disk_read_ops"`
	DiskWriteOps   uint64  `json:"disk_write_ops"`
	NetRxBytes     uint64  `json:"net_rx_bytes"`
	NetTxBytes     uint64  `json:"net_tx_bytes"`
	NetRxPackets   uint64  `json:"net_rx_packets"`
	NetTxPackets   uint64  `json:"net_tx_packets"`
	UptimeSeconds  float64 `json:"uptime_seconds"`
	ProcsRunning   int     `json:"procs_running"`
	ProcsTotal     int     `json:"procs_total"`
}

// VMMetric is one per-VM heartbeat metrics row. RSS and CPU seconds
// come from the supervisor and Firecracker host processes; they are
// zero when the process is absent or /proc is unreadable.
type VMMetric struct {
	Name                  string  `json:"name"`
	State                 string  `json:"state"`
	Image                 string  `json:"image,omitempty"`
	IP                    string  `json:"ip,omitempty"`
	VCPUs                 int     `json:"vcpus"`
	MemoryMiB             int     `json:"memory_mib"`
	PID                   int     `json:"pid,omitempty"`
	FCPID                 int     `json:"fc_pid,omitempty"`
	SupervisorRSSBytes    int64   `json:"supervisor_rss_bytes"`
	FirecrackerRSSBytes   int64   `json:"firecracker_rss_bytes"`
	SupervisorCPUSeconds  float64 `json:"supervisor_cpu_seconds"`
	FirecrackerCPUSeconds float64 `json:"firecracker_cpu_seconds"`
}

// procRoot is the /proc mount. Tests point it at a fixture tree.
var procRoot = "/proc"

func procRead(name string) string {
	b, err := os.ReadFile(filepath.Join(procRoot, name))
	if err != nil {
		return ""
	}
	return string(b)
}

// cpuSample is one aggregate /proc/stat cpu line, in ticks.
type cpuSample struct{ total, idle uint64 }

var (
	cpuMu   sync.Mutex
	cpuPrev *cpuSample
)

// cpuPercentOf returns busy percent between two samples. With no
// prior sample it reports the since-boot busy percent.
func cpuPercentOf(prev *cpuSample, cur cpuSample) float64 {
	if cur.total == 0 {
		return 0
	}
	if prev == nil || cur.total <= prev.total {
		return 100 * float64(cur.total-cur.idle) / float64(cur.total)
	}
	dTotal := cur.total - prev.total
	dIdle := cur.idle - prev.idle
	if dIdle > dTotal {
		dIdle = dTotal
	}
	return 100 * float64(dTotal-dIdle) / float64(dTotal)
}

func parseCPUSample(content string) (cpuSample, bool) {
	for _, line := range strings.Split(content, "\n") {
		f := strings.Fields(line)
		if len(f) < 5 || f[0] != "cpu" {
			continue
		}
		var s cpuSample
		for i, tok := range f[1:] {
			n, err := strconv.ParseUint(tok, 10, 64)
			if err != nil {
				continue
			}
			// user nice system idle iowait irq softirq steal;
			// guest ticks ride inside user/nice, so stop at steal.
			if i < 8 {
				s.total += n
			}
			if i == 3 || i == 4 { // idle + iowait
				s.idle += n
			}
		}
		return s, s.total > 0
	}
	return cpuSample{}, false
}

func parseLoadavg(content string) (l1, l5, l15 float64, running, total int) {
	f := strings.Fields(content)
	if len(f) < 4 {
		return 0, 0, 0, 0, 0
	}
	l1, _ = strconv.ParseFloat(f[0], 64)
	l5, _ = strconv.ParseFloat(f[1], 64)
	l15, _ = strconv.ParseFloat(f[2], 64)
	if r, t, ok := strings.Cut(f[3], "/"); ok {
		running, _ = strconv.Atoi(r)
		total, _ = strconv.Atoi(t)
	}
	return l1, l5, l15, running, total
}

func parseMeminfoBytes(content string) (total, avail uint64) {
	for _, line := range strings.Split(content, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		n, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			total = n * 1024
		case "MemAvailable:":
			avail = n * 1024
		}
	}
	return total, avail
}

// parseDiskstats sums whole-disk rows of /proc/diskstats. Loop and
// ram devices stay out. Sectors are 512 bytes by kernel definition.
func parseDiskstats(content string) (readBytes, writeBytes, readOps, writeOps uint64) {
	for _, line := range strings.Split(content, "\n") {
		f := strings.Fields(line)
		if len(f) < 14 {
			continue
		}
		name := f[2]
		if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") {
			continue
		}
		// Partitions repeat the parent counters; count a row only
		// when it is not a partition of a counted disk. The minor
		// number is 0 for whole disks on the common majors, but
		// nvme/mmc partitions carry nonzero minors too, so use the
		// name shape as the guard.
		if isPartitionName(name) {
			continue
		}
		num := func(i int) uint64 {
			n, _ := strconv.ParseUint(f[i], 10, 64)
			return n
		}
		readOps += num(3)
		readBytes += num(5) * 512
		writeOps += num(7)
		writeBytes += num(9) * 512
	}
	return readBytes, writeBytes, readOps, writeOps
}

func isPartitionName(name string) bool {
	// nvme0n1p2, mmcblk0p1: a p<digit> suffix after a digit.
	if i := strings.LastIndexByte(name, 'p'); i > 0 && i < len(name)-1 {
		if name[i-1] >= '0' && name[i-1] <= '9' && name[i+1] >= '0' && name[i+1] <= '9' {
			return true
		}
	}
	// sda1, vdb2, xvda1: trailing digits after a letter disk name.
	// Whole disks nvme0n1 and mmcblk0 also end in digits; they carry
	// a digit before the final letter group, partitions of sd/vd/xvd
	// do not.
	for _, prefix := range []string{"sd", "vd", "xvd", "hd"} {
		if strings.HasPrefix(name, prefix) {
			rest := name[len(prefix):]
			return len(rest) > 1 && rest[len(rest)-1] >= '0' && rest[len(rest)-1] <= '9'
		}
	}
	return false
}

// parseNetDev sums /proc/net/dev rows except loopback.
func parseNetDev(content string) (rxBytes, txBytes, rxPackets, txPackets uint64) {
	for _, line := range strings.Split(content, "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if strings.TrimSpace(name) == "lo" {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 16 {
			continue
		}
		num := func(i int) uint64 {
			n, _ := strconv.ParseUint(f[i], 10, 64)
			return n
		}
		rxBytes += num(0)
		rxPackets += num(1)
		txBytes += num(8)
		txPackets += num(9)
	}
	return rxBytes, txBytes, rxPackets, txPackets
}

// CollectNodeMetrics reads /proc. It degrades to zeros per source.
func CollectNodeMetrics() NodeMetrics {
	var m NodeMetrics
	m.Load1, m.Load5, m.Load15, m.ProcsRunning, m.ProcsTotal = parseLoadavg(procRead("loadavg"))
	if cur, ok := parseCPUSample(procRead("stat")); ok {
		cpuMu.Lock()
		m.CPUPercent = cpuPercentOf(cpuPrev, cur)
		c := cur
		cpuPrev = &c
		cpuMu.Unlock()
	}
	m.MemTotalBytes, m.MemAvailBytes = parseMeminfoBytes(procRead("meminfo"))
	if m.MemTotalBytes > m.MemAvailBytes {
		m.MemUsedBytes = m.MemTotalBytes - m.MemAvailBytes
	}
	if m.MemTotalBytes > 0 {
		m.MemUsedPercent = 100 * float64(m.MemUsedBytes) / float64(m.MemTotalBytes)
	}
	m.DiskReadBytes, m.DiskWriteBytes, m.DiskReadOps, m.DiskWriteOps = parseDiskstats(procRead("diskstats"))
	m.NetRxBytes, m.NetTxBytes, m.NetRxPackets, m.NetTxPackets = parseNetDev(procRead(filepath.Join("net", "dev")))
	if f := strings.Fields(procRead("uptime")); len(f) > 0 {
		m.UptimeSeconds, _ = strconv.ParseFloat(f[0], 64)
	}
	return m
}

// processUsage reads RSS bytes and CPU seconds for one pid.
func processUsage(pid int) (rssBytes int64, cpuSeconds float64) {
	if pid <= 0 {
		return 0, 0
	}
	content := procRead(filepath.Join(strconv.Itoa(pid), "stat"))
	// comm sits in parens and may hold spaces; fields after the last
	// paren start at field 3 (state).
	i := strings.LastIndexByte(content, ')')
	if i < 0 {
		return 0, 0
	}
	f := strings.Fields(content[i+1:])
	// f[0]=state(3) ... utime(14)=f[11], stime(15)=f[12], rss(24)=f[21].
	if len(f) < 22 {
		return 0, 0
	}
	utime, _ := strconv.ParseUint(f[11], 10, 64)
	stime, _ := strconv.ParseUint(f[12], 10, 64)
	cpuSeconds = float64(utime+stime) / 100.0 // USER_HZ
	if rssPages, err := strconv.ParseInt(f[21], 10, 64); err == nil && rssPages > 0 {
		rssBytes = rssPages * int64(syscall.Getpagesize())
	}
	return rssBytes, cpuSeconds
}

// CollectVMMetrics lists one metrics row per local VM.
func CollectVMMetrics() []VMMetric {
	out := []VMMetric{}
	for _, v := range vm.List() {
		row := VMMetric{
			Name: v.Name, State: v.State, Image: v.Image, IP: v.IP,
			VCPUs: v.CPUs, MemoryMiB: v.MemoryMiB, PID: v.PID, FCPID: v.FCPID,
		}
		row.SupervisorRSSBytes, row.SupervisorCPUSeconds = processUsage(v.PID)
		row.FirecrackerRSSBytes, row.FirecrackerCPUSeconds = processUsage(v.FCPID)
		out = append(out, row)
	}
	return out
}
