// Package jailer manages Firecracker jailer isolation (chroot, uid/gid, cgroups v2,
// resource limits, and netns) for Koto microVMs.
// The package does not import vm; VM existence and lifecycle actions come via Hooks.
package jailer

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// Hooks gives the jailer commands the VM checks and actions they need.
type Hooks struct {
	Exists func(name string) error
	Start  func(rest []string) error
	Stop   func(rest []string) error
}

// Spec stores Firecracker jailer sandbox configuration for a microVM.
type Spec struct {
	Enabled       bool              `json:"Enabled"`
	ID            string            `json:"ID,omitempty"`        // --id (default: VM name)
	ExecFile      string            `json:"ExecFile,omitempty"`  // --exec-file (default: firecracker binary)
	ExtraArgs     []string          `json:"ExtraArgs,omitempty"` // allowlist-validated extra jailer argv
	ChrootBaseDir string            `json:"ChrootBaseDir,omitempty"`
	UID           int               `json:"UID,omitempty"`
	GID           int               `json:"GID,omitempty"`
	NumaNode      int               `json:"NumaNode,omitempty"`
	NetNS         string            `json:"NetNS,omitempty"`
	NewPidNS      bool              `json:"NewPidNS,omitempty"`
	Daemonize     bool              `json:"Daemonize,omitempty"`
	CgroupVersion string            `json:"CgroupVersion,omitempty"` // "2" (default) or "1"
	CPUQuotaUS    int               `json:"CPUQuotaUS,omitempty"`    // cgroup cpu.max quota per 100ms period
	MemoryMiB     int               `json:"MemoryMiB,omitempty"`     // cgroup memory.max
	PidsMax       int               `json:"PidsMax,omitempty"`       // cgroup pids.max
	CPUSet        string            `json:"CPUSet,omitempty"`        // cgroup cpuset.cpus
	CPUWeight     int               `json:"CPUWeight,omitempty"`     // cgroup cpu.weight 1..10000
	NoFile        int               `json:"NoFile,omitempty"`        // --resource-limit nofile
	FSizeMiB      int               `json:"FSizeMiB,omitempty"`      // --resource-limit fsize
	FSizeBytes    int64             `json:"FSizeBytes,omitempty"`    // --resource-limit fsize, exact bytes (wins over FSizeMiB)
	ParentCgroup  string            `json:"ParentCgroup,omitempty"`  // --parent-cgroup
	CPUSetMems    string            `json:"CPUSetMems,omitempty"`    // cgroup cpuset.mems (NUMA)
	Cgroups       map[string]string `json:"Cgroups,omitempty"`       // extra --cgroup file=value pairs (firecracker.yml firecracker.jailer.cgroups)
}

// DefaultSpec returns a hardened jailer Spec with cgroup v2 and pid namespace defaults.
func DefaultSpec() Spec {
	return Spec{
		Enabled:       true,
		ChrootBaseDir: state.StatePath("jailer"),
		UID:           1000,
		GID:           1000,
		NewPidNS:      true,
		CgroupVersion: "2",
		NoFile:        2048,
	}
}

func jailPath(vmName string) string {
	return filepath.Join(state.Home(), "jailer", vmName)
}

// SpecPath returns the persisted jailer config JSON path for vmName.
func SpecPath(vmName string) string {
	return filepath.Join(jailPath(vmName), "config.json")
}

// ChrootRoot returns Firecracker's jailer root directory
// (<base>/firecracker/<id>/root). The id is spec.ID when set — staging
// into a root named after the VM while the jailer builds one named
// after the id would leave Firecracker in an empty chroot.
func ChrootRoot(spec Spec, vmName string) string {
	base := spec.ChrootBaseDir
	if base == "" {
		base = state.StatePath("jailer")
	}
	id := spec.ID
	if id == "" {
		id = vmName
	}
	return filepath.Join(base, "firecracker", id, "root")
}

// LoadSpec reads the jailer configuration for vmName, returning a zero Spec if none is saved.
func LoadSpec(vmName string) (Spec, error) {
	var s Spec
	p := SpecPath(vmName)
	if !util.FileExists(p) {
		return s, nil
	}
	if err := util.ReadJSON(p, &s); err != nil {
		return s, errs.Fail(errs.ExitFailed, "read jailer config: %v", err)
	}
	return s, nil
}

// SaveSpec persists the jailer configuration for vmName.
func SaveSpec(vmName string, s Spec) error {
	if s.ChrootBaseDir == "" {
		s.ChrootBaseDir = state.StatePath("jailer")
	}
	if s.CgroupVersion == "" {
		s.CgroupVersion = "2"
	}
	if err := s.Validate(vmName); err != nil {
		return err
	}
	if err := os.MkdirAll(jailPath(vmName), 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "mkdir jailer dir: %v", err)
	}
	return util.WriteJSON(SpecPath(vmName), &s)
}

// RemoveSpec deletes any persisted jailer config for vmName. New-VM
// creation calls it when the VM is created without the jailer, so a stale
// spec left by a removed VM of the same name cannot re-enable the jailer
// at start time (the supervisor honours an enabled sidecar spec).
func RemoveSpec(vmName string) error {
	if err := os.Remove(SpecPath(vmName)); err != nil && !os.IsNotExist(err) {
		return errs.Fail(errs.ExitFailed, "remove stale jailer config: %v", err)
	}
	return nil
}

// BuildJailerArgs builds the Firecracker `jailer` CLI invocation followed by `--` and Firecracker args.
func BuildJailerArgs(fcPath, vmName, apiSockName string, s Spec, fcExtraArgs []string) []string {
	base := s.ChrootBaseDir
	if base == "" {
		base = state.StatePath("jailer")
	}
	uid := s.UID
	if uid <= 0 {
		uid = 1000
	}
	gid := s.GID
	if gid <= 0 {
		gid = 1000
	}
	cgVer := s.CgroupVersion
	if cgVer == "" {
		cgVer = "2"
	}
	id := s.ID
	if id == "" {
		id = vmName
	}
	execFile := s.ExecFile
	if execFile == "" {
		execFile = fcPath
	}
	args := []string{
		"--id", id,
		"--exec-file", execFile,
		"--uid", strconv.Itoa(uid),
		"--gid", strconv.Itoa(gid),
		"--chroot-base-dir", base,
		"--cgroup-version", cgVer,
	}
	if s.ParentCgroup != "" {
		args = append(args, "--parent-cgroup", s.ParentCgroup)
	}
	if s.NetNS != "" {
		args = append(args, "--netns", s.NetNS)
	}
	if s.NewPidNS {
		args = append(args, "--new-pid-ns")
	}
	if s.Daemonize {
		args = append(args, "--daemonize")
	}
	if s.CPUQuotaUS > 0 {
		if cgVer == "2" {
			args = append(args, "--cgroup", fmt.Sprintf("cpu.max=%d 100000", s.CPUQuotaUS))
		} else {
			args = append(args, "--cgroup", fmt.Sprintf("cpu.cfs_quota_us=%d", s.CPUQuotaUS))
		}
	}
	if s.MemoryMiB > 0 {
		bytesVal := int64(s.MemoryMiB) * 1024 * 1024
		if cgVer == "2" {
			args = append(args, "--cgroup", fmt.Sprintf("memory.max=%d", bytesVal))
		} else {
			args = append(args, "--cgroup", fmt.Sprintf("memory.limit_in_bytes=%d", bytesVal))
		}
	}
	if s.CPUSet != "" {
		args = append(args, "--cgroup", "cpuset.cpus="+s.CPUSet)
	}
	if s.CPUSetMems != "" {
		args = append(args, "--cgroup", "cpuset.mems="+s.CPUSetMems)
	}
	if s.CPUWeight > 0 {
		if cgVer == "2" {
			args = append(args, "--cgroup", fmt.Sprintf("cpu.weight=%d", s.CPUWeight))
		} else {
			// cgroup v1 has no cpu.weight; cpu.shares is the same
			// relative-weight knob (default weight 100 == 1024 shares).
			shares := s.CPUWeight * 1024 / 100
			if shares < 2 {
				shares = 2
			}
			if shares > 262144 {
				shares = 262144
			}
			args = append(args, "--cgroup", fmt.Sprintf("cpu.shares=%d", shares))
		}
	}
	if s.PidsMax > 0 {
		args = append(args, "--cgroup", fmt.Sprintf("pids.max=%d", s.PidsMax))
	}
	if s.NoFile > 0 {
		args = append(args, "--resource-limit", fmt.Sprintf("no-file=%d", s.NoFile))
	}
	if s.FSizeBytes > 0 {
		args = append(args, "--resource-limit", fmt.Sprintf("fsize=%d", s.FSizeBytes))
	} else if s.FSizeMiB > 0 {
		args = append(args, "--resource-limit", fmt.Sprintf("fsize=%d", int64(s.FSizeMiB)*1024*1024))
	}
	if len(s.Cgroups) > 0 {
		files := make([]string, 0, len(s.Cgroups))
		for f := range s.Cgroups {
			files = append(files, f)
		}
		sort.Strings(files)
		for _, f := range files {
			args = append(args, "--cgroup", f+"="+s.Cgroups[f])
		}
	}
	args = append(args, s.ExtraArgs...)
	args = append(args, "--", "--api-sock", apiSockName)
	args = append(args, fcExtraArgs...)
	return args
}

// ExtraArgAllowlist is the set of jailer flags firecracker.yml
// jailer.extra_args may pass. Identity/isolation flags (--id,
// --exec-file, --uid, --gid, --chroot-base-dir) are owned by their
// dedicated fields and cannot be smuggled through extra_args; "--"
// would inject Firecracker argv and is rejected too.
var ExtraArgAllowlist = map[string]bool{
	"--cgroup": true, "--resource-limit": true,
	"--parent-cgroup": true, "--netns": true,
	"--cgroup-version": true, "--new-pid-ns": true, "--daemonize": true,
}

// ValidateExtraArgs checks extra jailer argv against the allowlist.
// Value flags must be "--flag=value" or "--flag value" pairs.
func ValidateExtraArgs(args []string) error {
	seenSingleton := map[string]bool{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" || !strings.HasPrefix(a, "--") {
			return errs.Fail(errs.ExitUsage, "jailer extra_args: %q is not an allowlisted jailer flag (allowed: --cgroup, --resource-limit, --parent-cgroup, --netns, --cgroup-version, --new-pid-ns, --daemonize)", a)
		}
		name, _, hasEq := strings.Cut(a, "=")
		if !ExtraArgAllowlist[name] {
			return errs.Fail(errs.ExitUsage, "jailer extra_args: %q is not allowlisted (allowed: --cgroup, --resource-limit, --parent-cgroup, --netns, --cgroup-version, --new-pid-ns, --daemonize); use the dedicated jailer fields for id/exec_file/uid/gid/chroot_base_dir", name)
		}
		if name == "--new-pid-ns" || name == "--daemonize" {
			if hasEq {
				return errs.Fail(errs.ExitUsage, "jailer extra_args: %s takes no value", name)
			}
			continue
		}
		// Singleton flags: a second occurrence would silently win in
		// the jailer, hiding the first; refuse the ambiguity.
		if name == "--parent-cgroup" || name == "--netns" || name == "--cgroup-version" {
			if seenSingleton[name] {
				return errs.Fail(errs.ExitUsage, "jailer extra_args: %s given more than once", name)
			}
			seenSingleton[name] = true
		}
		value := ""
		if hasEq {
			_, value, _ = strings.Cut(a, "=")
		} else {
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") {
				return errs.Fail(errs.ExitUsage, "jailer extra_args: %s needs a value", name)
			}
			i++
			value = args[i]
		}
		if err := validateExtraValue(name, value); err != nil {
			return err
		}
	}
	return nil
}

// StageIntoChroot links or copies host files into <chroot>/root/<base> for jailed Firecracker access.
func StageIntoChroot(chrootRoot string, paths []string) (map[string]string, error) {
	return StageIntoChrootFor(chrootRoot, paths, 1000, 1000)
}

// StageIntoChrootFor stages files and makes each one usable by the
// jailer uid/gid. Staged files are hardlinks to shared host files
// (kernel, rootfs, drives) often created 0600 root; Firecracker runs
// as the jailer uid and boot-source then fails Permission denied.
// Chown to the jailer uid/gid keeps mode tight; when chown is not
// possible (non-root), add other read/write so the jailer can use it.
func StageIntoChrootFor(chrootRoot string, paths []string, uid, gid int) (map[string]string, error) {
	if err := os.MkdirAll(chrootRoot, 0o700); err != nil {
		return nil, errs.Fail(errs.ExitHost, "create jailer chroot: %v", err)
	}
	mapped := map[string]string{}
	byBase := map[string]string{}
	for _, hostPath := range paths {
		if hostPath == "" || !util.FileExists(hostPath) {
			continue
		}
		base := filepath.Base(hostPath)
		// Two different host files with the same basename would
		// silently overwrite each other in the chroot and both
		// devices would open whichever was staged last.
		if prev, ok := byBase[base]; ok {
			if prev == hostPath {
				continue
			}
			return nil, errs.Fail(errs.ExitHost,
				"cannot stage both %s and %s into the jailer chroot: same file name %q; rename one of them", prev, hostPath, base)
		}
		byBase[base] = hostPath
		dst := filepath.Join(chrootRoot, base)
		_ = os.Remove(dst)
		if err := os.Link(hostPath, dst); err != nil {
			if cerr := util.CopyFile(hostPath, dst, 0o600); cerr != nil {
				return nil, errs.Fail(errs.ExitHost, "stage %s into jailer chroot: %v", hostPath, cerr)
			}
		}
		if err := ensureJailerAccess(dst, uid, gid); err != nil {
			return nil, errs.Fail(errs.ExitHost, "stage %s into jailer chroot: %v", hostPath, err)
		}
		mapped[hostPath] = "/" + base
	}
	return mapped, nil
}

// RemoveStaleExec unlinks a prior firecracker binary in the chroot.
// A stale process can hold that inode as its running text; the jailer
// then fails to overwrite it with Text file busy. Unlink is safe: the
// old inode stays alive for the old process, new start gets a new file.
func RemoveStaleExec(chrootRoot string) error {
	err := os.Remove(filepath.Join(chrootRoot, "firecracker"))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// CleanStaleChroot removes stale jail runtime files before a start.
// A prior jail leaves /dev/net/tun, sockets and firecracker.pid in
// the chroot; the jailer then fails mknod / pid-file create with
// File exists (restart loop after a boot failure). Staged drive and
// kernel files stay; StageIntoChrootFor relinks them each start.
func CleanStaleChroot(chrootRoot string) error {
	cleanStaleSockets(chrootRoot)
	for _, rel := range []string{"dev", "firecracker.pid", filepath.Join("run", "api.sock"), filepath.Join("run", "vsock.sock"), filepath.Join("run", "uffd.sock")} {
		if err := os.RemoveAll(filepath.Join(chrootRoot, rel)); err != nil {
			return err
		}
	}
	return RemoveStaleExec(chrootRoot)
}

// ensureJailerAccess makes one staged file readable and writable by
// the jailer uid/gid. Drives need write; kernel and rootfs need read.
// Owner change on a hardlink changes the shared inode owner, which
// keeps 0600 files private to the jailer uid instead of root.
func ensureJailerAccess(path string, uid, gid int) error {
	if uid > 0 || gid > 0 {
		if err := os.Chown(path, uid, gid); err == nil {
			return os.Chmod(path, 0o644)
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	return os.Chmod(path, info.Mode().Perm()|0o066)
}

// Group implements koto jailer <verb>.
func Group(rest []string, h Hooks) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageJailerC79C)
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "status":
		a := Probe()
		jailBin := a.Path
		if jailBin == "" {
			jailBin = "missing"
		}
		util.Outf("firecracker=%s jailer=%s usable=%v cgroup_v2=%v chroot_base=%s", fc.Version(), jailBin, a.Usable, a.CgroupV2, state.StatePath("jailer"))
		if a.Usable && !a.CgroupV2 {
			util.Logf("warn  no unified cgroup v2 hierarchy at /sys/fs/cgroup; jailer cgroup_version=2 limits (cpu.max/memory.max/pids.max) will fail — mount cgroup2 or set cgroup_version=1")
		}
		if !a.Usable {
			util.Logf("warn  %s; new VM creation fails closed (jailer required by default; pass --no-jailer to opt out explicitly)", a.Reason)
		}
		return nil
	case "verify":
		fcBin, err := exec.LookPath("firecracker")
		if err != nil {
			return errs.Fail(errs.ExitHost, "firecracker not found")
		}
		a := Probe()
		if !a.Usable {
			return errs.Fail(errs.ExitHost, "%s (firecracker=%s); install the Firecracker jailer binary for chroot isolation", a.Reason, fcBin)
		}
		util.Outf("firecracker=%s jailer=%s", fcBin, a.Path)
		return nil
	case "config":
		return configCmd(args, h)
	case "cgroups":
		return cgroupsCmd(args, h)
	case "limits":
		return limitsCmd(args, h)
	case "netns":
		return netnsCmd(args, h)
	case "inspect":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageJailerInspect)
		}
		if err := ensureVMExists(h, args[0]); err != nil {
			return err
		}
		s, err := LoadSpec(args[0])
		if err != nil {
			return err
		}
		preview := BuildJailerArgs("/usr/local/bin/firecracker", args[0], "/run/firecracker.socket", s, nil)
		return cli.InspectObjects([]any{map[string]any{
			"VM":         args[0],
			"Spec":       s,
			"ChrootRoot": ChrootRoot(s, args[0]),
			"Argv":       strings.Join(preview, " "),
		}}, "")
	case "logs":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageJailerLogs)
		}
		if err := ensureVMExists(h, args[0]); err != nil {
			return err
		}
		logPath := filepath.Join(jailPath(args[0]), "jailer.log")
		data, err := os.ReadFile(logPath)
		if err != nil {
			return errs.NotFound("jailer log", logPath)
		}
		fmt.Print(string(data))
		return nil
	case "cleanup":
		force := false
		var names []string
		for _, a := range args {
			if a == "-f" || a == "--force" {
				force = true
			} else {
				names = append(names, a)
			}
		}
		if len(names) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageJailerCleanup)
		}
		args = names
		if err := ensureVMExists(h, args[0]); err != nil {
			return err
		}
		if !force {
			if data, rerr := os.ReadFile(state.StatePath("vms", args[0], "vm.json")); rerr == nil {
				if strings.Contains(string(data), `"State": "running"`) || strings.Contains(string(data), `"State":"running"`) ||
					strings.Contains(string(data), `"State": "paused"`) || strings.Contains(string(data), `"State":"paused"`) {
					return errs.Fail(errs.ExitFailed, "vm %s is running/paused; stop it first or pass --force", args[0])
				}
			}
		}
		s, err := LoadSpec(args[0])
		if err != nil {
			return err
		}
		root := filepath.Dir(ChrootRoot(s, args[0]))
		if err := os.RemoveAll(root); err != nil {
			return errs.Fail(errs.ExitFailed, "cleanup chroot %s: %v", root, err)
		}
		util.Outf("cleaned %s", root)
		return nil
	case "start", "stop":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageJailer, verb)
		}
		if verb == "start" {
			if h.Start == nil {
				return errs.Fail(errs.ExitHost, "jailer start needs the supervisor hooks")
			}
			return h.Start(args)
		}
		if h.Stop == nil {
			return errs.Fail(errs.ExitHost, "jailer stop needs the supervisor hooks")
		}
		return h.Stop(args)
	case "-h", "--help", "help":
		return nil
	default:
		return errs.Fail(errs.ExitUsage, "unknown jailer command %q", verb)
	}
}

func ensureVMExists(h Hooks, vmName string) error {
	if h.Exists == nil {
		return nil
	}
	return h.Exists(vmName)
}

func configCmd(args []string, h Hooks) error {
	if len(args) < 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageJailerConfig)
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "show":
		if len(rest) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageJailerConfigShow)
		}
		if err := ensureVMExists(h, rest[0]); err != nil {
			return err
		}
		s, err := LoadSpec(rest[0])
		if err != nil {
			return err
		}
		return cli.InspectObjects([]any{s}, "")
	case "set":
		vmName := rest[0]
		if err := ensureVMExists(h, vmName); err != nil {
			return err
		}
		s, err := LoadSpec(vmName)
		if err != nil {
			return err
		}
		if s.ChrootBaseDir == "" {
			s = DefaultSpec()
		}
		var enable, disable, newPidNS, daemonize bool
		var chrootBase, netns, cgVer, memStr, parentCgroup, cpuset, cpusetMems string
		var uid, gid, cpuQuota, pidsMax, noFile, fsizeMiB int
		fs := cli.NewFlags()
		fs.Bool("enable", &enable)
		fs.Bool("disable", &disable)
		fs.Str("chroot-base", &chrootBase)
		fs.Int("uid", &uid)
		fs.Int("gid", &gid)
		fs.Str("netns", &netns)
		fs.Bool("new-pid-ns", &newPidNS)
		fs.Bool("daemonize", &daemonize)
		fs.Str("cgroup-version", &cgVer)
		fs.Int("cgroup-cpu-quota", &cpuQuota)
		fs.Str("cgroup-memory", &memStr)
		fs.Int("cgroup-pids", &pidsMax)
		fs.Int("nofile", &noFile)
		fs.Int("fsize-mib", &fsizeMiB)
		fs.Str("parent-cgroup", &parentCgroup)
		fs.Str("cpuset", &cpuset)
		fs.Str("cpuset-mems", &cpusetMems)
		rem, err := fs.Parse(rest[1:], cli.UsageJailerConfigSet)
		if err != nil {
			return err
		}
		if len(rem) != 0 {
			return errs.Fail(errs.ExitUsage, "unexpected args: %v", rem)
		}
		if enable {
			s.Enabled = true
		}
		if disable {
			s.Enabled = false
		}
		if chrootBase != "" {
			s.ChrootBaseDir = chrootBase
		}
		if uid > 0 {
			s.UID = uid
		}
		if gid > 0 {
			s.GID = gid
		}
		if netns != "" {
			s.NetNS = netns
		}
		if parentCgroup != "" {
			s.ParentCgroup = parentCgroup
		}
		if cpuset != "" {
			s.CPUSet = cpuset
		}
		if cpusetMems != "" {
			s.CPUSetMems = cpusetMems
		}
		if newPidNS {
			s.NewPidNS = true
		}
		if daemonize {
			s.Daemonize = true
		}
		if cgVer != "" {
			if cgVer != "1" && cgVer != "2" {
				return errs.Fail(errs.ExitUsage, "invalid --cgroup-version %q (1 or 2)", cgVer)
			}
			s.CgroupVersion = cgVer
		}
		if cpuQuota > 0 {
			s.CPUQuotaUS = cpuQuota
		}
		if memStr != "" {
			mib, err := util.ParseMemory(memStr)
			if err != nil {
				return err
			}
			s.MemoryMiB = mib
		}
		if pidsMax > 0 {
			s.PidsMax = pidsMax
		}
		if noFile > 0 {
			s.NoFile = noFile
		}
		if fsizeMiB > 0 {
			s.FSizeMiB = fsizeMiB
		}
		if err := SaveSpec(vmName, s); err != nil {
			return err
		}
		util.Outf("%s jailer enabled=%v uid=%d gid=%d chroot=%s", vmName, s.Enabled, s.UID, s.GID, ChrootRoot(s, vmName))
		return nil
	default:
		return errs.Fail(errs.ExitUsage, cli.UsageJailerConfig)
	}
}

func cgroupsCmd(args []string, h Hooks) error {
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageJailerCgroups)
	}
	vmName := args[0]
	if err := ensureVMExists(h, vmName); err != nil {
		return err
	}
	s, err := LoadSpec(vmName)
	if err != nil {
		return err
	}
	var cpuQuota, pidsMax int
	var memStr string
	fs := cli.NewFlags()
	fs.Int("cpu-quota", &cpuQuota)
	fs.Str("memory", &memStr)
	fs.Int("pids", &pidsMax)
	rem, err := fs.Parse(args[1:], cli.UsageJailerCgroups)
	if err != nil {
		return err
	}
	if len(rem) != 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageJailerCgroups022E)
	}
	if cpuQuota > 0 || memStr != "" || pidsMax > 0 {
		if s.ChrootBaseDir == "" {
			s = DefaultSpec()
		}
		if cpuQuota > 0 {
			s.CPUQuotaUS = cpuQuota
		}
		if memStr != "" {
			mib, err := util.ParseMemory(memStr)
			if err != nil {
				return err
			}
			s.MemoryMiB = mib
		}
		if pidsMax > 0 {
			s.PidsMax = pidsMax
		}
		if err := SaveSpec(vmName, s); err != nil {
			return err
		}
	}
	util.Outf("cgroup_version=%s cpu_quota_us=%d memory_mib=%d pids_max=%d", s.CgroupVersion, s.CPUQuotaUS, s.MemoryMiB, s.PidsMax)
	return nil
}

func limitsCmd(args []string, h Hooks) error {
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageJailerLimits)
	}
	vmName := args[0]
	if err := ensureVMExists(h, vmName); err != nil {
		return err
	}
	s, err := LoadSpec(vmName)
	if err != nil {
		return err
	}
	var noFile, fsizeMiB int
	fs := cli.NewFlags()
	fs.Int("nofile", &noFile)
	fs.Int("fsize-mib", &fsizeMiB)
	rem, err := fs.Parse(args[1:], cli.UsageJailerLimits)
	if err != nil {
		return err
	}
	if len(rem) != 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageJailerLimits59D1)
	}
	if noFile > 0 || fsizeMiB > 0 {
		if s.ChrootBaseDir == "" {
			s = DefaultSpec()
		}
		if noFile > 0 {
			s.NoFile = noFile
		}
		if fsizeMiB > 0 {
			s.FSizeMiB = fsizeMiB
		}
		if err := SaveSpec(vmName, s); err != nil {
			return err
		}
	}
	util.Outf("nofile=%d fsize_mib=%d", s.NoFile, s.FSizeMiB)
	return nil
}

func netnsCmd(args []string, h Hooks) error {
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageJailerNetns)
	}
	vmName := args[0]
	if err := ensureVMExists(h, vmName); err != nil {
		return err
	}
	s, err := LoadSpec(vmName)
	if err != nil {
		return err
	}
	var path string
	var clear bool
	fs := cli.NewFlags()
	fs.Str("path", &path)
	fs.Bool("clear", &clear)
	rem, err := fs.Parse(args[1:], cli.UsageJailerNetns67B1)
	if err != nil {
		return err
	}
	if len(rem) != 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageJailerNetns67B1)
	}
	if path != "" || clear {
		if s.ChrootBaseDir == "" {
			s = DefaultSpec()
		}
		if clear {
			s.NetNS = ""
		} else {
			s.NetNS = path
		}
		if err := SaveSpec(vmName, s); err != nil {
			return err
		}
	}
	util.Outf("netns=%s", s.NetNS)
	return nil
}
