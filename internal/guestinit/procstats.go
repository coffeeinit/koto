package guestinit

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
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

// cpuJiffies returns the total and idle CPU time from /proc/stat.
func cpuJiffies() (total, idle uint64) {
	for _, line := range procFileLines("/proc/stat") {
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		f := strings.Fields(line)[1:]
		for i, s := range f {
			n, _ := strconv.ParseUint(s, 10, 64)
			total += n
			if i == 3 || i == 4 { // idle + iowait
				idle += n
			}
		}
		return
	}
	return
}

// memInfo returns the total and available memory in bytes.
func memInfo() (total, available uint64) {
	for _, line := range procFileLines("/proc/meminfo") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		n, _ := strconv.ParseUint(f[1], 10, 64)
		switch f[0] {
		case "MemTotal:":
			total = n * 1024
		case "MemAvailable:":
			available = n * 1024
		}
	}
	return
}

// netCounters returns the received and transmitted bytes of all non-loopback interfaces.
func netCounters() (rx, tx uint64) {
	for _, line := range procFileLines("/proc/net/dev") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(name) == "lo" {
			continue
		}
		f := strings.Fields(rest)
		if len(f) >= 9 {
			r, _ := strconv.ParseUint(f[0], 10, 64)
			t, _ := strconv.ParseUint(f[8], 10, 64)
			rx += r
			tx += t
		}
	}
	return
}

// diskCounters returns the read and written bytes of the virtio disks.
func diskCounters() (read, write uint64) {
	for _, line := range procFileLines("/proc/diskstats") {
		f := strings.Fields(line)
		if len(f) < 10 || !strings.HasPrefix(f[2], "vd") {
			continue
		}
		r, _ := strconv.ParseUint(f[5], 10, 64)
		w, _ := strconv.ParseUint(f[9], 10, 64)
		read += r * 512
		write += w * 512
	}
	return
}

// collectGuestStats samples CPU over half a second and reads memory, disk and network counters.
func collectGuestStats() *agentproto.Stats {
	t1, i1 := cpuJiffies()
	time.Sleep(500 * time.Millisecond)
	t2, i2 := cpuJiffies()
	pct := 0.0
	if t2 > t1 {
		pct = 100 * float64((t2-t1)-(i2-i1)) / float64(t2-t1)
	}
	total, avail := memInfo()
	rx, tx := netCounters()
	dr, dw := diskCounters()
	return &agentproto.Stats{
		CPUPercent: pct,
		MemUsed:    total - avail,
		MemTotal:   total,
		DiskRead:   dr,
		DiskWrite:  dw,
		NetRX:      rx,
		NetTX:      tx,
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
