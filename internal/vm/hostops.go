package vm

// Host-side verbs without a guest agent/daemon, the official
// Firecracker way: the guest is a bare isolated machine. There is
// no koto exec/cp: the user SSH/SCP themselves to the guest IP
// (default user root; sshd/user/key are the image's own, started
// by guest /sbin/init, changed in the image/sshd config).
// stats/top read Firecracker metrics + host cgroup + TAP counters;
// health is a host TCP/HTTP probe; debug bundles logs+metrics+
// stats+health. No koto-init, no guest agent, no new invention.

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

// RemovedSSHCmd is the clear error for exec/cp: removed, bare VM.
// The user SSH/SCP themselves; default username root, changed in
// the image/sshd config if they want another user.
func RemovedSSHCmd(verb string, rest []string) error {
	target := "root@<vm-ip>"
	for _, a := range rest {
		name := a
		if i := strings.Index(a, ":"); i > 0 {
			name = a[:i]
		}
		if v, err := Load(name); err == nil && v.IP != "" {
			target = "root@" + v.IP
			break
		}
	}
	if verb == "cp" {
		return errs.Fail(errs.ExitUsage, "koto cp removed: bare VM, copy yourself with scp ./file %s:/path (or scp %s:/path ./file); default user root, change user/key in image/sshd; vm ip: koto ps / koto inspect NAME", target, target)
	}
	return errs.Fail(errs.ExitUsage, "koto %s removed: bare VM, ssh yourself with ssh %s; default user root, change user/key in image/sshd; vm ip: koto ps / koto inspect NAME", verb, target)
}

// ---- stats / top (host-side) ----

type vmStats struct {
	Name        string         `json:"name"`
	ID          string         `json:"id,omitempty"`
	State       string         `json:"state"`
	CPUs        int            `json:"cpus"`
	MemLimitMiB int            `json:"mem_limit_mib"`
	FCPID       int            `json:"firecracker_pid,omitempty"`
	RSSBytes    int64          `json:"rss_bytes,omitempty"`
	CPUUsec     int64          `json:"cpu_usec,omitempty"`
	CgroupMem   int64          `json:"cgroup_memory_bytes,omitempty"`
	CgroupPids  int64          `json:"cgroup_pids,omitempty"`
	Tap         string         `json:"tap,omitempty"`
	TapRxBytes  int64          `json:"tap_rx_bytes,omitempty"`
	TapTxBytes  int64          `json:"tap_tx_bytes,omitempty"`
	IP          string         `json:"ip,omitempty"`
	Metrics     map[string]any `json:"firecracker_metrics,omitempty"`
}

func readIntFile(path string) int64 {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	return n
}

func collectStats(v *KotoVM) vmStats {
	s := vmStats{Name: v.Name, ID: v.ID, State: v.State, CPUs: v.CPUs,
		MemLimitMiB: v.MemoryMiB, FCPID: v.FCPID, Tap: v.TapName(), IP: v.IP}
	if v.FCPID > 0 {
		if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", v.FCPID)); err == nil {
			for _, line := range strings.Split(string(b), "\n") {
				if strings.HasPrefix(line, "VmRSS:") {
					f := strings.Fields(line)
					if len(f) >= 2 {
						kb, _ := strconv.ParseInt(f[1], 10, 64)
						s.RSSBytes = kb * 1024
					}
				}
			}
		}
		// cgroup v2 path from /proc/<pid>/cgroup ("0::/path").
		if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", v.FCPID)); err == nil {
			for _, line := range strings.Split(string(b), "\n") {
				if _, path, ok := strings.Cut(line, "::"); ok && path != "" {
					base := filepath.Join("/sys/fs/cgroup", path)
					s.CgroupMem = readIntFile(filepath.Join(base, "memory.current"))
					s.CgroupPids = readIntFile(filepath.Join(base, "pids.current"))
					if cb, err := os.ReadFile(filepath.Join(base, "cpu.stat")); err == nil {
						for _, cl := range strings.Split(string(cb), "\n") {
							if strings.HasPrefix(cl, "usage_usec ") {
								s.CPUUsec, _ = strconv.ParseInt(strings.Fields(cl)[1], 10, 64)
							}
						}
					}
				}
			}
		}
	}
	s.TapRxBytes = readIntFile(filepath.Join("/sys/class/net", s.Tap, "statistics/rx_bytes"))
	s.TapTxBytes = readIntFile(filepath.Join("/sys/class/net", s.Tap, "statistics/tx_bytes"))
	if line, err := LatestMetrics(v.Name); err == nil {
		if rec, err := ParseMetricsRecord(line); err == nil {
			flat := FlattenMetrics(rec)
			keep := map[string]any{}
			for k, val := range flat {
				for _, p := range []string{"net", "block", "vcpu", "balloon", "vsock", "api_server"} {
					if k == p || strings.HasPrefix(k, p+".") || strings.HasPrefix(k, p+"_") {
						keep[k] = val
					}
				}
			}
			if len(keep) > 0 {
				s.Metrics = keep
			}
		}
	}
	return s
}

// StatsCmd: koto stats|top [--json] [NAME...] host-side, no guest agent.
func StatsCmd(rest []string) error {
	asJSON := false
	var names []string
	for _, a := range rest {
		if a == "--json" || a == "-o" {
			asJSON = true
		} else if a == "json" && asJSON {
		} else if strings.HasPrefix(a, "-") {
			return errs.Fail(errs.ExitUsage, cli.UsageStatsHost)
		} else {
			names = append(names, a)
		}
	}
	var vms []*KotoVM
	if len(names) == 0 {
		vms = List()
	} else {
		for _, n := range names {
			v, err := Load(n)
			if err != nil {
				return err
			}
			vms = append(vms, v)
		}
	}
	stats := make([]vmStats, 0, len(vms))
	for _, v := range vms {
		if v.State == "running" {
			_ = FlushMetrics(v) // fresh Firecracker record; stale still shown
		}
		stats = append(stats, collectStats(v))
	}
	if asJSON {
		b, _ := json.MarshalIndent(stats, "", "  ")
		util.Outf("%s", b)
		return nil
	}
	util.Outf("%-16s %-9s %5s %9s %10s %10s %12s %12s", "NAME", "STATE", "CPUS", "MEM-LIMIT", "RSS", "CGROUP-MEM", "TAP-RX", "TAP-TX")
	for _, s := range stats {
		util.Outf("%-16s %-9s %5d %7dMiB %10d %10d %12d %12d", s.Name, s.State, s.CPUs, s.MemLimitMiB, s.RSSBytes, s.CgroupMem, s.TapRxBytes, s.TapTxBytes)
	}
	return nil
}

// ---- health (host probe) ----

func healthPort(v *KotoVM) int {
	// Baked allow_in first, else ssh. Legacy published Ports are
	// not a health target: DNAT was removed.
	for _, rule := range v.InboundAllow {
		// 127.0.0.1/32:8080/tcp
		if i := strings.LastIndex(rule, ":"); i >= 0 {
			portStr := strings.TrimSuffix(rule[i+1:], "/tcp")
			portStr = strings.TrimSuffix(portStr, "/udp")
			if n, err := strconv.Atoi(portStr); err == nil {
				return n
			}
		}
	}
	return 22
}

// HealthCmd: koto health|wait-healthy NAME [--port N] [--http /path]
// [--timeout 30s]. Host TCP/HTTP probe to guest IP, no guest agent.
func HealthCmd(rest []string) error {
	wait := false
	if len(rest) > 0 && (rest[0] == "health" || rest[0] == "wait-healthy") {
		wait = rest[0] == "wait-healthy"
		rest = rest[1:]
	}
	port, httpPath, timeout := 0, "", 3*time.Second
	if wait {
		timeout = 60 * time.Second
	}
	var names []string
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		next := func() string {
			if i+1 < len(rest) {
				i++
				return rest[i]
			}
			return ""
		}
		switch {
		case a == "--port":
			port, _ = strconv.Atoi(next())
		case strings.HasPrefix(a, "--port="):
			port, _ = strconv.Atoi(strings.TrimPrefix(a, "--port="))
		case a == "--http":
			httpPath = next()
		case strings.HasPrefix(a, "--http="):
			httpPath = strings.TrimPrefix(a, "--http=")
		case a == "--timeout":
			timeout, _ = time.ParseDuration(next())
		case strings.HasPrefix(a, "--timeout="):
			timeout, _ = time.ParseDuration(strings.TrimPrefix(a, "--timeout="))
		case strings.HasPrefix(a, "-"):
			return errs.Fail(errs.ExitUsage, cli.UsageHealthHost)
		default:
			names = append(names, a)
		}
	}
	if len(names) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageHealthHost)
	}
	v, err := Load(names[0])
	if err != nil {
		return err
	}
	if v.IP == "" {
		return errs.Fail(errs.ExitFailed, "vm %s has no guest IP; health probe needs network-interfaces", v.Name)
	}
	if port == 0 {
		port = healthPort(v)
	}
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		lastErr = probeHealth(v.IP, port, httpPath)
		if lastErr == nil {
			util.Outf("%s healthy %s:%d%s", v.Name, v.IP, port, httpPath)
			return nil
		}
		if !wait || time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Second)
	}
	return errs.Fail(errs.ExitFailed, "vm %s unhealthy %s:%d%s: %v (state %s; check guest /sbin/init app, networking.firewall allow_in)", v.Name, v.IP, port, httpPath, lastErr, v.State)
}

func probeHealth(ip string, port int, httpPath string) error {
	addr := net.JoinHostPort(ip, strconv.Itoa(port))
	if httpPath == "" {
		c, err := net.DialTimeout("tcp", addr, 2*time.Second)
		if err != nil {
			return err
		}
		return c.Close()
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + addr + httpPath)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode >= 500 {
		return fmt.Errorf("http %d", resp.StatusCode)
	}
	return nil
}

// ---- debug bundle ----

func tailFile(path string, n int) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "(none: " + err.Error() + ")"
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// DebugCmd: koto debug NAME — host bundle only (state, logs,
// metrics, stats, health, console/ssh hints). A command argument
// clear-errors: ssh yourself, bare VM.
func DebugCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageDebugHost)
	}
	if len(rest) > 1 {
		return RemovedSSHCmd("debug", rest)
	}
	v, err := Load(rest[0])
	if err != nil {
		return err
	}
	util.Outf("vm %s id=%s state=%s image=%s ip=%s tap=%s cpus=%d mem=%dMiB fc_pid=%d",
		v.Name, v.ID, v.State, v.Image, v.IP, v.TapName(), v.CPUs, v.MemoryMiB, v.FCPID)
	util.Outf("\n== stats (host) ==")
	_ = StatsCmd([]string{v.Name})
	util.Outf("\n== health (host probe) ==")
	if herr := HealthCmd([]string{v.Name}); herr != nil {
		util.Outf("%v", herr)
	}
	util.Outf("\n== firecracker metrics ==")
	if line, merr := LatestMetrics(v.Name); merr == nil {
		if human, herr := FormatMetricsHuman(v.Name, line); herr == nil {
			// Cap bundle: sorted sections, first 60 lines.
			lines := strings.Split(human, "\n")
			if len(lines) > 60 {
				lines = append(lines[:60], "... (koto metrics firecracker "+v.Name+" for all)")
			}
			util.Outf("%s", strings.Join(lines, "\n"))
		}
	} else {
		util.Outf("%v", merr)
	}
	util.Outf("\n== console log (tail 50) ==")
	util.Outf("%s", tailFile(ConsolePath(v.Name), 50))
	util.Outf("\n== supervisor log (tail 20) ==")
	util.Outf("%s", tailFile(SupLogPath(v.Name), 20))
	util.Outf("\nconsole: koto console attach %s   logs: koto logs -f %s   ssh: ssh root@%s", v.Name, v.Name, v.IP)
	return nil
}
