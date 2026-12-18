package guestinit

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/coffeeinit/koto/internal/agentproto"
)

func procFileLines(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return strings.Split(string(data), "\n")
}

// cpuJiffies returns total, idle, user, system and iowait CPU time
// from /proc/stat (user includes nice, system includes irq/softirq).
func cpuJiffies() (total, idle, user, system, iowait uint64) {
	for _, line := range procFileLines("/proc/stat") {
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		f := strings.Fields(line)[1:]
		for i, s := range f {
			n, _ := strconv.ParseUint(s, 10, 64)
			total += n
			switch i {
			case 0, 1:
				user += n
			case 2, 5, 6:
				system += n
			case 3:
				idle += n
			case 4:
				iowait += n
			}
		}
		return
	}
	return
}

func procsCounts() (running, total uint64) {
	for _, line := range procFileLines("/proc/stat") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		n, _ := strconv.ParseUint(f[1], 10, 64)
		switch f[0] {
		case "procs_running":
			running = n
		case "processes":
			total = n
		}
	}
	return
}

func loadAvg() (l1, l5, l15 float64) {
	for _, line := range procFileLines("/proc/loadavg") {
		f := strings.Fields(line)
		if len(f) >= 3 {
			l1, _ = strconv.ParseFloat(f[0], 64)
			l5, _ = strconv.ParseFloat(f[1], 64)
			l15, _ = strconv.ParseFloat(f[2], 64)
		}
		return
	}
	return
}

func uptimeSeconds() float64 {
	for _, line := range procFileLines("/proc/uptime") {
		f := strings.Fields(line)
		if len(f) >= 1 {
			v, _ := strconv.ParseFloat(f[0], 64)
			return v
		}
	}
	return 0
}

// memInfo returns /proc/meminfo fields in bytes by key (no colon).
func memInfo() map[string]uint64 {
	out := map[string]uint64{}
	for _, line := range procFileLines("/proc/meminfo") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		n, _ := strconv.ParseUint(f[1], 10, 64)
		out[strings.TrimSuffix(f[0], ":")] = n * 1024
	}
	return out
}

// netCounters returns byte/packet/error/drop counters of all
// non-loopback interfaces from /proc/net/dev.
func netCounters() (rx, tx, rxPkts, txPkts, rxErrs, txErrs, rxDrops, txDrops uint64) {
	for _, line := range procFileLines("/proc/net/dev") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(name) == "lo" {
			continue
		}
		f := strings.Fields(rest)
		if len(f) >= 12 {
			get := func(i int) uint64 { n, _ := strconv.ParseUint(f[i], 10, 64); return n }
			rx += get(0)
			rxPkts += get(1)
			rxErrs += get(2)
			rxDrops += get(3)
			tx += get(8)
			txPkts += get(9)
			txErrs += get(10)
			txDrops += get(11)
		}
	}
	return
}

// diskCounters returns the read and written bytes of the virtio disks.
func diskCounters() (read, write, readOps, writeOps uint64) {
	for _, line := range procFileLines("/proc/diskstats") {
		f := strings.Fields(line)
		if len(f) < 10 || !strings.HasPrefix(f[2], "vd") {
			continue
		}
		r, _ := strconv.ParseUint(f[5], 10, 64)
		w, _ := strconv.ParseUint(f[9], 10, 64)
		read += r * 512
		write += w * 512
		ro, _ := strconv.ParseUint(f[3], 10, 64)
		wo, _ := strconv.ParseUint(f[7], 10, 64)
		readOps += ro
		writeOps += wo
	}
	return
}

// collectGuestStats samples CPU over half a second and reads memory,
// disk, network, load, uptime, process and root-filesystem counters.
func collectGuestStats() *agentproto.Stats {
	t1, i1, u1, s1, w1 := cpuJiffies()
	time.Sleep(500 * time.Millisecond)
	t2, i2, u2, s2, w2 := cpuJiffies()
	pct := func(part1, part2 uint64) float64 {
		if t2 <= t1 {
			return 0
		}
		return 100 * float64(part2-part1) / float64(t2-t1)
	}
	mem := memInfo()
	total, avail := mem["MemTotal"], mem["MemAvailable"]
	rx, tx, rxP, txP, rxE, txE, rxD, txD := netCounters()
	dr, dw, drOps, dwOps := diskCounters()
	l1, l5, l15 := loadAvg()
	procsRun, procsTot := procsCounts()
	var fsTotal, fsUsed, fsAvail uint64
	var st syscall.Statfs_t
	if err := syscall.Statfs("/", &st); err == nil {
		bs := uint64(st.Bsize)
		fsTotal = st.Blocks * bs
		fsAvail = st.Bavail * bs
		fsUsed = fsTotal - st.Bfree*bs
	}
	used := uint64(0)
	if total > avail {
		used = total - avail
	}
	return &agentproto.Stats{
		CPUPercent:       100 - pct(i1, i2) - pct(w1, w2),
		CPUUserPercent:   pct(u1, u2),
		CPUSystemPercent: pct(s1, s2),
		CPUIdlePercent:   pct(i1, i2),
		CPUIOWaitPercent: pct(w1, w2),
		MemUsed:          used,
		MemTotal:         total,
		MemAvailable:     avail,
		MemFree:          mem["MemFree"],
		MemBuffers:       mem["Buffers"],
		MemCached:        mem["Cached"],
		SwapTotal:        mem["SwapTotal"],
		SwapFree:         mem["SwapFree"],
		Load1:            l1, Load5: l5, Load15: l15,
		UptimeSeconds: uptimeSeconds(),
		ProcsRunning:  procsRun, ProcsTotal: procsTot,
		DiskRead: dr, DiskWrite: dw, DiskReadOps: drOps, DiskWriteOps: dwOps,
		NetRX: rx, NetTX: tx,
		NetRXPackets: rxP, NetTXPackets: txP,
		NetRXErrors: rxE, NetTXErrors: txE,
		NetRXDrops: rxD, NetTXDrops: txD,
		RootFSTotal: fsTotal, RootFSUsed: fsUsed, RootFSAvail: fsAvail,
	}
}

func userName(uid string) string {
	for _, line := range procFileLines("/etc/passwd") {
		f := strings.Split(line, ":")
		if len(f) >= 3 && f[2] == uid {
			return f[0]
		}
	}
	return uid
}

// collectGuestProcs lists every process from /proc, sorted by PID.
func collectGuestProcs() []agentproto.Proc {
	var out []agentproto.Proc
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		statBytes, err := os.ReadFile(filepath.Join("/proc", e.Name(), "stat"))
		if err != nil {
			continue
		}
		stat := string(statBytes)
		openIdx := strings.IndexByte(stat, '(')
		closeIdx := strings.LastIndexByte(stat, ')')
		if openIdx < 0 || closeIdx < 0 || closeIdx < openIdx {
			continue
		}
		comm := stat[openIdx+1 : closeIdx]
		f := strings.Fields(stat[closeIdx+1:])
		if len(f) < 13 {
			continue
		}
		ppid, _ := strconv.Atoi(f[1])
		utime, _ := strconv.ParseUint(f[11], 10, 64)
		stime, _ := strconv.ParseUint(f[12], 10, 64)
		secs := (utime + stime) / 100
		uid := ""
		for _, line := range procFileLines(filepath.Join("/proc", e.Name(), "status")) {
			if strings.HasPrefix(line, "Uid:") {
				uid = strings.Fields(line)[1]
				break
			}
		}
		cmdline := comm
		if raw, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline")); err == nil && len(raw) > 0 {
			cmdline = strings.Join(strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00"), " ")
		}
		out = append(out, agentproto.Proc{
			PID: pid, PPID: ppid, User: userName(uid),
			Time:    fmt.Sprintf("%d:%02d", secs/60, secs%60),
			Command: cmdline,
		})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].PID < out[b].PID })
	return out
}
