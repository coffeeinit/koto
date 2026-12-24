package jailer

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
)

// Validate checks a jailer Spec against the Firecracker jailer CLI
// contract (docs/jailer.md) before anything is persisted or launched.
// The jailer itself validates late — after it has created chroot and
// cgroup folders — and reports terse errors; failing here keeps a bad
// spec from half-creating host state and names the offending field.
// Zero values mean "default" and are accepted; negative or malformed
// values are not.
func (s Spec) Validate(vmName string) error {
	id := s.ID
	if id == "" {
		id = vmName
	}
	if err := ValidateID(id); err != nil {
		return err
	}
	if s.UID < 0 || s.GID < 0 {
		return errs.Fail(errs.ExitUsage, "jailer uid/gid must be >= 0 (got uid=%d gid=%d; 0 means the default 1000)", s.UID, s.GID)
	}
	if s.ChrootBaseDir != "" && !filepath.IsAbs(s.ChrootBaseDir) {
		return errs.Fail(errs.ExitUsage, "jailer chroot_base_dir %q must be an absolute path", s.ChrootBaseDir)
	}
	if s.ExecFile != "" && !filepath.IsAbs(s.ExecFile) {
		return errs.Fail(errs.ExitUsage, "jailer exec_file %q must be an absolute path to the firecracker binary", s.ExecFile)
	}
	if s.NetNS != "" && !filepath.IsAbs(s.NetNS) {
		return errs.Fail(errs.ExitUsage, "jailer netns %q must be an absolute path (e.g. /var/run/netns/<name>)", s.NetNS)
	}
	if err := validateParentCgroup(s.ParentCgroup); err != nil {
		return err
	}
	switch s.CgroupVersion {
	case "", "1", "2":
	default:
		return errs.Fail(errs.ExitUsage, "jailer cgroup_version %q is invalid (1 or 2)", s.CgroupVersion)
	}
	for _, f := range []struct {
		name string
		val  int
	}{
		{"cpu_quota_us", s.CPUQuotaUS}, {"memory_mib", s.MemoryMiB},
		{"pids_max", s.PidsMax}, {"nofile", s.NoFile}, {"fsize_mib", s.FSizeMiB},
		{"numa_node", s.NumaNode},
	} {
		if f.val < 0 {
			return errs.Fail(errs.ExitUsage, "jailer %s must be >= 0 (got %d)", f.name, f.val)
		}
	}
	if s.FSizeBytes < 0 {
		return errs.Fail(errs.ExitUsage, "jailer fsize_bytes must be >= 0 (got %d)", s.FSizeBytes)
	}
	if s.CPUWeight < 0 || s.CPUWeight > 10000 {
		return errs.Fail(errs.ExitUsage, "jailer cpu_weight %d is out of range (cgroup cpu.weight is 1..10000)", s.CPUWeight)
	}
	if s.CPUSet != "" {
		if err := validateCPUList("cpuset", s.CPUSet); err != nil {
			return err
		}
	}
	if s.CPUSetMems != "" {
		if err := validateCPUList("cpuset_mems", s.CPUSetMems); err != nil {
			return err
		}
	}
	for file, value := range s.Cgroups {
		if err := validateCgroupPair(file, value); err != nil {
			return err
		}
	}
	return ValidateExtraArgs(s.ExtraArgs)
}

// ValidateID enforces the jailer --id rule: alphanumeric characters and
// hyphens, at most 64 characters. The id becomes a chroot path
// component, so anything else (slashes, dots, underscores) is refused
// here instead of failing inside the jailer.
func ValidateID(id string) error {
	if id == "" {
		return errs.Fail(errs.ExitUsage, "jailer id must not be empty")
	}
	if len(id) > 64 {
		return errs.Fail(errs.ExitUsage, "jailer id %q is %d characters; the jailer allows at most 64", id, len(id))
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-':
		default:
			return errs.Fail(errs.ExitUsage, "jailer id %q contains %q; only alphanumeric characters and hyphens are allowed", id, r)
		}
	}
	return nil
}

// validateParentCgroup: --parent-cgroup is a relative path inside the
// cgroup hierarchy; an absolute path or ".." would place the VM cgroup
// outside the intended subtree.
func validateParentCgroup(p string) error {
	if p == "" {
		return nil
	}
	if filepath.IsAbs(p) {
		return errs.Fail(errs.ExitUsage, "jailer parent_cgroup %q must be relative to the cgroup hierarchy root", p)
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." {
			return errs.Fail(errs.ExitUsage, "jailer parent_cgroup %q contains an empty, \".\" or \"..\" component", p)
		}
	}
	return nil
}

// validateCPUList checks the cpuset list syntax ("0", "0-3", "0,2-4").
func validateCPUList(field, list string) error {
	for _, part := range strings.Split(list, ",") {
		lo, hi, isRange := strings.Cut(part, "-")
		loN, err := strconv.Atoi(lo)
		if err != nil || loN < 0 {
			return errs.Fail(errs.ExitUsage, "jailer %s %q is invalid (want a cpu list like \"0-3\" or \"0,2\")", field, list)
		}
		if isRange {
			hiN, err := strconv.Atoi(hi)
			if err != nil || hiN < loN {
				return errs.Fail(errs.ExitUsage, "jailer %s %q is invalid (range end before start)", field, list)
			}
		}
	}
	return nil
}

// validateCgroupPair checks one --cgroup <file>=<value> pair. The file
// is a bare cgroup control-file name (cpu.max, memory.max, ...); a
// slash would let the jailer write outside the VM's cgroup folder.
func validateCgroupPair(file, value string) error {
	if file == "" || strings.ContainsAny(file, "/= \t") || file == "." || file == ".." {
		return errs.Fail(errs.ExitUsage, "jailer cgroup file %q is invalid (want a control file name like cpu.max)", file)
	}
	if value == "" {
		return errs.Fail(errs.ExitUsage, "jailer cgroup %s needs a value (--cgroup %s=<value>)", file, file)
	}
	return nil
}

// validateExtraValue checks the value of one allowlisted extra_args
// flag, so a malformed pair fails at config time with the flag named,
// not inside the jailer after chroot creation.
func validateExtraValue(flag, value string) error {
	switch flag {
	case "--cgroup":
		file, val, ok := strings.Cut(value, "=")
		if !ok {
			return errs.Fail(errs.ExitUsage, "jailer extra_args: --cgroup %q must be <cgroup_file>=<value> (e.g. cpu.max=50000 100000)", value)
		}
		return validateCgroupPair(file, val)
	case "--resource-limit":
		name, val, ok := strings.Cut(value, "=")
		if !ok || (name != "no-file" && name != "fsize") {
			return errs.Fail(errs.ExitUsage, "jailer extra_args: --resource-limit %q must be no-file=<n> or fsize=<bytes> (the only resources the jailer limits)", value)
		}
		n, err := strconv.ParseInt(val, 10, 64)
		if err != nil || n <= 0 {
			return errs.Fail(errs.ExitUsage, "jailer extra_args: --resource-limit %s value %q must be a positive integer", name, val)
		}
	case "--cgroup-version":
		if value != "1" && value != "2" {
			return errs.Fail(errs.ExitUsage, "jailer extra_args: --cgroup-version %q is invalid (1 or 2)", value)
		}
	case "--parent-cgroup":
		return validateParentCgroup(value)
	case "--netns":
		if !filepath.IsAbs(value) {
			return errs.Fail(errs.ExitUsage, "jailer extra_args: --netns %q must be an absolute path", value)
		}
	}
	return nil
}

// ReadExecPID returns the Firecracker PID the jailer recorded in
// <chrootRoot>/firecracker.pid. With --new-pid-ns or --daemonize the
// jailer process the supervisor spawned exits immediately and the real
// Firecracker runs under a different PID; this file is the documented
// way to find it (docs/jailer.md, Known limitations).
func ReadExecPID(chrootRoot string) (int, error) {
	data, err := os.ReadFile(filepath.Join(chrootRoot, "firecracker.pid"))
	if err != nil {
		return 0, err
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return 0, errs.Fail(errs.ExitHost, "jailer pid file %s does not contain a valid pid (%q)",
			filepath.Join(chrootRoot, "firecracker.pid"), strings.TrimSpace(string(data)))
	}
	return pid, nil
}
