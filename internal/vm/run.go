package vm

import (
	"bufio"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/yourorg/koto/internal/cli"
	"github.com/yourorg/koto/internal/config"
	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/image"
	"github.com/yourorg/koto/internal/network"
	"github.com/yourorg/koto/internal/profile"
	"github.com/yourorg/koto/internal/state"
	"github.com/yourorg/koto/internal/util"
	"github.com/yourorg/koto/internal/volume"
)

// Cmds holds the functions in other packages that VM commands call.
// The dispatch layer fills it in. This keeps the vm package free of cycles.
type Cmds struct {
	StartVM   func(v *KotoVM, foreground bool) error
	Start     func(rest []string) error
	Stop      func(rest []string) error
	Restart   func(rest []string) error
	Kill      func(rest []string) error
	Pause     func(rest []string) error
	Unpause   func(rest []string) error
	Wait      func(rest []string) error
	ForceKill func(v *KotoVM)
	Exec      func(rest []string) error
	CP        func(rest []string) error
	Stats     func(rest []string) error
	Top       func(rest []string) error
	Health    func(rest []string) error
	Events    func(rest []string) error
	Snapshot  func(rest []string) error
	Jailer    func(rest []string) error
}

// RunCmd implements koto run (start is true) and koto create (start is false).
func RunCmd(rest []string, start bool, c Cmds) error {
	var detach, autoRemove bool
	var name, hostname, netName, ip, restart, envFile, memoryStr string
	var cpus int
	var envs, ports, vols, tmpfsSpecs, labels []string
	fs := cli.NewFlags()
	fs.Bool("d,detach", &detach)
	fs.Bool("rm", &autoRemove)
	fs.Str("name", &name)
	fs.Str("hostname", &hostname)
	fs.Int("cpus", &cpus)
	fs.Str("memory", &memoryStr)
	fs.Slice("e,env", &envs)
	fs.Str("env-file", &envFile)
	fs.Slice("p,publish", &ports)
	fs.Slice("v,volume", &vols)
	fs.Slice("tmpfs", &tmpfsSpecs)
	fs.Str("network,net", &netName)
	fs.Str("ip", &ip)
	fs.Str("restart", &restart)
	fs.Slice("label,l", &labels)
	fs.Plan("cpu-template,smt,hugepages,balloon,mem-hotplug,disk-size,net-rx-limit,net-tx-limit,disk-iops,disk-bw,entropy,mmds,kernel-arg,user,u,workdir,w,entrypoint,stop-signal,stop-timeout,liveness,readiness,startup,autostart,secret,config,cpuset,cpu-shares,log-max-size,log-keep,egress",
		"This run flag is specified for v1 but not built yet.")
	fs.Plan("spread,require", "Placement across machines is planned after v1.")
	fs.StopAtPositional()
	usage := cli.UsageByCmd["run"]
	if !start {
		usage = cli.UsageByCmd["create"]
	}
	args, err := fs.Parse(rest, usage)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto %s [flags] IMAGE [COMMAND...]", map[bool]string{true: "run", false: "create"}[start])
	}
	img, err := image.ResolveImage(args[0])
	if err != nil {
		return err
	}
	userCmd := args[1:]
	if len(userCmd) > 0 && userCmd[0] == "--" {
		userCmd = userCmd[1:]
	}
	command := image.MergeCommand(img, userCmd)
	if len(command) == 0 {
		return errs.Fail(errs.ExitUsage, "no command: the image has no CMD/ENTRYPOINT and no COMMAND was given")
	}
	if name == "" {
		base := img.Name
		if i := strings.LastIndex(base, "/"); i >= 0 {
			base = base[i+1:]
		}
		name = base + "-" + util.RandSuffix(4)
	}
	if err := util.ValidName("vm", name); err != nil {
		return err
	}
	if util.FileExists(JSONPath(name)) {
		return errs.Fail(errs.ExitFailed, "vm %q already exists", name)
	}
	if hostname == "" {
		hostname = name
	}
	if netName == "" {
		netName = errs.DefaultNetworkName
	}
	if restart == "" {
		restart = "no"
	}
	if restart != "no" && restart != "on-failure" && restart != "always" {
		return errs.Fail(errs.ExitUsage, "invalid --restart %q (no, on-failure or always)", restart)
	}
	// size: flags > profile > defaults (1 vCPU, 256MiB)
	memMiB := 256
	if cpus == 0 {
		cpus = 1
	}
	if pname := config.LoadHostConfig().Profile; pname != "" {
		if p, err := profile.Load(pname); err == nil {
			if cpus == 1 {
				cpus = p.CPUs
			}
			memMiB = p.MemoryMiB
		}
	}
	if memoryStr != "" {
		memMiB, err = util.ParseMemory(memoryStr)
		if err != nil {
			return err
		}
	}
	if cpus < 1 || cpus > 32 {
		return errs.Fail(errs.ExitUsage, "invalid --cpus %d (1..32)", cpus)
	}
	labelMap := map[string]string{}
	for _, l := range labels {
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			return errs.Fail(errs.ExitUsage, "invalid --label %q (want K=V)", l)
		}
		labelMap[k] = v
	}
	env := append([]string{}, envs...)
	if envFile != "" {
		fileEnv, err := readEnvFile(envFile)
		if err != nil {
			return err
		}
		env = append(fileEnv, env...)
	}
	var portMaps []network.PortMap
	for _, p := range ports {
		pm, err := network.ParsePort(p)
		if err != nil {
			return err
		}
		portMaps = append(portMaps, pm)
	}
	var mounts []VMMount
	for _, m := range vols {
		vm, err := ParseMount(m)
		if err != nil {
			return err
		}
		mounts = append(mounts, vm)
	}
	var tmpfsMounts []TmpfsMount
	for _, t := range tmpfsSpecs {
		tm, err := ParseTmpfs(t)
		if err != nil {
			return err
		}
		tmpfsMounts = append(tmpfsMounts, tm)
	}
	v := &KotoVM{
		Name: name, Hostname: hostname, Image: img.Ref().String(),
		State: "created", CPUs: cpus, MemoryMiB: memMiB,
		Env: image.MergeEnv(img.Config.Env, env), Command: command,
		Labels: labelMap, Ports: portMaps, Mounts: mounts, Tmpfs: tmpfsMounts,
		Network: netName, Restart: restart, AutoRemove: autoRemove,
		CreatedAt: util.NowStamp(), MAC: MacFor(name),
	}
	if netName != "none" {
		var n *network.Network
		if netName == errs.DefaultNetworkName {
			n, err = network.EnsureDefault()
		} else {
			n, err = network.Load(netName)
		}
		if err != nil {
			return err
		}
		if ip == "" {
			used := usedIPs(n.Name)
			ip, err = network.NextFreeIP(n, used)
			if err != nil {
				return err
			}
		} else {
			_, ipnet, perr := net.ParseCIDR(n.Subnet)
			if perr != nil || !ipnet.Contains(net.ParseIP(ip)) || ip == n.Gateway {
				return errs.Fail(errs.ExitUsage, "--ip %s is not a free address inside %s (%s)", ip, n.Name, n.Subnet)
			}
			for _, other := range List() {
				if other.Network == n.Name && other.IP == ip {
					return errs.Fail(errs.ExitFailed, "ip %s is already used by vm %s", ip, other.Name)
				}
			}
		}
		v.IP = ip
		n.Members = util.AppendUnique(n.Members, name)
		_ = network.Save(n)
	} else if ip != "" {
		return errs.Fail(errs.ExitUsage, "--ip needs a network (not none)")
	}
	if err := os.MkdirAll(Dir(name), 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	if err := Save(v); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	state.EmitEvent("vm", name, "create", img.Ref().String())
	if !start {
		util.Outf("%s", name)
		return nil
	}
	if err := c.StartVM(v, !detach); err != nil {
		return err
	}
	if detach {
		util.Outf("%s", name)
	}
	return nil
}

// usedIPs returns the addresses that VMs on one network already hold.
func usedIPs(netName string) []string {
	var out []string
	for _, v := range List() {
		if v.Network == netName && v.IP != "" {
			out = append(out, v.IP)
		}
	}
	return out
}

// ParseMount reads SRC:DST[:ro]. SRC is a volume name or a host folder.
func ParseMount(s string) (VMMount, error) {
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return VMMount{}, errs.Fail(errs.ExitUsage, "invalid mount %q (want SRC:DST[:ro])", s)
	}
	m := VMMount{Dest: parts[1]}
	if len(parts) == 3 {
		if parts[2] != "ro" && parts[2] != "rw" {
			return VMMount{}, errs.Fail(errs.ExitUsage, "invalid mount option %q (ro or rw)", parts[2])
		}
		m.RO = parts[2] == "ro"
	}
	src := parts[0]
	if strings.HasPrefix(src, "/") || strings.HasPrefix(src, "./") || strings.HasPrefix(src, "../") || src == "." || strings.HasPrefix(src, "~/") {
		if strings.HasPrefix(src, "~/") {
			src = filepath.Join(os.Getenv("HOME"), src[2:])
		}
		abs, err := filepath.Abs(src)
		if err != nil {
			return VMMount{}, errs.Fail(errs.ExitUsage, "invalid host path %q", src)
		}
		st, err := os.Stat(abs)
		if err != nil || !st.IsDir() {
			return VMMount{}, errs.Fail(errs.ExitUsage, "host folder %q does not exist (host mounts are folders, packed into a drive at start)", abs)
		}
		m.HostPath = abs
	} else {
		if _, err := volume.Load(src); err != nil {
			return VMMount{}, err
		}
		m.Volume = src
	}
	if !strings.HasPrefix(m.Dest, "/") {
		return VMMount{}, errs.Fail(errs.ExitUsage, "mount destination %q must be absolute", m.Dest)
	}
	return m, nil
}

// ParseTmpfs reads PATH[:size=N].
func ParseTmpfs(s string) (TmpfsMount, error) {
	path, opts, _ := strings.Cut(s, ":")
	t := TmpfsMount{Path: path}
	if !strings.HasPrefix(path, "/") {
		return t, errs.Fail(errs.ExitUsage, "tmpfs path %q must be absolute", path)
	}
	if opts != "" {
		for _, o := range strings.Split(opts, ",") {
			k, v, ok := strings.Cut(o, "=")
			if ok && k == "size" {
				b, err := util.ParseSize(v)
				if err != nil {
					return t, err
				}
				t.SizeBytes = b
			}
		}
	}
	return t, nil
}

func readEnvFile(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errs.Fail(errs.ExitUsage, "cannot read --env-file %s: %v", path, err)
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.Contains(line, "=") {
			return nil, errs.Fail(errs.ExitUsage, "invalid env line %q (want K=V)", line)
		}
		out = append(out, line)
	}
	return out, nil
}
