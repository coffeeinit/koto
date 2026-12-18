package guestinit

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// workloadState holds the PID of the workload so that signals can reach it.
type workloadState struct {
	sync.Mutex
	pid        int
	stopSignal string
}

func (w *workloadState) pidValue() int {
	w.Lock()
	defer w.Unlock()
	return w.pid
}

func (w *workloadState) setPID(pid int) {
	w.Lock()
	w.pid = pid
	w.Unlock()
}

// signal sends sig, or the image stop signal, or SIGTERM, to the workload.
func (w *workloadState) signal(sig string) error {
	if sig == "" {
		sig = w.stopSignal
	}
	if sig == "" {
		sig = "SIGTERM"
	}
	s, err := parseSignal(sig)
	if err != nil {
		return err
	}
	w.Lock()
	pid := w.pid
	w.Unlock()
	if pid <= 0 {
		return fmt.Errorf("no workload running")
	}
	return syscall.Kill(pid, s)
}

var signalNumbers = map[string]syscall.Signal{
	"SIGHUP": syscall.SIGHUP, "SIGINT": syscall.SIGINT, "SIGQUIT": syscall.SIGQUIT,
	"SIGKILL": syscall.SIGKILL, "SIGTERM": syscall.SIGTERM, "SIGUSR1": syscall.SIGUSR1,
	"SIGUSR2": syscall.SIGUSR2, "SIGSTOP": syscall.SIGSTOP, "SIGCONT": syscall.SIGCONT,
	"SIGWINCH": syscall.SIGWINCH, "SIGALRM": syscall.SIGALRM,
}

// parseSignal reads a signal name such as TERM or SIGTERM, or a number.
func parseSignal(s string) (syscall.Signal, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if n, err := strconv.Atoi(s); err == nil && n > 0 && n < 65 {
		return syscall.Signal(n), nil
	}
	if !strings.HasPrefix(s, "SIG") {
		s = "SIG" + s
	}
	if sig, ok := signalNumbers[s]; ok {
		return sig, nil
	}
	return 0, fmt.Errorf("unknown signal %q", s)
}

// resolveWorkload finds the program on the PATH and returns the name it was found under.
func resolveWorkload(name, pathVal string) string {
	if strings.Contains(name, "/") {
		return name
	}
	for _, dir := range strings.Split(pathVal, ":") {
		p := filepath.Join(dir, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return name
}

// resolveGuestUser reads uid[:gid] or a user name from /etc/passwd.
func resolveGuestUser(user string) (uint32, uint32, bool) {
	if user == "" {
		return 0, 0, false
	}
	uidStr, gidStr, _ := strings.Cut(user, ":")
	uid, err1 := strconv.Atoi(uidStr)
	gid, err2 := strconv.Atoi(gidStr)
	if err1 == nil {
		if err2 != nil {
			gid = uid
		}
		return uint32(uid), uint32(gid), true
	}
	data, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return 0, 0, false
	}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Split(line, ":")
		if len(f) >= 4 && f[0] == uidStr {
			u, _ := strconv.Atoi(f[2])
			g, _ := strconv.Atoi(f[3])
			return uint32(u), uint32(g), true
		}
	}
	return 0, 0, false
}
