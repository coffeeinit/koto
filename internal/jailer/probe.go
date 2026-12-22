package jailer

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Availability is the result of probing for a usable jailer binary.
// New VMs default to the jailer only when Usable is true; Reason explains
// (in user-facing words) why not, for the fallback warning and doctor.
type Availability struct {
	Path    string // resolved jailer path, "" when not on PATH
	Version string // first line of `jailer --version`, "" when unavailable
	Usable  bool
	Reason  string // why the jailer is unavailable; "" when Usable
	// CgroupV2 reports a unified cgroup v2 hierarchy at
	// /sys/fs/cgroup; jailer cgroup settings (cpu.max, memory.max,
	// cpu.weight, pids.max) need it when cgroup_version=2.
	CgroupV2 bool
}

// Probe reports whether a jailer binary is present on PATH and usable,
// meaning it is executable and `jailer --version` succeeds with output.
// A version that differs from Firecracker's is still usable here; doctor
// warns about the mismatch separately.
func Probe() Availability {
	a := probe(exec.LookPath, runVersion)
	if _, err := os.Stat("/sys/fs/cgroup/cgroup.controllers"); err == nil {
		a.CgroupV2 = true
	}
	return a
}

func probe(lookPath func(string) (string, error), version func(string) (string, error)) Availability {
	path, err := lookPath("jailer")
	if err != nil {
		if path != "" {
			// LookPath found the file but it is not executable.
			return Availability{Path: path, Reason: fmt.Sprintf("jailer at %s is not executable", path)}
		}
		return Availability{Reason: "jailer binary not found on PATH"}
	}
	out, err := version(path)
	if err != nil {
		return Availability{Path: path, Reason: fmt.Sprintf("jailer at %s is not usable: --version failed: %v", path, err)}
	}
	out = strings.TrimSpace(strings.Split(out, "\n")[0])
	if out == "" {
		return Availability{Path: path, Reason: fmt.Sprintf("jailer at %s is not usable: --version printed nothing", path)}
	}
	return Availability{Path: path, Version: out, Usable: true}
}

func runVersion(path string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("timed out after 5s")
		}
		return "", err
	}
	return string(out), nil
}
