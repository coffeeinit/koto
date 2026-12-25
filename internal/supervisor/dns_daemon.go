package supervisor

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// ensureDNSFilterDaemon spawns the host-side DNS filter. This is a
// host process only (not a guest/node agent, no guest edit): it
// answers guest DNS at the gateway for baked networking.firewall
// domain allowlists and fails closed when absent.
// ensureDNSFilterDaemon spawns the host-side DNS filter (`koto
// __firewall-dns`) detached if a running VM needs it and it is not
// already running. Needed only for networking.firewall domain
// allow_out entries or allow-all outbound (see
// network.DNSFilterNeeded); deny / IP-only allowlists never spawn it,
// so they never warn. The daemon re-reads per-VM firewall configs per
// query, so one instance serves every VM. Failure to spawn when
// needed is not fatal to VM start: DNS then fails closed (nft only
// allows DNS to the gateway), never open, and the warning says so.
func ensureDNSFilterDaemon() {
	if !network.DNSFilterNeeded() {
		return
	}
	_ = os.MkdirAll(state.StatePath("firewall"), 0o700)
	// Serialize check+spawn: two VMs starting together must not both
	// spawn, with the bind loser overwriting the pid file and
	// warning spuriously while the winner serves DNS fine.
	lock, err := os.OpenFile(state.StatePath("firewall", "dns.lock"),
		os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN) //nolint:errcheck
	if dnsFilterRunning() {
		return
	}
	log, err := os.OpenFile(state.StatePath("firewall", "dns.log"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer log.Close()
	cmd := exec.Command(util.SelfPath(), "__firewall-dns")
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "koto: DNS filter daemon failed to start: %v; domain allowlist DNS will fail closed (see %s)\n",
			err, state.StatePath("firewall", "dns.log"))
		return
	}
	pidPath := state.StatePath("firewall", "dns.pid")
	_ = os.WriteFile(pidPath, []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
	go func() { _ = cmd.Wait() }()
	// Bind failure (:53 taken) must not leave a stale pid claiming
	// DNS filtering is running: check alive shortly after spawn.
	time.Sleep(300 * time.Millisecond)
	if cmd.Process.Signal(syscall.Signal(0)) != nil {
		_ = os.Remove(pidPath)
		fmt.Fprintf(os.Stderr, "koto: DNS filter daemon failed to start (see %s); domain allowlist DNS will fail closed, audit may be empty\n",
			state.StatePath("firewall", "dns.log"))
	}
}

// dnsFilterRunning verifies the pid file names a live __firewall-dns
// process, not a reused/dead pid (a stale pid file silently killed
// DNS audit before).
func dnsFilterRunning() bool {
	data, err := os.ReadFile(state.StatePath("firewall", "dns.pid"))
	if err != nil {
		return false
	}
	pid, perr := strconv.Atoi(strings.TrimSpace(string(data)))
	if perr != nil || pid <= 0 {
		return false
	}
	cmd, rerr := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	return rerr == nil && strings.Contains(string(cmd), "__firewall-dns")
}
