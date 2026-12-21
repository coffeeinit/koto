package supervisor

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// ensureDNSFilterDaemon spawns the host-side DNS filter (`koto
// __firewall-dns`) detached if it is not already running. The daemon
// re-reads per-VM firewall configs per query, so one instance serves
// every VM. Failure to spawn is not fatal to VM start: DNS then fails
// closed (nft only allows DNS to the gateway), never open.
func ensureDNSFilterDaemon() {
	pidPath := state.StatePath("firewall", "dns.pid")
	if data, err := os.ReadFile(pidPath); err == nil {
		if pid, perr := strconv.Atoi(strings.TrimSpace(string(data))); perr == nil && pid > 0 {
			if proc, ferr := os.FindProcess(pid); ferr == nil && proc.Signal(syscall.Signal(0)) == nil {
				return
			}
		}
	}
	_ = os.MkdirAll(state.StatePath("firewall"), 0o700)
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
		return
	}
	_ = os.WriteFile(pidPath, []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
	go func() { _ = cmd.Wait() }()
}
