package vm

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/config"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/jailer"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/profile"
	"github.com/coffeeinit/koto/internal/security"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/volume"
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
	var detach, autoRemove, smt, trackDirty, entropy, mmds, useJailer, noJailer, allowLocalhost bool
	var name, hostname, netName, ip, restart, envFile, memoryStr string
	var user, workdir, entrypointStr, stopSignal, cpuTemplate, cpuConfigPath, hugePages string
	var balloonStr, memHotplugStr, pullPolicy, ymlFile string
	var seccompMode, seccompFilter, egress, networkingMode, cgroupMem string
	var cpus, stopTimeout, pcieHotplugPorts, jailerUID, jailerGID, cgroupCPU int
	var envs, ports, vols, tmpfsSpecs, labels, kernelArgs []string
	var dnsList, egressAllow, egressDeny, inboundAllow, extraNetworks []string

	fs := cli.NewFlags()
	fs.Bool("d,detach", &detach)
	fs.Bool("rm", &autoRemove)
	fs.Str("name", &name)
	fs.Str("hostname", &hostname)
	fs.Int("cpus", &cpus)
	fs.Str("memory", &memoryStr)
	fs.Str("pull", &pullPolicy)
	fs.Str("f,file", &ymlFile)
	fs.Slice("e,env", &envs)
	fs.Str("env-file", &envFile)
	fs.Slice("p,publish", &ports)
	fs.Slice("v,volume", &vols)
	fs.Slice("tmpfs", &tmpfsSpecs)
	var writableOverlay string
	fs.Str("writable-overlay", &writableOverlay)
	fs.Str("network,net", &netName)
	fs.Str("ip", &ip)
	fs.Slice("extra-network", &extraNetworks)
	fs.Str("restart", &restart)
	fs.Slice("label,l", &labels)

	// OCI & Firecracker v1.19.0 flags
	fs.Str("u,user", &user)
	fs.Str("w,workdir", &workdir)
	fs.Str("entrypoint", &entrypointStr)
	fs.Str("stop-signal", &stopSignal)
	fs.Int("stop-timeout", &stopTimeout)
	fs.Str("cpu-template", &cpuTemplate)
	fs.Str("cpu-config", &cpuConfigPath)
	fs.Bool("smt", &smt)
	fs.Str("huge-pages,hugepages", &hugePages)
	fs.Int("pcie-hotplug-ports", &pcieHotplugPorts)
	fs.Bool("track-dirty-pages", &trackDirty)
	fs.Slice("kernel-arg", &kernelArgs)
	fs.Bool("entropy", &entropy)
	fs.Bool("mmds", &mmds)
	fs.Str("balloon", &balloonStr)
	var balloonStatsInterval int
	fs.Int("balloon-stats-interval", &balloonStatsInterval)
	fs.Str("mem-hotplug", &memHotplugStr)

	// Security & Isolation flags (CLI parity when no koto.yml is referenced)
	// The jailer is on by default for new VMs when a usable jailer binary
	// is present; --jailer requests it explicitly (fail closed when
	// unavailable) and --no-jailer opts out.
	fs.Bool("jailer", &useJailer)
	fs.Bool("no-jailer", &noJailer)
	fs.Int("jailer-uid", &jailerUID)
	fs.Int("jailer-gid", &jailerGID)
	fs.Int("cgroup-cpu", &cgroupCPU)
	fs.Str("cgroup-mem", &cgroupMem)
	fs.Str("seccomp", &seccompMode)
	fs.Str("seccomp-filter", &seccompFilter)
	fs.Str("egress", &egress)
	fs.Str("networking", &networkingMode)
	fs.Slice("egress-allow,allow-out", &egressAllow)
	fs.Slice("egress-deny", &egressDeny)
	fs.Slice("inbound-allow,allow-in", &inboundAllow)
	var ttlStr, profileName string
	var firewallWiden, forceCapacity bool
	var replicas int
	fs.Str("ttl,timeout", &ttlStr)
	fs.Str("profile", &profileName)
	fs.Bool("firewall-widen", &firewallWiden)
	fs.Int("replicas", &replicas)
	fs.Bool("force-capacity", &forceCapacity)
	fs.Bool("allow-localhost", &allowLocalhost)
	fs.Slice("dns", &dnsList)

	var liveness, readiness, startup, cpuset, diskSize, logMaxSize string
	var autostart bool
	var cpuShares, logKeep int
	var secretFiles, configFiles []string
	fs.Str("liveness", &liveness)
	fs.Str("readiness", &readiness)
	fs.Str("startup", &startup)
	fs.Bool("autostart", &autostart)
	fs.Str("cpuset", &cpuset)
	fs.Int("cpu-shares", &cpuShares)
	fs.Str("disk-size", &diskSize)
	fs.Str("log-max-size", &logMaxSize)
	fs.Int("log-keep", &logKeep)
	fs.Slice("secret", &secretFiles)
	fs.Slice("config", &configFiles)
	var netRxLimit, netTxLimit, diskBW, diskIOPS string
	fs.Str("net-rx-limit", &netRxLimit)
	fs.Str("net-tx-limit", &netTxLimit)
	fs.Str("disk-bw", &diskBW)
	fs.Str("disk-iops", &diskIOPS)
	fs.Plan("spread,require", "Placement across machines is planned after v1 (v2).")
	fs.StopAtPositional()

	usage := cli.UsageByCmd["run"]
	if !start {
		usage = cli.UsageByCmd["create"]
	}
	args, err := fs.Parse(rest, usage)
	if err != nil {
		return err
	}
	// Jailer choice from the CLI alone, captured before koto.yml hydration
	// fills unset values: jailer-only flags imply an explicit request, and
	// --jailer=false is an explicit opt-out like --no-jailer.
	cliJailerImplied := jailerUID > 0 || jailerGID > 0 || cgroupCPU > 0 || cgroupMem != "" || cpuset != "" || cpuShares > 0
	cliJailerOff := noJailer || (fs.Seen("jailer") && !useJailer)

	// Optional koto.yml loading: -f hydrates unset parameters. A cwd
	// koto.yml is only auto-loaded when NO image argument was given
	// (project run); otherwise an unrelated recipe in the cwd would
	// hijack e.g. `koto run nginx:alpine` with its cmd/workdir
	// (nginx entrypoint + /bin/sh exited 0, nothing listening).
	var loadedYML *image.KotoYML
	resolvedYMLPath := ymlFile
	if resolvedYMLPath == "" && len(args) == 0 {
		for _, cand := range []string{"koto.yml", "koto.yaml"} {
			if util.FileExists(cand) {
				resolvedYMLPath = cand
				break
			}
		}
	}
	if resolvedYMLPath != "" {
		if y, yerr := image.LoadKotoYML(resolvedYMLPath); yerr == nil {
			loadedYML = y
		} else if ymlFile != "" {
			return yerr
		}
	}

	imageArg := ""
	var userCmd []string
	if len(args) > 0 {
		imageArg = args[0]
		userCmd = args[1:]
	} else if ymlFile != "" && loadedYML != nil {
		// Allow `koto run -f koto.yml` when koto.yml defines an image or single service.
		if prof, ok := loadedYML.ResolveRunProfile(""); ok && prof.Image != "" {
			imageArg = prof.Image
		} else if len(loadedYML.Images) == 1 {
			imageArg = loadedYML.Images[0].Name
		}
	}
	if imageArg == "" {
		return errs.Fail(errs.ExitUsage, cli.UsageRoot8855, map[bool]string{true: "run", false: "create"}[start])
	}
	if replicas != 0 {
		if replicas < 1 || replicas > 1000 {
			return errs.Fail(errs.ExitUsage, "invalid --replicas %d (1..1000)", replicas)
		}
		if replicas > 1 {
			return runReplicas(rest, imageArg, name, replicas, len(ports) > 0, start, c)
		}
	}

	// Hydrate unset VM/network/security options from koto.yml when available (CLI flags win).
	var ymlKernel string
	var isolateLocalhostPtr *bool
	var ymlJailerChoice *bool // nil: koto.yml says nothing about the jailer
	if loadedYML != nil {
		prof, ok := loadedYML.ResolveRunProfile(imageArg)
		if !ok && len(loadedYML.Images) > 0 {
			for _, yi := range loadedYML.Images {
				if yi.Name == imageArg {
					prof = loadedYML.DefaultRun
					ok = true
					break
				}
			}
		}
		if ok {
			if cpus == 0 && prof.CPUs > 0 {
				cpus = prof.CPUs
			}
			if memoryStr == "" && prof.Memory != "" {
				memoryStr = prof.Memory
			}
			if cpuTemplate == "" && prof.CPUTemplate != "" {
				cpuTemplate = prof.CPUTemplate
			}
			if cpuConfigPath == "" && prof.CPUConfig != "" {
				cpuConfigPath = prof.CPUConfig
			}
			if !smt && prof.SMT {
				smt = true
			}
			if hugePages == "" && prof.HugePages != "" {
				hugePages = prof.HugePages
			}
			if !trackDirty && prof.TrackDirtyPages {
				trackDirty = true
			}
			if pcieHotplugPorts == 0 && prof.PCIeHotplugPorts > 0 {
				pcieHotplugPorts = prof.PCIeHotplugPorts
			}
			if netName == "" && len(prof.Networks) > 0 {
				netName = prof.Networks[0]
			}
			if restart == "" && prof.Restart != "" {
				restart = prof.Restart
			}
			if hostname == "" && prof.Hostname != "" {
				hostname = prof.Hostname
			}
			if user == "" && prof.User != "" {
				user = prof.User
			}
			if workdir == "" && prof.WorkingDir != "" {
				workdir = prof.WorkingDir
			}
			if stopSignal == "" && prof.StopSignal != "" {
				stopSignal = prof.StopSignal
			}
			if stopTimeout == 0 && prof.StopTimeout > 0 {
				stopTimeout = prof.StopTimeout
			}
			if len(ports) == 0 && len(prof.Ports) > 0 {
				ports = append(ports, prof.Ports...)
			}
			if len(vols) == 0 && len(prof.Volumes) > 0 {
				vols = append(vols, prof.Volumes...)
			}
			if len(tmpfsSpecs) == 0 && len(prof.Tmpfs) > 0 {
				tmpfsSpecs = append(tmpfsSpecs, prof.Tmpfs...)
			}
			if len(dnsList) == 0 && len(prof.DNS) > 0 {
				dnsList = append(dnsList, prof.DNS...)
			}
			if egress == "" && prof.Egress != "" {
				egress = prof.Egress
			}
			if len(egressAllow) == 0 && len(prof.EgressAllow) > 0 {
				egressAllow = append(egressAllow, prof.EgressAllow...)
			}
			if len(egressDeny) == 0 && len(prof.EgressDeny) > 0 {
				egressDeny = append(egressDeny, prof.EgressDeny...)
			}
			if len(inboundAllow) == 0 && len(prof.InboundAllow) > 0 {
				inboundAllow = append(inboundAllow, prof.InboundAllow...)
			}
			if ttlStr == "" && prof.TTL != "" {
				ttlStr = prof.TTL
			}
			if profileName == "" && prof.Profile != "" {
				profileName = prof.Profile
			}
			if !allowLocalhost && prof.IsolateLocalhost != nil {
				vBool := *prof.IsolateLocalhost
				isolateLocalhostPtr = &vBool
			}
			if seccompMode == "" && prof.Seccomp != "" {
				seccompMode = prof.Seccomp
			}
			if prof.Jailer != nil {
				enabled := prof.Jailer.Enabled
				ymlJailerChoice = &enabled
				// Inherit jailer parameters only when the jailer may end
				// up on; a CLI opt-out (--no-jailer) wins over koto.yml.
				if enabled && !cliJailerOff {
					if jailerUID == 0 && prof.Jailer.UID > 0 {
						jailerUID = prof.Jailer.UID
					}
					if jailerGID == 0 && prof.Jailer.GID > 0 {
						jailerGID = prof.Jailer.GID
					}
					if cgroupMem == "" && prof.Jailer.CgroupMem != "" {
						cgroupMem = prof.Jailer.CgroupMem
					}
				}
			}
			if prof.Kernel != "" {
				ymlKernel = prof.Kernel
			}
			if len(userCmd) == 0 && len(prof.Command) > 0 {
				userCmd = prof.Command
			}
			if len(envs) == 0 && len(prof.Env) > 0 {
				keys := make([]string, 0, len(prof.Env))
				for ek := range prof.Env {
					keys = append(keys, ek)
				}
				sort.Strings(keys)
				for _, ek := range keys {
					envs = append(envs, ek+"="+prof.Env[ek])
				}
			}
		}
	}

	// Pure flag validation first: a usage error must not trigger an image
	// pull/build (or fail with a misleading image error) on the way.
	if stopTimeout < 0 {
		return errs.Fail(errs.ExitUsage, "invalid --stop-timeout %d (must be >= 0)", stopTimeout)
	}
	if jailerUID < 0 || jailerGID < 0 || cgroupCPU < 0 {
		return errs.Fail(errs.ExitUsage, "invalid jailer/cgroup value: --jailer-uid, --jailer-gid and --cgroup-cpu must be >= 0")
	}
	if useJailer && noJailer {
		return errs.Fail(errs.ExitUsage, "--jailer and --no-jailer cannot be combined; pass only one")
	}
	if cliJailerOff && cliJailerImplied {
		return errs.Fail(errs.ExitUsage, "--no-jailer cannot be combined with --jailer-uid, --jailer-gid, --cgroup-cpu, --cgroup-mem, --cpuset or --cpu-shares (they need the jailer)")
	}
	// Decide jailer enablement for this new VM: CLI choice wins over
	// koto.yml, which wins over the default (on when a usable jailer
	// binary is present, warned fallback when it is not). Resolved here
	// so an explicit request fails before any image pull/build; the
	// fallback warning is printed once the VM record exists.
	if profileName == "ai-agent" && cliJailerOff {
		return errs.Fail(errs.ExitUsage, "profile ai-agent requires the jailer; --no-jailer contradicts it (drop the profile or the flag)")
	}
	jailerChoiceForVM := jailerDefault
	switch {
	case cliJailerOff:
		jailerChoiceForVM = jailerOff
	case profileName == "ai-agent":
		// AI agents run untrusted code: jailer is mandatory, fail
		// closed when the binary is unusable instead of silently
		// running unjailed.
		jailerChoiceForVM = jailerOn
	case useJailer || cliJailerImplied:
		jailerChoiceForVM = jailerOn
	case ymlJailerChoice != nil && *ymlJailerChoice:
		jailerChoiceForVM = jailerOn
	case ymlJailerChoice != nil:
		jailerChoiceForVM = jailerOff
	}
	var jailerAvail jailer.Availability
	if jailerChoiceForVM != jailerOff {
		jailerAvail = jailer.Probe()
	}
	jailerEnabled, jailerWarning, jerr := resolveJailer(jailerChoiceForVM, jailerAvail)
	if jerr != nil {
		return jerr
	}
	if cpus < 0 || cpus > 64 {
		return errs.Fail(errs.ExitUsage, "invalid --cpus %d (1..64, Firecracker 1.19 max)", cpus)
	}
	if workdir != "" && !strings.HasPrefix(workdir, "/") {
		return errs.Fail(errs.ExitUsage, "invalid --workdir %q (must be an absolute guest path)", workdir)
	}
	if entrypointStr != "" && len(strings.Fields(entrypointStr)) == 0 {
		return errs.Fail(errs.ExitUsage, "invalid --entrypoint %q (empty)", entrypointStr)
	}
	for _, d := range dnsList {
		if net.ParseIP(d) == nil {
			return errs.Fail(errs.ExitUsage, "invalid --dns %q (want an IP address)", d)
		}
	}
	for _, e := range envs {
		if k, _, ok := strings.Cut(e, "="); !ok || k == "" || strings.ContainsAny(k, " \t") {
			return errs.Fail(errs.ExitUsage, "invalid --env %q (want K=V)", e)
		}
	}
	for _, p := range ports {
		if _, err := network.ParsePort(p); err != nil {
			return err
		}
	}

	if writableOverlay != "" {
		vol, verr := volume.Load(writableOverlay)
		if verr != nil {
			return errs.Fail(errs.ExitUsage, "--writable-overlay %q: volume not found (create it first: koto volume create --format ext4 %s)", writableOverlay, writableOverlay)
		}
		if vol.EffectiveFormat() != "ext4" || vol.ReadOnly {
			return errs.Fail(errs.ExitUsage, "--writable-overlay %q must be a writable ext4 volume (format=%s readOnly=%v)", writableOverlay, vol.EffectiveFormat(), vol.ReadOnly)
		}
	}
	img, err := image.EnsureImageForRun(imageArg, ymlFile, pullPolicy)
	if err != nil {
		return err
	}
	if entrypointStr != "" {
		imgCopy := *img
		imgCopy.Config.Entrypoint = strings.Fields(entrypointStr)
		img = &imgCopy
	}
	if len(userCmd) > 0 && userCmd[0] == "--" {
		userCmd = userCmd[1:]
	}
	command := image.MergeCommand(img, userCmd)
	storedCmd := userCmd
	if len(storedCmd) == 0 {
		storedCmd = img.Config.Cmd
	}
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
	for _, f := range append(append([]string{}, secretFiles...), configFiles...) {
		if _, err := os.Stat(f); err != nil {
			return errs.Fail(errs.ExitUsage, "--secret/--config file %s: %v", f, err)
		}
	}
	if autostart && restart == "no" {
		restart = "always"
	}
	if restart != "no" && restart != "on-failure" && restart != "always" {
		return errs.Fail(errs.ExitUsage, "invalid --restart %q (no, on-failure or always)", restart)
	}
	rxLimiter, err := bucketSpec{bwFlag: "net-rx-limit", bwSize: netRxLimit}.build()
	if err != nil {
		return err
	}
	txLimiter, err := bucketSpec{bwFlag: "net-tx-limit", bwSize: netTxLimit}.build()
	if err != nil {
		return err
	}
	rootLimiter, err := bucketSpec{bwFlag: "disk-bw", bwSize: diskBW, opsFlag: "disk-iops", opsSize: diskIOPS}.build()
	if err != nil {
		return err
	}
	if diskSize != "" {
		if n, perr := util.ParseSize(diskSize); perr != nil || n < 16<<20 {
			return errs.Fail(errs.ExitUsage, "invalid --disk-size %q (want >=16M, e.g. 2G)", diskSize)
		}
	}
	if logMaxSize != "" {
		if n, perr := util.ParseSize(logMaxSize); perr != nil || n < 4096 {
			return errs.Fail(errs.ExitUsage, "invalid --log-max-size %q (want >=4k, e.g. 10M)", logMaxSize)
		}
	}
	if logKeep < 0 || logKeep > 100 {
		return errs.Fail(errs.ExitUsage, "invalid --log-keep %d (0..100)", logKeep)
	}
	if cpuShares < 0 || cpuShares > 10000 {
		return errs.Fail(errs.ExitUsage, "invalid --cpu-shares %d (1..10000)", cpuShares)
	}
	if cpuset != "" && !validCPUSet(cpuset) {
		return errs.Fail(errs.ExitUsage, "invalid --cpuset %q (want e.g. 0,2-3)", cpuset)
	}

	// Resolve built-in CPU template or custom /cpu-config template (via file or koto.yml cpu_templates)
	var customCPU *fc.CpuConfig
	if cpuConfigPath != "" {
		if loadedYML != nil {
			if c, ok := loadedYML.CustomCPUTemplates[cpuConfigPath]; ok {
				cp := c
				customCPU = &cp
			}
		}
		if customCPU == nil {
			cfgPath := cpuConfigPath
			if !filepath.IsAbs(cfgPath) && resolvedYMLPath != "" && !util.FileExists(cfgPath) {
				cand := filepath.Join(filepath.Dir(resolvedYMLPath), cfgPath)
				if util.FileExists(cand) {
					cfgPath = cand
				}
			}
			data, rerr := os.ReadFile(cfgPath)
			if rerr != nil {
				return errs.Fail(errs.ExitUsage, "cannot read --cpu-config %s: %v", cpuConfigPath, rerr)
			}
			var parsed fc.CpuConfig
			if jerr := json.Unmarshal(data, &parsed); jerr != nil {
				return errs.Fail(errs.ExitUsage, "invalid --cpu-config JSON %s: %v", cfgPath, jerr)
			}
			customCPU = &parsed
		}
	}
	if cpuTemplate != "" && !fc.IsValidCPUTemplate(cpuTemplate) {
		if loadedYML != nil {
			if c, ok := loadedYML.CustomCPUTemplates[cpuTemplate]; ok {
				cp := c
				customCPU = &cp
				cpuTemplate = ""
			}
		}
		if cpuTemplate != "" && customCPU == nil {
			return errs.Fail(errs.ExitUsage, "invalid --cpu-template %q (valid: %s)", cpuTemplate, strings.Join(fc.ValidCPUTemplates, ", "))
		}
	}
	if hugePages != "" && !fc.IsValidHugePages(hugePages) {
		return errs.Fail(errs.ExitUsage, "invalid --huge-pages %q (valid: None, Transparent, 2M)", hugePages)
	}
	if pcieHotplugPorts < 0 || pcieHotplugPorts > 31 {
		return errs.Fail(errs.ExitUsage, "invalid --pcie-hotplug-ports %d (0..31)", pcieHotplugPorts)
	}

	// Canonical --networking deny|allowlist|allow-all (koto.yml
	// networking: parity). Legacy --egress still works; both = error.
	if networkingMode != "" {
		if fs.Seen("egress") {
			return errs.Fail(errs.ExitUsage, "--networking cannot be combined with legacy --egress; keep only --networking deny|allowlist|allow-all")
		}
		switch networkingMode {
		case network.NetworkingDeny:
			if len(egressAllow) > 0 || len(inboundAllow) > 0 {
				return errs.Fail(errs.ExitUsage, "--networking deny with --allow-out/--allow-in is contradictory; use --networking allowlist")
			}
			egress = "none"
		case network.NetworkingAllowlist:
			if len(egressAllow) == 0 && len(inboundAllow) == 0 {
				return errs.Fail(errs.ExitUsage, "--networking allowlist requires --allow-out or --allow-in (or the image baked allowlist)")
			}
			egress = "restricted"
			if len(egressAllow) == 0 {
				egress = "none"
			}
		case network.NetworkingAllowAll:
			egress = "nat"
		default:
			return errs.Fail(errs.ExitUsage, "invalid --networking %q (deny|allowlist|allow-all)", networkingMode)
		}
	}
	// Validate egress policy if supplied
	if egress != "" && egress != "nat" && egress != "none" && egress != "restricted" {
		return errs.Fail(errs.ExitUsage, "invalid --egress %q (nat|none|restricted)", egress)
	}
	if _, err := network.ValidateAllowEntries(append(append([]string{}, egressAllow...), inboundAllow...)); err != nil {
		return err
	}
	if profileName != "" && profileName != "ai-agent" {
		return errs.Fail(errs.ExitUsage, "unknown --profile %q (ai-agent)", profileName)
	}
	if profileName == "ai-agent" && len(ports) > 0 {
		return errs.Fail(errs.ExitUsage, "profile ai-agent forbids published ports (remove -p or drop the profile)")
	}
	ttlSeconds := 0
	if ttlStr != "" {
		d, derr := time.ParseDuration(ttlStr)
		if derr != nil || d <= 0 {
			return errs.Fail(errs.ExitUsage, "invalid --ttl %q (e.g. 30m, 2h)", ttlStr)
		}
		ttlSeconds = int(d.Seconds())
	} else if profileName == "ai-agent" {
		ttlSeconds = 1800
	}
	// Deny-by-default egress for new VMs: open NAT only when the user
	// wrote egress: nat / --egress nat, or explicitly chose a network
	// whose record says outbound: nat.
	if egress == "" {
		if len(egressAllow) > 0 {
			egress = "restricted"
		} else if netName != "" && netName != "none" && netName != errs.DefaultNetworkName {
			if nrec, nerr := network.Load(netName); nerr == nil && network.EffectiveOutbound(nrec) == "nat" {
				egress = "nat"
			} else {
				egress = "none"
			}
		} else {
			egress = "none"
		}
	}
	// Image-level policy: inherit baked policy; run-time may only
	// narrow it. Widening needs explicit --firewall-widen (warns).
	if img.Config.Policy != nil {
		pol := img.Config.Policy
		widening := network.WideningEntries(egressAllow, pol.AllowOut)
		wideningIn := network.WideningEntries(inboundAllow, pol.AllowIn)
		egressWiden := egress == "nat" && pol.Default != "nat"
		if (len(widening) > 0 || len(wideningIn) > 0 || egressWiden) && !firewallWiden {
			return errs.Fail(errs.ExitUsage,
				"run would widen image %s baked firewall policy (%s): widening allow_out=%v allow_in=%v egress_nat=%v; narrow the request, rebuild the image with the new allowlist, or pass --firewall-widen to override explicitly",
				img.Ref().String(), pol.Summary(), widening, wideningIn, egressWiden)
		}
		if firewallWiden && (len(widening) > 0 || len(wideningIn) > 0 || egressWiden) {
			util.Logf("warning: --firewall-widen overrides image %s baked firewall policy (%s)", img.Ref().String(), pol.Summary())
			state.EmitEvent("vm", name, "firewall-widen", img.Ref().String())
		}
		if len(egressAllow) == 0 && len(pol.AllowOut) > 0 && egress != "nat" {
			egressAllow = append([]string{}, pol.AllowOut...)
			egress = "restricted"
		}
		if len(inboundAllow) == 0 && len(pol.AllowIn) > 0 {
			inboundAllow = append([]string{}, pol.AllowIn...)
		}
		if pol.Default == "nat" && egress == "none" && len(egressAllow) == 0 {
			// Image baked open egress; VM deny-default still wins
			// unless user explicitly asked nat (handled above).
		}
	}
	// Baked profile travels with the image: an ai-agent image run
	// without --profile still gets profile rules (jailer mandatory
	// fail-closed, no published ports, TTL, size defaults below).
	if profileName == "" && img.Config.Policy != nil && img.Config.Policy.Profile != "" {
		profileName = img.Config.Policy.Profile
		if profileName == "ai-agent" {
			if cliJailerOff {
				return errs.Fail(errs.ExitUsage, "image %s baked profile ai-agent requires the jailer; --no-jailer contradicts it", img.Ref().String())
			}
			if len(ports) > 0 {
				return errs.Fail(errs.ExitUsage, "image %s baked profile ai-agent forbids published ports (remove -p)", img.Ref().String())
			}
			if !jailerEnabled {
				if _, _, jerr := resolveJailer(jailerOn, jailer.Probe()); jerr != nil {
					return jerr
				}
				jailerEnabled = true
			}
			if ttlSeconds == 0 {
				ttlSeconds = 1800
			}
		}
	}
	if allowLocalhost {
		bFalse := false
		isolateLocalhostPtr = &bFalse
	}

	// Validate seccomp mode & filter file
	if seccompMode != "" {
		normSec, serr := security.NormalizeMode(seccompMode)
		if serr != nil {
			return serr
		}
		seccompMode = normSec
	} else {
		seccompMode = "advanced"
	}
	if seccompFilter != "" {
		if err := security.ValidateFilterFile(seccompFilter); err != nil {
			return err
		}
	}

	// Build the jailer spec when resolved on (explicitly, via koto.yml,
	// or by default with a usable jailer binary). The spec is stored on
	// the new VM record, so later starts honour this decision even if
	// the host's jailer availability changes.
	var jailSpec *jailer.Spec
	if jailerEnabled {
		sp := jailer.DefaultSpec()
		sp.Enabled = true
		if jailerUID > 0 {
			sp.UID = jailerUID
		}
		if jailerGID > 0 {
			sp.GID = jailerGID
		}
		if cgroupCPU > 0 {
			sp.CPUQuotaUS = cgroupCPU
		}
		sp.CPUSet = cpuset
		sp.CPUWeight = cpuShares
		if cgroupMem != "" {
			cgMiB, cerr := util.ParseMemory(cgroupMem)
			if cerr != nil {
				return cerr
			}
			sp.MemoryMiB = cgMiB
		}
		jailSpec = &sp
	}

	// size: flags > profile > defaults (1 vCPU, 256MiB;
	// ai-agent profile: 2 vCPU, 512MiB)
	memMiB := 256
	if profileName == "ai-agent" {
		memMiB = 512
		if cpus == 0 {
			cpus = 2
		}
	}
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
	if cpus < 1 || cpus > 64 {
		return errs.Fail(errs.ExitUsage, "invalid --cpus %d (1..64, Firecracker 1.19 max)", cpus)
	}
	labelMap := map[string]string{}
	for _, l := range labels {
		k, v, ok := strings.Cut(l, "=")
		if !ok || k == "" {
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
	for _, e := range env {
		if k, _, ok := strings.Cut(e, "="); !ok || k == "" || strings.ContainsAny(k, " \t") {
			return errs.Fail(errs.ExitUsage, "invalid --env %q (want K=V)", e)
		}
	}
	if memMiB < 16 {
		return errs.Fail(errs.ExitUsage, "invalid --memory %dMiB (minimum 16MiB)", memMiB)
	}
	var portMaps []network.PortMap
	for _, p := range ports {
		pm, err := network.ParsePort(p)
		if err != nil {
			return err
		}
		for _, prev := range portMaps {
			if network.PortsConflict(prev, pm) {
				return errs.Fail(errs.ExitUsage, "published ports %s and %s conflict on the host", prev.String(), pm.String())
			}
		}
		if err := checkPortConflict(pm, "", -1); err != nil {
			return err
		}
		portMaps = append(portMaps, pm)
	}
	var mounts []VMMount
	for _, m := range vols {
		vmMount, err := ParseMount(m)
		if err != nil {
			return err
		}
		for _, prev := range mounts {
			if prev.Dest == vmMount.Dest {
				return errs.Fail(errs.ExitUsage, "duplicate mount destination %q", vmMount.Dest)
			}
		}
		mounts = append(mounts, vmMount)
	}
	for _, grp := range []struct {
		files []string
		dest  string
		dir   string
	}{{secretFiles, "/run/secrets", "secrets"}, {configFiles, "/run/configs", "configs"}} {
		if len(grp.files) == 0 {
			continue
		}
		stage := filepath.Join(Dir(name), grp.dir)
		if err := os.MkdirAll(stage, 0o700); err != nil {
			return errs.Fail(errs.ExitFailed, "stage %s: %v", grp.dest, err)
		}
		seen := map[string]bool{}
		for _, f := range grp.files {
			base := filepath.Base(f)
			if seen[base] {
				return errs.Fail(errs.ExitUsage, "duplicate %s file name %q", grp.dest, base)
			}
			seen[base] = true
			data, rerr := os.ReadFile(f)
			if rerr != nil {
				return errs.Fail(errs.ExitUsage, "read %s: %v", f, rerr)
			}
			if werr := os.WriteFile(filepath.Join(stage, base), data, 0o600); werr != nil {
				return errs.Fail(errs.ExitFailed, "stage %s: %v", f, werr)
			}
		}
		mounts = append(mounts, VMMount{HostPath: stage, Dest: grp.dest, RO: true})
	}
	var tmpfsMounts []TmpfsMount
	for _, t := range tmpfsSpecs {
		tm, err := ParseTmpfs(t)
		if err != nil {
			return err
		}
		for _, prev := range tmpfsMounts {
			if prev.Path == tm.Path {
				return errs.Fail(errs.ExitUsage, "duplicate tmpfs path %q", tm.Path)
			}
		}
		tmpfsMounts = append(tmpfsMounts, tm)
	}

	var balloonCfg *BalloonConfig
	if balloonStr != "" {
		targetMiB, err := util.ParseMemory(balloonStr)
		if err != nil {
			return err
		}
		if targetMiB > memMiB {
			return errs.Fail(errs.ExitUsage, "invalid --balloon %q (larger than --memory %dMiB)", balloonStr, memMiB)
		}
		interval := balloonStatsInterval
		if interval == 0 {
			interval = 1 // stats on by default so vm balloon stats works
		}
		balloonCfg = &BalloonConfig{TargetMiB: targetMiB, DeflateOnOOM: true, StatsPollingIntervalS: interval}
	}
	var hotplugCfg *MemoryHotplugConfig
	if memHotplugStr != "" {
		totalMiB, err := util.ParseMemory(memHotplugStr)
		if err != nil {
			return err
		}
		hotplugCfg = &MemoryHotplugConfig{TotalSizeMiB: totalMiB}
	}
	var entropyCfg *EntropyConfig
	if entropy {
		entropyCfg = &EntropyConfig{Enabled: true}
	}
	var mmdsCfg *MMDSConfig
	if mmds {
		ifaces := []string{}
		if netName != "none" {
			ifaces = []string{"eth0"}
		}
		mmdsCfg = &MMDSConfig{Enabled: true, Version: "V2", IPv4Address: "169.254.169.254", Interfaces: ifaces, DisableHostGet: true}
	}

	kernelPath := img.Kernel
	if ymlKernel != "" && loadedYML != nil {
		for _, k := range loadedYML.Kernels {
			if k.Name == ymlKernel && k.Path != "" {
				kernelPath = k.Path
				break
			}
		}
	}

	v := &KotoVM{
		Name: name, Hostname: hostname, Image: img.Ref().String(), Kernel: kernelPath,
		State: "created", CPUs: cpus, MemoryMiB: memMiB,
		SMT: smt, CPUTemplate: cpuTemplate, CustomCPUConfig: customCPU, HugePages: hugePages,
		TrackDirtyPages: trackDirty, PCIeHotplugPorts: pcieHotplugPorts,
		Env: image.MergeEnv(img.Config.Env, env), Command: storedCmd,
		Entrypoint: img.Config.Entrypoint, User: user, WorkingDir: workdir,
		StopSignal: stopSignal, StopTimeout: stopTimeout,
		BootArgs: strings.Join(kernelArgs, " "),
		Labels:   labelMap, Ports: portMaps, Mounts: mounts, Tmpfs: tmpfsMounts,
		WritableOverlay: writableOverlay,
		Balloon:         balloonCfg, MemoryHotplug: hotplugCfg, Entropy: entropyCfg, MMDS: mmdsCfg,
		Jailer: jailSpec, SeccompMode: seccompMode, SeccompFilter: seccompFilter,
		Network: netName, DNS: dnsList,
		Egress: egress, EgressAllow: egressAllow, EgressDeny: egressDeny,
		InboundAllow: inboundAllow, IsolateLocalhost: isolateLocalhostPtr,
		Profile: profileName, TTLSeconds: ttlSeconds,
		Restart: restart, AutoRemove: autoRemove,
		HealthCheck: firstNonEmpty(liveness, readiness, startup),
		Liveness:    liveness, Readiness: readiness, StartupProbe: startup,
		Autostart: autostart, CPUSet: cpuset, CPUShares: cpuShares,
		DiskSize: diskSize, LogMaxSize: logMaxSize, LogKeep: logKeep,
		RootRateLimiter: rootLimiter, RxRateLimiter: rxLimiter, TxRateLimiter: txLimiter,
		CreatedAt: util.NowStamp(), MAC: MacFor(name),
	}
	// Creation lock serialises IP allocation, jailer-UID allocation
	// and record creation across koto processes (replicas included).
	ipLock, err := lockIPAllocation()
	if err != nil {
		return errs.Fail(errs.ExitFailed, "cannot lock IP allocation: %v", err)
	}
	defer func() {
		if ipLock != nil {
			unlockIPAllocation(ipLock)
		}
	}()
	// Capacity admission: reject before allocating IP/UID/record
	// when the host budget (docs/SCALE.md) is full. --force-capacity
	// is the documented operator override.
	if !forceCapacity {
		if cerr := CapacityReport().Check(cpus, memMiB); cerr != nil {
			return errs.Fail(errs.ExitFailed, "%v", cerr)
		}
	}
	// Per-VM jailer UID/GID unless the user pinned one.
	if jailSpec != nil && jailerUID == 0 {
		uid, uerr := allocateJailerUID()
		if uerr != nil {
			return errs.Fail(errs.ExitFailed, "%v", uerr)
		}
		jailSpec.UID = uid
		if jailerGID == 0 {
			jailSpec.GID = uid
		}
	}
	var joinNet *network.Network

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
			parsedIP := net.ParseIP(ip)
			_, ipnet, perr := net.ParseCIDR(n.Subnet)

			reserved := false
			if perr == nil && parsedIP != nil && parsedIP.To4() != nil && ipnet.IP.To4() != nil && len(ipnet.Mask) == 4 {
				ip4 := parsedIP.To4()
				broadcast := make(net.IP, 4)
				for i := 0; i < 4; i++ {
					broadcast[i] = ipnet.IP.To4()[i] | ^ipnet.Mask[i]
				}
				reserved = ip4.Equal(ipnet.IP.To4()) || ip4.Equal(broadcast)
				for _, r := range n.IPReservations {
					if r == ip4.String() {
						reserved = true
					}
				}
			}
			if perr != nil || parsedIP == nil || parsedIP.To4() == nil ||
				!ipnet.Contains(parsedIP) || ip == n.Gateway || reserved {
				return errs.Fail(
					errs.ExitUsage,
					"--ip %s is not a free address inside %s (%s)",
					ip, n.Name, n.Subnet,
				)
			}

			ip = parsedIP.String()

			for _, other := range List() {
				if other.Network == n.Name && other.IP == ip {
					return errs.Fail(
						errs.ExitFailed,
						"ip %s is already used by vm %s",
						ip, other.Name,
					)
				}
			}
		}

		v.IP = ip
		joinNet = n
		// Secondary networks get real guest NICs eth1+ (compose multi-NIC).
		seenExtra := map[string]bool{n.Name: true}
		for _, extraName := range extraNetworks {
			if seenExtra[extraName] {
				return errs.Fail(errs.ExitUsage, "--extra-network %s duplicates the primary or another extra network", extraName)
			}
			seenExtra[extraName] = true
			en, err := network.Load(extraName)
			if err != nil {
				return err
			}
			used := usedIPs(en.Name)
			for _, e := range v.ExtraInterfaces {
				if e.Network == en.Name && e.IP != "" {
					used = append(used, e.IP)
				}
			}
			eip, err := network.NextFreeIP(en, used)
			if err != nil {
				return err
			}
			_, ipnet, perr := net.ParseCIDR(en.Subnet)
			if perr != nil {
				return errs.Fail(errs.ExitFailed, "network %s has invalid subnet %s", en.Name, en.Subnet)
			}
			prefix, _ := ipnet.Mask.Size()
			idx := len(v.ExtraInterfaces) + 1
			v.ExtraInterfaces = append(v.ExtraInterfaces, VMInterface{
				ID: fmt.Sprintf("eth%d", idx), HostDev: TapNameFor(name, idx),
				Network: en.Name, IP: eip, Prefix: prefix, MAC: MacFor(fmt.Sprintf("%s-eth%d", name, idx)),
			})
		}
	} else if ip != "" {
		return errs.Fail(errs.ExitUsage, "--ip needs a network (not none)")
	}
	if err := os.MkdirAll(Dir(name), 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	syncJailerSpec(name, jailSpec)
	if err := Save(v); err != nil {
		_ = os.RemoveAll(Dir(name))
		_ = jailer.RemoveSpec(name)
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	// Record network membership only once the VM record exists, still under
	// the IP lock; roll the VM back if the network record cannot be saved,
	// so neither side is left pointing at a VM/network that is not there.
	if joinNet != nil {
		joinNet.Members = util.AppendUnique(joinNet.Members, name)
		if err := network.Save(joinNet); err != nil {
			_ = os.RemoveAll(Dir(name))
			_ = jailer.RemoveSpec(name)
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
	}

	for _, e := range v.ExtraInterfaces {
		if e.Network == "" {
			continue
		}
		if en, err := network.Load(e.Network); err == nil {
			en.Members = util.AppendUnique(en.Members, name)
			_ = network.Save(en)
		}
	}
	if ipLock != nil {
		unlockIPAllocation(ipLock)
		ipLock = nil
	}

	if jailerWarning != "" {
		util.Logf("%s", jailerWarning)
	}
	{
		published := "none"
		if len(v.Ports) > 0 {
			parts := make([]string, 0, len(v.Ports))
			for _, pm := range v.Ports {
				parts = append(parts, pm.String())
			}
			published = strings.Join(parts, ",")
		}
		util.Logf("network: %s, published: %s", network.NetworkingSummary(network.ModeFor(v.Egress, v.EgressAllow, v.InboundAllow), v.EgressAllow, v.InboundAllow), published)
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
		for _, e := range v.ExtraInterfaces {
			if e.Network == netName && e.IP != "" {
				out = append(out, e.IP)
			}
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
		m.FSType = "ext4"
	} else {
		vol, err := volume.Load(src)
		if err != nil {
			return VMMount{}, err
		}
		m.Volume = src
		m.FSType = vol.EffectiveFormat()
		if vol.ReadOnly || m.FSType == "squashfs" {
			m.RO = true
		}
	}
	if !strings.HasPrefix(m.Dest, "/") {
		return VMMount{}, errs.Fail(errs.ExitUsage, "mount destination %q must be absolute", m.Dest)
	}
	if filepath.Clean(m.Dest) != m.Dest {
		return VMMount{}, errs.Fail(errs.ExitUsage, "mount destination %q must be a clean absolute path", m.Dest)
	}
	return m, nil
}

// ParseTmpfs reads PATH[:size=N,mode=XXXX].
func ParseTmpfs(s string) (TmpfsMount, error) {
	path, opts, _ := strings.Cut(s, ":")
	t := TmpfsMount{Path: path}
	if !strings.HasPrefix(path, "/") {
		return t, errs.Fail(errs.ExitUsage, "tmpfs path %q must be absolute", path)
	}
	if opts != "" {
		for _, o := range strings.Split(opts, ",") {
			o = strings.TrimSpace(o)
			if o == "" {
				continue
			}
			k, v, ok := strings.Cut(o, "=")
			if !ok {
				return t, errs.Fail(errs.ExitUsage, "invalid tmpfs option %q (want key=value)", o)
			}
			switch k {
			case "size":
				b, err := util.ParseSize(v)
				if err != nil {
					return t, err
				}
				t.SizeBytes = b
			case "mode":
				if len(v) < 3 || len(v) > 4 || strings.Trim(v, "01234567") != "" {
					return t, errs.Fail(errs.ExitUsage, "invalid tmpfs mode %q (want octal, e.g. 1777)", v)
				}
				t.Mode = v
			default:
				return t, errs.Fail(errs.ExitUsage, "unknown tmpfs option %q (supported: size, mode)", k)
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
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		if k, _, ok := strings.Cut(line, "="); !ok || k == "" || strings.ContainsAny(k, " \t") {
			return nil, errs.Fail(errs.ExitUsage, "invalid env line %q (want K=V)", line)
		}
		out = append(out, line)
	}
	if err := sc.Err(); err != nil {
		return nil, errs.Fail(errs.ExitUsage, "cannot read --env-file %s: %v", path, err)
	}
	return out, nil
}

// validCPUSet reports whether s is a cpuset list like "0,2-3".
func validCPUSet(s string) bool {
	for _, part := range strings.Split(s, ",") {
		lo, hi, isRange := strings.Cut(part, "-")
		n, err := parseCPUIndex(lo)
		if err != nil {
			return false
		}
		if isRange {
			m, err := parseCPUIndex(hi)
			if err != nil || m < n {
				return false
			}
		}
	}
	return s != ""
}

func parseCPUIndex(s string) (int, error) {
	if s == "" {
		return 0, errs.Fail(errs.ExitUsage, "empty cpu index")
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, errs.Fail(errs.ExitUsage, "bad cpu index %q", s)
		}
		n = n*10 + int(c-'0')
		if n > 4096 {
			return 0, errs.Fail(errs.ExitUsage, "cpu index too large %q", s)
		}
	}
	return n, nil
}
