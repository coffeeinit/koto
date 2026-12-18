package vm

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/util"
)

// InstanceInfoCmd implements koto vm instance-info NAME via Firecracker GET /.
func InstanceInfoCmd(rest []string) error {
	if len(rest) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmInstanceInfo)
	}
	v, err := Load(rest[0])
	if err != nil {
		return err
	}
	if v.State == "running" || v.State == "paused" {
		info, err := fc.NewClient(APIPath(v.Name)).GetInstanceInfo()
		if err != nil {
			return err
		}
		return cli.InspectObjects([]any{info}, "")
	}
	return cli.InspectObjects([]any{fc.InstanceInfo{
		ID:         v.Name,
		State:      v.State,
		VmmVersion: fc.TargetVersion,
		AppName:    "koto",
	}}, "")
}

// ResizeCmd implements koto vm resize NAME --cpus N --memory MiB (also koto vm update).
func ResizeCmd(rest []string) error {
	var cpus int
	var memory string
	fs := cli.NewFlags()
	fs.Int("cpus", &cpus)
	fs.Str("memory", &memory)
	args, err := fs.Parse(rest, cli.UsageVmResize)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmResize)
	}
	v, err := Load(args[0])
	if err != nil {
		return err
	}
	if v.State == "running" || v.State == "paused" {
		return errs.Fail(errs.ExitFailed, "stop vm %s before resizing it", v.Name)
	}
	if cpus > 0 {
		if cpus > 64 {
			return errs.Fail(errs.ExitUsage, "invalid --cpus %d (1..64, Firecracker 1.19 max)", cpus)
		}
		v.CPUs = cpus
	}
	if memory != "" {
		v.MemoryMiB, err = util.ParseMemory(memory)
		if err != nil {
			return err
		}
	}
	if cpus == 0 && memory == "" {
		return errs.Fail(errs.ExitUsage, "at least one of --cpus or --memory is required")
	}
	if err := saveOrFail(v); err != nil {
		return err
	}
	util.Outf("%s", v.Name)
	return nil
}

// BootSourceCmd implements koto vm boot-source show|set.
func BootSourceCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmBootSource)
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	client := fc.NewClient(APIPath(v.Name))
	switch rest[0] {
	case "show":
		data, err := client.Get("/boot-source")
		if err != nil {
			return err
		}
		fmt.Print(string(data))
		return nil
	case "set":
		var kernel, argsText, initrd string
		fs := cli.NewFlags()
		fs.Str("kernel", &kernel)
		fs.Str("args", &argsText)
		fs.Str("initrd", &initrd)
		args, err := fs.Parse(rest[2:], cli.UsageVmBootSourceSet)
		if err != nil {
			return err
		}
		if len(args) != 0 || kernel == "" {
			return errs.Fail(errs.ExitUsage, cli.UsageVmBootSourceSet)
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		v.Kernel = kernel
		if argsText != "" {
			v.BootArgs = argsText
		}
		if initrd != "" {
			v.Initrd = initrd
		}
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return client.PutBootSource(fc.BootSource{
				KernelImagePath: kernel,
				BootArgs:        argsText,
				InitrdPath:      initrd,
			})
		}); err != nil {
			return err
		}
		util.Outf("%s", v.Name)
		return nil
	default:
		return errs.Fail(errs.ExitUsage, cli.UsageVmBootSource)
	}
}

// MachineConfigCmd implements koto vm machine-config show|set|patch (Firecracker v1.19.0).
func MachineConfigCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmMachineConfig8A46)
	}
	verb := rest[0]
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmMachineConfig, verb)
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	client := fc.NewClient(APIPath(v.Name))
	switch verb {
	case "show", "get":
		jsonOut := false
		for _, a := range rest[2:] {
			if a == "--json" || a == "json" {
				jsonOut = true
			} else if a != "-o" {
				return errs.Fail(errs.ExitUsage, cli.UsageVmMachineConfig, verb)
			}
		}
		// Full swagger MachineConfiguration with defaults explicit.
		cfg := map[string]any{
			"vcpu_count": v.CPUs, "mem_size_mib": v.MemoryMiB, "smt": v.SMT,
			"cpu_template":       orDefault(v.CPUTemplate, "None"),
			"huge_pages":         orDefault(v.HugePages, "None"),
			"track_dirty_pages":  v.TrackDirtyPages,
			"pcie_hotplug_ports": v.PCIeHotplugPorts,
			"mem_backend":        memBackendOf(v),
		}
		if v.State == "running" || v.State == "paused" {
			data, err := client.Get("/machine-config")
			if err != nil {
				return err
			}
			var live map[string]any
			if json.Unmarshal(data, &live) == nil {
				for k, val := range live {
					cfg[k] = val
				}
			}
		}
		if jsonOut {
			data, _ := json.MarshalIndent(cfg, "", "  ")
			fmt.Println(string(data))
			return nil
		}
		mb := "null"
		if b := memBackendOf(v); b != nil {
			mb = b.BackendType + ":" + b.BackendPath
		}
		util.Outf("vcpu_count          %v", cfg["vcpu_count"])
		util.Outf("mem_size_mib        %v", cfg["mem_size_mib"])
		util.Outf("smt                 %v", cfg["smt"])
		util.Outf("cpu_template        %v", cfg["cpu_template"])
		util.Outf("huge_pages          %v", cfg["huge_pages"])
		util.Outf("track_dirty_pages   %v", cfg["track_dirty_pages"])
		util.Outf("pcie_hotplug_ports  %v", cfg["pcie_hotplug_ports"])
		util.Outf("mem_backend         %s", mb)
		return nil
	case "set":
		var cpus, memMiB, pciePorts int
		var smt, trackDirty bool
		var cpuTemplate, hugePages, memStr, memBackend string
		pciePorts = -1
		fs := cli.NewFlags()
		fs.Int("vcpus", &cpus)
		fs.Int("mem-size-mib", &memMiB)
		fs.Str("memory", &memStr)
		fs.Bool("smt", &smt)
		fs.Str("cpu-template", &cpuTemplate)
		fs.Str("huge-pages,hugepages", &hugePages)
		fs.Bool("track-dirty-pages", &trackDirty)
		fs.Int("pcie-hotplug-ports", &pciePorts)
		fs.Str("mem-backend", &memBackend)
		args, err := fs.Parse(rest[2:], cli.UsageVmMachineConfigSet)
		if err != nil {
			return err
		}
		if len(args) != 0 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmMachineConfigSetBb82)
		}
		if memStr != "" {
			memMiB, err = util.ParseMemory(memStr)
			if err != nil {
				return err
			}
		}
		if cpuTemplate != "" && !fc.IsValidCPUTemplate(cpuTemplate) {
			return errs.Fail(errs.ExitUsage, "invalid --cpu-template %q (valid: %s)", cpuTemplate, strings.Join(fc.ValidCPUTemplates, ", "))
		}
		if hugePages != "" && !fc.IsValidHugePages(hugePages) {
			return errs.Fail(errs.ExitUsage, "invalid --huge-pages %q (valid: None, Transparent, 2M)", hugePages)
		}
		if pciePorts >= 0 && pciePorts > 31 {
			return errs.Fail(errs.ExitUsage, "invalid --pcie-hotplug-ports %d (0..31)", pciePorts)
		}
		var memBackendType, memBackendPath string
		if memBackend != "" {
			typ, path, ok := strings.Cut(memBackend, ":")
			if !ok || (typ != "File" && typ != "SharedMemfd") || path == "" {
				return errs.Fail(errs.ExitUsage, "invalid --mem-backend %q (want File:/path or SharedMemfd:/path)", memBackend)
			}
			memBackendType, memBackendPath = typ, path
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		patch := fc.MachineConfigPatch{}
		if cpus > 0 {
			v.CPUs = cpus
			patch.VcpuCount = &cpus
		}
		if memMiB > 0 {
			v.MemoryMiB = memMiB
			patch.MemSizeMiB = &memMiB
		}
		if smt {
			v.SMT = true
			patch.SMT = &smt
		}
		if cpuTemplate != "" {
			v.CPUTemplate = cpuTemplate
			patch.CPUTemplate = &cpuTemplate
		}
		if hugePages != "" {
			v.HugePages = hugePages
			patch.HugePages = &hugePages
		}
		if trackDirty {
			v.TrackDirtyPages = true
			patch.TrackDirtyPages = &trackDirty
		}
		if pciePorts >= 0 {
			v.PCIeHotplugPorts = pciePorts
			patch.PCIeHotplugPorts = &pciePorts
		}
		if memBackend != "" {
			v.MemBackendType, v.MemBackendPath = memBackendType, memBackendPath
			patch.MemBackend = &fc.MemBackend{BackendType: memBackendType, BackendPath: memBackendPath}
		}
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return client.PatchMachineConfig(patch)
		}); err != nil {
			return err
		}
		util.Outf("%s", v.Name)
		return nil
	case "patch":
		var file string
		fs := cli.NewFlags()
		fs.Str("f,file", &file)
		args, err := fs.Parse(rest[2:], cli.UsageVmMachineConfigPatch)
		if err != nil {
			return err
		}
		if len(args) != 0 || file == "" {
			return errs.Fail(errs.ExitUsage, cli.UsageVmMachineConfigPatch)
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		var body fc.MachineConfigPatch
		dec := json.NewDecoder(strings.NewReader(string(data)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			return errs.Fail(errs.ExitUsage, "invalid machine config: %v", err)
		}
		// Validate merged config, persist to record (applied pre-boot on
		// next start via supervisor), live API via recordBeforeAPI rollback.
		// PATCH /machine-config is pre-boot only: live VM API rejects and
		// record rolls back, never claims a change the VM refused.
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		if body.VcpuCount != nil {
			v.CPUs = *body.VcpuCount
		}
		if body.MemSizeMiB != nil {
			v.MemoryMiB = *body.MemSizeMiB
		}
		if body.SMT != nil {
			v.SMT = *body.SMT
		}
		if body.CPUTemplate != nil {
			v.CPUTemplate = *body.CPUTemplate
		}
		if body.HugePages != nil {
			v.HugePages = *body.HugePages
		}
		if body.TrackDirtyPages != nil {
			v.TrackDirtyPages = *body.TrackDirtyPages
		}
		if body.PCIeHotplugPorts != nil {
			v.PCIeHotplugPorts = *body.PCIeHotplugPorts
		}
		if body.MemBackend != nil {
			if body.MemBackend.BackendType != "SharedMemfd" || body.MemBackend.BackendPath == "" {
				return errs.Fail(errs.ExitUsage, "invalid mem_backend: machine-config accepts SharedMemfd with backend_path only")
			}
			v.MemBackendType, v.MemBackendPath = body.MemBackend.BackendType, body.MemBackend.BackendPath
		}
		if v.CPUs < 1 || v.CPUs > 64 {
			return errs.Fail(errs.ExitUsage, "invalid vcpu_count %d (1..64)", v.CPUs)
		}
		if v.SMT && v.CPUs != 1 && v.CPUs%2 != 0 {
			return errs.Fail(errs.ExitUsage, "smt requires vcpu_count 1 or even")
		}
		if v.MemoryMiB < 16 {
			return errs.Fail(errs.ExitUsage, "invalid mem_size_mib %d (min 16)", v.MemoryMiB)
		}
		if v.CPUTemplate != "" && !fc.IsValidCPUTemplate(v.CPUTemplate) {
			return errs.Fail(errs.ExitUsage, "invalid cpu_template %q", v.CPUTemplate)
		}
		if v.HugePages != "" && !fc.IsValidHugePages(v.HugePages) {
			return errs.Fail(errs.ExitUsage, "invalid huge_pages %q", v.HugePages)
		}
		if v.HugePages == "2M" && v.MemoryMiB%2 != 0 {
			return errs.Fail(errs.ExitUsage, "huge_pages 2M requires even mem_size_mib")
		}
		if v.PCIeHotplugPorts < 0 || v.PCIeHotplugPorts > 31 {
			return errs.Fail(errs.ExitUsage, "invalid pcie_hotplug_ports %d (0..31)", v.PCIeHotplugPorts)
		}
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return client.PatchMachineConfig(body)
		}); err != nil {
			return err
		}
		util.Outf("%s", v.Name)
		return nil
	default:
		return errs.Fail(errs.ExitUsage, "unknown vm machine-config command %q", verb)
	}
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func memBackendOf(v *KotoVM) *fc.MemBackend {
	if v.MemBackendType == "" {
		return nil
	}
	return &fc.MemBackend{BackendType: v.MemBackendType, BackendPath: v.MemBackendPath}
}

// CPUConfigCmd implements koto vm cpu-config show|set (Firecracker v1.19.0).
func CPUConfigCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmCpuConfig)
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	client := fc.NewClient(APIPath(v.Name))
	switch rest[0] {
	case "show":
		if v.State == "running" || v.State == "paused" {
			data, err := client.Get("/cpu-config")
			if err != nil {
				return err
			}
			fmt.Print(string(data))
			return nil
		}
		if v.CustomCPUConfig != nil {
			return cli.InspectObjects([]any{v.CustomCPUConfig}, "")
		}
		util.Outf("%s", v.CPUTemplate)
		return nil
	case "set":
		var file string
		fs := cli.NewFlags()
		fs.Str("f,file", &file)
		args, err := fs.Parse(rest[2:], cli.UsageVmCpuConfigSet)
		if err != nil {
			return err
		}
		if file != "" {
			data, err := os.ReadFile(file)
			if err != nil {
				return errs.Fail(errs.ExitFailed, "%v", err)
			}
			var cfg fc.CpuConfig
			if err := json.Unmarshal(data, &cfg); err != nil {
				return errs.Fail(errs.ExitUsage, "invalid cpu-config json: %v", err)
			}
			orig, err := cloneVM(v)
			if err != nil {
				return err
			}
			v.CustomCPUConfig = &cfg
			if err := recordBeforeAPI(v, orig, isLive(v), func() error {
				return client.PutCpuConfig(cfg)
			}); err != nil {
				return err
			}
			util.Outf("%s", v.Name)
			return nil
		}
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmCpuConfigSet)
		}
		template := args[0]
		if !fc.IsValidCPUTemplate(template) {
			return errs.Fail(errs.ExitUsage, "invalid CPU template %q (valid: %s)", template, strings.Join(fc.ValidCPUTemplates, ", "))
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		v.CPUTemplate = template
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return client.PatchMachineConfig(fc.MachineConfigPatch{CPUTemplate: &template})
		}); err != nil {
			return err
		}
		util.Outf("%s", template)
		return nil
	}
	return errs.Fail(errs.ExitUsage, cli.UsageVmCpuConfig5368)
}

// BalloonCmd implements koto vm balloon show|set|statistics|hinting|reporting (Firecracker v1.19.0).
func BalloonCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmBalloon)
	}
	verb := rest[0]
	// Handle "balloon hinting <status|start|stop> VM" and "balloon reporting <enable|disable> VM"
	if verb == "hinting" {
		if len(rest) < 3 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmBalloonHinting)
		}
		sub, vmName := rest[1], rest[2]
		v, err := Load(vmName)
		if err != nil {
			return err
		}
		client := fc.NewClient(APIPath(v.Name))
		switch sub {
		case "status":
			data, err := client.GetBalloonHintingStatus()
			if err != nil {
				return err
			}
			fmt.Print(string(data))
			return nil
		case "start":
			var ack bool
			fs := cli.NewFlags()
			fs.Bool("acknowledge-on-stop,ack-count", &ack)
			if _, err := fs.Parse(rest[3:], cli.UsageVmBalloonHintingStart); err != nil {
				return err
			}
			var req *fc.BalloonHintingStart
			if ack {
				req = &fc.BalloonHintingStart{AcknowledgeOnStop: true}
			}
			var orig *KotoVM
			if v.Balloon != nil {
				var err error
				if orig, err = cloneVM(v); err != nil {
					return err
				}
				v.Balloon.FreePageHinting = true
			}
			return recordBeforeAPI(v, orig, true, func() error {
				return client.StartBalloonHinting(req)
			})
		case "stop":
			var orig *KotoVM
			if v.Balloon != nil {
				var err error
				if orig, err = cloneVM(v); err != nil {
					return err
				}
				v.Balloon.FreePageHinting = false
			}
			return recordBeforeAPI(v, orig, true, client.StopBalloonHinting)
		default:
			return errs.Fail(errs.ExitUsage, cli.UsageVmBalloonHintingF61D)
		}
	}
	if verb == "reporting" {
		if len(rest) != 3 || (rest[1] != "enable" && rest[1] != "disable") {
			return errs.Fail(errs.ExitUsage, cli.UsageVmBalloonReporting)
		}
		v, err := Load(rest[2])
		if err != nil {
			return err
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		if v.Balloon == nil {
			v.Balloon = &BalloonConfig{DeflateOnOOM: true}
		}
		v.Balloon.FreePageReporting = rest[1] == "enable"
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return fc.NewClient(APIPath(v.Name)).PutBalloon(fc.Balloon{
				AmountMiB:             v.Balloon.TargetMiB,
				DeflateOnOOM:          v.Balloon.DeflateOnOOM,
				StatsPollingIntervalS: v.Balloon.StatsPollingIntervalS,
				FreePageReporting:     v.Balloon.FreePageReporting,
				FreePageHinting:       v.Balloon.FreePageHinting,
			})
		}); err != nil {
			return err
		}
		util.Outf("%s", v.Name)
		return nil
	}

	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	client := fc.NewClient(APIPath(v.Name))
	if verb == "show" {
		if v.State == "running" || v.State == "paused" {
			data, err := client.GetBalloon()
			if err != nil {
				return err
			}
			fmt.Print(string(data))
			return nil
		}
		return cli.InspectObjects([]any{v.Balloon}, "")
	}
	switch verb {
	case "set":
		var target, statsPolling int
		var deflateOnOOM, reporting, hinting bool
		deflateOnOOM = true
		fs := cli.NewFlags()
		fs.Int("target", &target)
		fs.Int("amount-mib", &target)
		fs.Bool("deflate-on-oom", &deflateOnOOM)
		fs.Int("stats-polling", &statsPolling)
		fs.Bool("free-page-reporting", &reporting)
		fs.Bool("free-page-hinting", &hinting)
		args, err := fs.Parse(rest[2:], cli.UsageVmBalloonSet)
		if err != nil {
			return err
		}
		if len(args) != 0 || target < 0 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmBalloonSet8471)
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		v.Balloon = &BalloonConfig{
			TargetMiB:             target,
			DeflateOnOOM:          deflateOnOOM,
			StatsPollingIntervalS: statsPolling,
			FreePageReporting:     reporting,
			FreePageHinting:       hinting,
		}
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			if err := client.PatchBalloon(fc.BalloonUpdate{AmountMiB: target}); err != nil {
				return client.PutBalloon(fc.Balloon{
					AmountMiB:             target,
					DeflateOnOOM:          deflateOnOOM,
					StatsPollingIntervalS: statsPolling,
					FreePageReporting:     reporting,
					FreePageHinting:       hinting,
				})
			}
			return nil
		}); err != nil {
			return err
		}
		util.Outf("%s", v.Name)
		return nil
	case "statistics", "stats":
		data, err := client.GetBalloonStats()
		if err != nil {
			return err
		}
		fmt.Print(string(data))
		return nil
	default:
		return errs.Fail(errs.ExitUsage, cli.UsageVmBalloon)
	}
}

// EntropyCmd implements koto vm entropy show|set VM (Firecracker v1.19.0).
func EntropyCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmEntropy)
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	client := fc.NewClient(APIPath(v.Name))
	switch rest[0] {
	case "show":
		if v.State == "running" || v.State == "paused" {
			data, err := client.GetEntropy()
			if err != nil {
				return err
			}
			fmt.Print(string(data))
			return nil
		}
		return cli.InspectObjects([]any{v.Entropy}, "")
	case "set":
		var bwSize, bwRefill, opsSize, opsRefill int64
		var disable bool
		fs := cli.NewFlags()
		fs.Int("bw-size", new(int)) // optional alias parsed via string flags below
		fs.Str("bw", new(string))
		fs.Bool("disable", &disable)
		// parse exact numeric limits via Str flags to support int64 cleanly
		var bwStr, opsStr string
		fs.Str("bw-bytes", &bwStr)
		fs.Str("ops-per-sec", &opsStr)
		args, err := fs.Parse(rest[2:], cli.UsageVmEntropySet)
		if err != nil {
			return err
		}
		if len(args) != 0 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmEntropySet)
		}
		if disable {
			orig, err := cloneVM(v)
			if err != nil {
				return err
			}
			v.Entropy = &EntropyConfig{Enabled: false}
			return recordBeforeAPI(v, orig, false, nil)
		}
		var rl *fc.RateLimiter
		if bwStr != "" {
			sz, err := util.ParseSize(bwStr)
			if err != nil || sz < 1 {
				return errs.Fail(errs.ExitUsage, "invalid --bw-bytes %q", bwStr)
			}
			bwSize, bwRefill = sz, 1000
			rl = &fc.RateLimiter{Bandwidth: &fc.TokenBucket{Size: bwSize, RefillTime: bwRefill}}
		}
		if opsStr != "" {
			ops, err := strconv.ParseInt(opsStr, 10, 64)
			if err != nil || ops < 1 {
				return errs.Fail(errs.ExitUsage, "invalid --ops-per-sec %q", opsStr)
			}
			opsSize, opsRefill = ops, 1000
			if rl == nil {
				rl = &fc.RateLimiter{}
			}
			rl.Ops = &fc.TokenBucket{Size: int64(opsSize), RefillTime: int64(opsRefill)}
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		v.Entropy = &EntropyConfig{Enabled: true, RateLimiter: rl}
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return client.PutEntropy(fc.EntropyDevice{RateLimiter: rl})
		}); err != nil {
			return err
		}
		util.Outf("%s", v.Name)
		return nil
	}
	return errs.Fail(errs.ExitUsage, cli.UsageVmEntropy)
}

// SerialCmd implements koto vm serial show|set VM (Firecracker v1.19.0).
func SerialCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmSerial)
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	switch rest[0] {
	case "show":
		if v.Serial != nil && v.Serial.OutPath != "" {
			util.Outf("%s", v.Serial.OutPath)
		} else {
			util.Outf("%s", ConsolePath(v.Name))
		}
		return nil
	case "set":
		var outPath, bwStr string
		var bwBurst, bwRefill, opsSize, opsRefill int
		fs := cli.NewFlags()
		fs.Str("out-path", &outPath)
		fs.Str("bw-bytes", &bwStr)
		fs.Int("bw-burst", &bwBurst)
		fs.Int("bw-refill", &bwRefill)
		fs.Int("ops-size", &opsSize)
		fs.Int("ops-refill", &opsRefill)
		args, err := fs.Parse(rest[2:], cli.UsageVmSerialSet)
		if err != nil {
			return err
		}
		if len(args) != 0 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmSerialSet)
		}
		var rl *fc.RateLimiter
		if bwStr != "" {
			sz, err := util.ParseSize(bwStr)
			if err != nil || sz < 1 {
				return errs.Fail(errs.ExitUsage, "invalid --bw-bytes %q", bwStr)
			}
			if bwRefill <= 0 {
				bwRefill = 1000
			}
			rl = &fc.RateLimiter{Bandwidth: &fc.TokenBucket{Size: sz, OneTimeBurst: int64(bwBurst), RefillTime: int64(bwRefill)}}
		}
		if opsSize > 0 {
			if opsRefill <= 0 {
				opsRefill = 1000
			}
			if rl == nil {
				rl = &fc.RateLimiter{}
			}
			rl.Ops = &fc.TokenBucket{Size: int64(opsSize), RefillTime: int64(opsRefill)}
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		v.Serial = &SerialConfig{OutPath: outPath, RateLimiter: rl}
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return fc.NewClient(APIPath(v.Name)).PutSerial(fc.SerialConfig{SerialOutPath: outPath, RateLimiter: rl})
		}); err != nil {
			return err
		}
		util.Outf("%s", v.Name)
		return nil
	}
	return errs.Fail(errs.ExitUsage, cli.UsageVmSerial)
}

// HotplugCmd implements koto vm hotplug-memory show|set|resize (Firecracker v1.19.0).
func HotplugCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmHotplugMemory)
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	client := fc.NewClient(APIPath(v.Name))
	switch rest[0] {
	case "show":
		if v.State == "running" || v.State == "paused" {
			data, err := client.GetHotplugMemory()
			if err != nil {
				return err
			}
			fmt.Print(string(data))
			return nil
		}
		return cli.InspectObjects([]any{v.MemoryHotplug}, "")
	case "set":
		var size, totalSize, slotSize, blockSize int
		fs := cli.NewFlags()
		fs.Int("size", &size)
		fs.Int("total-size", &totalSize)
		fs.Int("slot-size", &slotSize)
		fs.Int("block-size", &blockSize)
		args, err := fs.Parse(rest[2:], cli.UsageVmHotplugMemorySet)
		if err != nil {
			return err
		}
		if totalSize == 0 {
			totalSize = size
		}
		if len(args) != 0 || totalSize <= 0 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmHotplugMemorySet6Cbc)
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		v.MemoryHotplug = &MemoryHotplugConfig{TotalSizeMiB: totalSize, SlotSizeMiB: slotSize, BlockSizeMiB: blockSize}
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return client.PutHotplugMemory(fc.HotplugMemory{
				TotalSizeMiB: totalSize, SlotSizeMiB: slotSize, BlockSizeMiB: blockSize,
			})
		}); err != nil {
			return err
		}
		util.Outf("%s", v.Name)
		return nil
	case "resize":
		var requested int
		fs := cli.NewFlags()
		fs.Int("requested-size,size", &requested)
		args, err := fs.Parse(rest[2:], cli.UsageVmHotplugMemoryResize)
		if err != nil {
			return err
		}
		if len(args) != 0 || requested < 0 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmHotplugMemoryResize)
		}
		return client.PatchHotplugMemory(fc.HotplugMemoryUpdate{RequestedSizeMiB: requested})
	}
	return errs.Fail(errs.ExitUsage, cli.UsageVmHotplugMemory)
}

// EnclaveCmd implements koto vm enclave show|set (Firecracker v1.19.0).
func EnclaveCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmEnclave)
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	client := fc.NewClient(APIPath(v.Name))
	switch rest[0] {
	case "show":
		if v.State == "running" || v.State == "paused" {
			data, err := client.Get("/enclave")
			if err != nil {
				return err
			}
			fmt.Print(string(data))
			return nil
		}
		return cli.InspectObjects([]any{v.Enclave}, "")
	case "set":
		var enabled, debugMode, directMode, overcommit, accounting bool
		var file, cpuIDs, hotplugMode string
		fs := cli.NewFlags()
		fs.Bool("enabled", &enabled)
		fs.Str("f,file", &file)
		fs.Str("cpu-ids", &cpuIDs)
		fs.Bool("debug-mode", &debugMode)
		fs.Bool("direct-mode", &directMode)
		fs.Bool("cpu-overcommit", &overcommit)
		fs.Bool("cpu-accounting", &accounting)
		fs.Str("hotplug-mode", &hotplugMode)
		args, err := fs.Parse(rest[2:], cli.UsageVmEnclaveSet)
		if err != nil {
			return err
		}
		if len(args) != 0 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmEnclaveSet)
		}
		var cfg fc.EnclaveConfig
		if file != "" {
			data, err := os.ReadFile(file)
			if err != nil {
				return errs.Fail(errs.ExitFailed, "%v", err)
			}
			if err := json.Unmarshal(data, &cfg); err != nil {
				return errs.Fail(errs.ExitUsage, "invalid enclave config json: %v", err)
			}
			enabled = true
		}
		if cpuIDs != "" {
			for _, part := range strings.Split(cpuIDs, ",") {
				n, err := strconv.Atoi(strings.TrimSpace(part))
				if err != nil || n < 0 {
					return errs.Fail(errs.ExitUsage, "invalid --cpu-ids %q (want comma list, e.g. 0,1,2)", cpuIDs)
				}
				cfg.CPUIDs = append(cfg.CPUIDs, n)
			}
			enabled = true
		}
		if debugMode || directMode || overcommit || accounting || hotplugMode != "" {
			cfg.DebugMode, cfg.DirectMode = debugMode, directMode
			cfg.CPUOvercommit, cfg.CPUAccounting = overcommit, accounting
			cfg.HotplugMode = hotplugMode
			enabled = true
		}
		raw, _ := json.Marshal(cfg)
		var cfgMap map[string]any
		_ = json.Unmarshal(raw, &cfgMap)
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		v.Enclave = &EnclaveConfig{Enabled: enabled, Config: cfgMap}
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return client.PutEnclave(cfg)
		}); err != nil {
			return err
		}
		util.Outf("%s", v.Name)
		return nil
	default:
		return errs.Fail(errs.ExitUsage, cli.UsageVmEnclave1413)
	}
}

// PmemCmd implements koto vm pmem ls|add|inspect|rm|rate-limit (Firecracker v1.19.0).
func PmemCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmPmem5D6E)
	}
	verb := rest[0]
	if verb == "rate-limit" {
		if len(rest) >= 2 && rest[1] == "rm" {
			if len(rest) != 4 {
				return errs.Fail(errs.ExitUsage, cli.UsageVmPmemRateLimitRm)
			}
			v, err := Load(rest[2])
			if err != nil {
				return err
			}
			return applyPmemRateLimit(v, rest[3], nil)
		}
		if len(rest) < 4 || rest[1] != "set" {
			return errs.Fail(errs.ExitUsage, "%s", usagePmemRateLimitSet)
		}
		fs := cli.NewFlags()
		rlFlags := registerDriveRateLimitFlags(fs)
		args, err := fs.Parse(rest[2:], usagePmemRateLimitSet)
		if err != nil {
			return err
		}
		if len(args) != 2 {
			return errs.Fail(errs.ExitUsage, "%s", usagePmemRateLimitSet)
		}
		rl, err := rlFlags.build()
		if err != nil {
			return err
		}
		v, err := Load(args[0])
		if err != nil {
			return err
		}
		return applyPmemRateLimit(v, args[1], rl)
	}
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmPmem, verb)
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	client := fc.NewClient(APIPath(v.Name))
	switch verb {
	case "ls", "list":
		for _, p := range v.Pmem {
			util.Outf("%s\t%s\tro=%v\troot=%v", p.ID, p.PathOnHost, p.ReadOnly, p.RootDevice)
		}
		return nil
	case "add":
		var id, pathOnHost string
		var ro, rootDev bool
		fs := cli.NewFlags()
		fs.Str("id", &id)
		fs.Str("path", &pathOnHost)
		fs.Bool("ro,read-only", &ro)
		fs.Bool("root,root-device", &rootDev)
		args, err := fs.Parse(rest[2:], cli.UsageVmPmemAdd)
		if err != nil {
			return err
		}
		if len(args) != 0 || id == "" || pathOnHost == "" {
			return errs.Fail(errs.ExitUsage, cli.UsageVmPmemAdd93Eb)
		}
		p := VMPmemConfig{ID: id, PathOnHost: pathOnHost, ReadOnly: ro, RootDevice: rootDev}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		v.Pmem = append(v.Pmem, p)
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return client.PutPmem(fc.Pmem{ID: id, PathOnHost: pathOnHost, ReadOnly: ro, RootDevice: rootDev})
		}); err != nil {
			return err
		}
		util.Outf("%s", id)
		return nil
	case "inspect":
		if len(rest) != 3 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmPmemInspect)
		}
		for _, p := range v.Pmem {
			if p.ID == rest[2] {
				return cli.InspectObjects([]any{p}, "")
			}
		}
		return errs.NotFound("pmem", rest[2])
	case "rm":
		var force bool
		fs := cli.NewFlags()
		fs.Bool("f,force", &force)
		args, err := fs.Parse(rest[2:], cli.UsageVmPmemRm)
		if err != nil {
			return err
		}
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmPmemRm)
		}
		id := args[0]
		kept := make([]VMPmemConfig, 0, len(v.Pmem))
		found := false
		for _, p := range v.Pmem {
			if p.ID == id {
				found = true
				continue
			}
			kept = append(kept, p)
		}
		if !found {
			return errs.NotFound("pmem", id)
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		v.Pmem = kept
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return client.DeletePmem(id, force)
		}); err != nil {
			return err
		}
		util.Outf("%s", id)
		return nil
	default:
		return errs.Fail(errs.ExitUsage, cli.UsageVmPmem5D6E)
	}
}

// DevicePassthroughCmd implements koto vm device-passthrough ls|add|inspect|rm (Firecracker v1.19.0).
func DevicePassthroughCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmDevicePassthrough)
	}
	verb := rest[0]
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	client := fc.NewClient(APIPath(v.Name))
	switch verb {
	case "ls", "list":
		for _, d := range v.Passthrough {
			util.Outf("%s\t%s\t%s\t%s", d.ID, d.Type, d.HostDevice, d.PCIAddress)
		}
		return nil
	case "add":
		var id, typ, hostDev, pciAddr, iommuGroup string
		var msi, barMiB int
		fs := cli.NewFlags()
		fs.Str("id", &id)
		fs.Str("type", &typ)
		fs.Str("host-device", &hostDev)
		fs.Str("pci-address,sbdf", &pciAddr)
		fs.Str("iommu-group", &iommuGroup)
		fs.Int("msi-vectors", &msi)
		fs.Int("bar-size-mib,dmb-size", &barMiB)
		args, err := fs.Parse(rest[2:], cli.UsageVmDevicePassthroughAdd)
		if err != nil {
			return err
		}
		if len(args) != 0 || id == "" {
			return errs.Fail(errs.ExitUsage, cli.UsageVmDevicePassthroughAdd4757)
		}
		dev := VMPassthroughConfig{
			ID: id, Type: typ, HostDevice: hostDev, PCIAddress: pciAddr,
			IOMMUGroup: iommuGroup, MSIVectors: msi, BarSizeMiB: barMiB,
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		v.Passthrough = append(v.Passthrough, dev)
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return client.PutDevicePassthrough(fc.DevicePassthrough{ID: id, SBDF: pciAddr})
		}); err != nil {
			return err
		}
		util.Outf("%s", id)
		return nil
	case "inspect":
		if len(rest) != 3 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmDevicePassthroughInspect)
		}
		for _, d := range v.Passthrough {
			if d.ID == rest[2] {
				return cli.InspectObjects([]any{d}, "")
			}
		}
		return errs.NotFound("device-passthrough", rest[2])
	case "rm":
		var force bool
		fs := cli.NewFlags()
		fs.Bool("f,force", &force)
		args, err := fs.Parse(rest[2:], cli.UsageVmDevicePassthroughRm)
		if err != nil {
			return err
		}
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmDevicePassthroughRm)
		}
		id := args[0]
		kept := make([]VMPassthroughConfig, 0, len(v.Passthrough))
		found := false
		for _, d := range v.Passthrough {
			if d.ID == id {
				found = true
				continue
			}
			kept = append(kept, d)
		}
		if !found {
			return errs.NotFound("device-passthrough", id)
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		v.Passthrough = kept
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return client.DeleteDevicePassthrough(id, force)
		}); err != nil {
			return err
		}
		util.Outf("%s", id)
		return nil
	default:
		return errs.Fail(errs.ExitUsage, cli.UsageVmDevicePassthrough)
	}
}

// LoggerCmd implements koto vm logger set VM --level LEVEL.
func LoggerCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmLoggerSet30D1)
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	var level, logPath string
	fs := cli.NewFlags()
	fs.Str("level", &level)
	fs.Str("log-path", &logPath)
	args, err := fs.Parse(rest[2:], cli.UsageVmLoggerSet)
	if err != nil {
		return err
	}
	if len(args) == 1 && level == "" {
		level = args[0]
		args = nil
	}
	if len(args) != 0 || level == "" {
		return errs.Fail(errs.ExitUsage, cli.UsageVmLoggerSet0647)
	}
	switch level {
	case "Error", "Warning", "Info", "Debug", "Trace", "Off":
	default:
		return errs.Fail(errs.ExitUsage, "invalid logger level %q (Error, Warning, Info, Debug, Trace or Off)", level)
	}
	if logPath == "" {
		logPath = SupLogPath(v.Name)
	}
	return fc.NewClient(APIPath(v.Name)).PutLogger(fc.Logger{LogPath: logPath, Level: level})
}

// MMDSCmd implements koto vm mmds show|inspect|enable|disable|version|set|patch|get|config (Firecracker v1.19.0).
func MMDSCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmMmdsDce9)
	}
	verb := rest[0]
	if verb == "config" {
		if len(rest) < 3 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmMmdsConfig)
		}
		sub, vmName := rest[1], rest[2]
		v, err := Load(vmName)
		if err != nil {
			return err
		}
		switch sub {
		case "show":
			return cli.InspectObjects([]any{v.MMDS}, "")
		case "set":
			var ver, ipv4 string
			var imdsCompat, disableHostGet bool
			var ifaces []string
			fs := cli.NewFlags()
			fs.Str("version", &ver)
			fs.Str("ipv4", &ipv4)
			fs.Bool("imds-compat", &imdsCompat)
			fs.Bool("disable-host-get", &disableHostGet)
			fs.Slice("iface", &ifaces)
			args, err := fs.Parse(rest[3:], cli.UsageVmMmdsConfigSet)
			if err != nil {
				return err
			}
			if len(args) != 0 {
				return errs.Fail(errs.ExitUsage, cli.UsageVmMmdsConfigSet5046)
			}
			orig, err := cloneVM(v)
			if err != nil {
				return err
			}
			if v.MMDS == nil {
				v.MMDS = &MMDSConfig{Enabled: true, Version: "V2", IPv4Address: "169.254.169.254"}
			}
			v.MMDS.Enabled = true
			if ver != "" {
				v.MMDS.Version = ver
			}
			if ipv4 != "" {
				v.MMDS.IPv4Address = ipv4
			}
			if imdsCompat {
				v.MMDS.ImdsCompat = true
			}
			if disableHostGet {
				v.MMDS.DisableHostGet = true
			}
			if len(ifaces) > 0 {
				v.MMDS.Interfaces = ifaces
			} else if len(v.MMDS.Interfaces) == 0 && v.Network != "none" {
				v.MMDS.Interfaces = []string{"eth0"}
			}
			if err := recordBeforeAPI(v, orig, isLive(v), func() error {
				return fc.NewClient(APIPath(v.Name)).PutMMDSConfig(fc.MmdsConfig{
					Version:           v.MMDS.Version,
					IPv4Address:       v.MMDS.IPv4Address,
					NetworkInterfaces: v.MMDS.Interfaces,
					ImdsCompat:        v.MMDS.ImdsCompat,
					DisableHostGet:    v.MMDS.DisableHostGet,
				})
			}); err != nil {
				return err
			}
			util.Outf("%s", v.Name)
			return nil
		default:
			return errs.Fail(errs.ExitUsage, cli.UsageVmMmdsConfigAa33)
		}
	}
	if verb == "version" {
		if len(rest) != 4 || rest[1] != "set" {
			return errs.Fail(errs.ExitUsage, cli.UsageVmMmdsVersionSet)
		}
		version := strings.ToUpper(rest[3])
		if version != "V1" && version != "V2" {
			return errs.Fail(errs.ExitUsage, cli.UsageVmMmdsVersionSet)
		}
		v, err := Load(rest[2])
		if err != nil {
			return err
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		if v.MMDS == nil {
			v.MMDS = &MMDSConfig{Enabled: true}
		}
		v.MMDS.Version = version
		ifaces := v.MMDS.Interfaces
		if len(ifaces) == 0 && v.Network != "none" {
			ifaces = []string{"eth0"}
		}
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return fc.NewClient(APIPath(v.Name)).PutMMDSConfig(fc.MmdsConfig{
				Version:           v.MMDS.Version,
				IPv4Address:       v.MMDS.IPv4Address,
				NetworkInterfaces: ifaces,
				ImdsCompat:        v.MMDS.ImdsCompat,
				DisableHostGet:    v.MMDS.DisableHostGet,
			})
		}); err != nil {
			return err
		}
		util.Outf("%s", v.MMDS.Version)
		return nil
	}

	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmMmdsDdd5, verb)
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	client := fc.NewClient(APIPath(v.Name))
	switch verb {
	case "enable":
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		if v.MMDS == nil {
			v.MMDS = &MMDSConfig{Enabled: true, Version: "V2", IPv4Address: "169.254.169.254"}
		} else {
			v.MMDS.Enabled = true
		}
		if len(v.MMDS.Interfaces) == 0 && v.Network != "none" {
			v.MMDS.Interfaces = []string{"eth0"}
		}
		// Live only when running (not paused), as before.
		if err := recordBeforeAPI(v, orig, v.State == "running", func() error {
			return client.PutMMDSConfig(fc.MmdsConfig{
				Version:           v.MMDS.Version,
				IPv4Address:       v.MMDS.IPv4Address,
				NetworkInterfaces: v.MMDS.Interfaces,
				ImdsCompat:        v.MMDS.ImdsCompat,
				DisableHostGet:    v.MMDS.DisableHostGet,
			})
		}); err != nil {
			return err
		}
		util.Outf("%s", v.Name)
		return nil
	case "disable":
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		if v.MMDS == nil {
			v.MMDS = &MMDSConfig{}
		}
		v.MMDS.Enabled = false
		// Firecracker has no MMDS off switch: clear the data now,
		// persisted Enabled=false stops re-apply on next boot. If the
		// clear fails the record rolls back to Enabled=true.
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return client.PutMMDS(map[string]any{})
		}); err != nil {
			return err
		}
		if isLive(v) {
			util.Outf("%s (mmds data cleared; fully off after restart)", v.Name)
			return nil
		}
		util.Outf("%s", v.Name)
		return nil
	case "set", "patch":
		var file string
		fs := cli.NewFlags()
		fs.Str("f,file", &file)
		args, err := fs.Parse(rest[2:], cli.UsageVmMmds+verb+" VM -f FILE")
		if err != nil {
			return err
		}
		if len(args) != 0 || file == "" {
			return errs.Fail(errs.ExitUsage, cli.UsageVmMmds55C6, verb)
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		var payload any
		if err := json.Unmarshal(data, &payload); err != nil {
			return errs.Fail(errs.ExitUsage, "invalid mmds json: %v", err)
		}
		if verb == "patch" {
			return client.PatchMMDS(payload)
		}
		return client.PutMMDS(payload)
	case "show", "inspect", "get":
		data, err := client.GetMMDS()
		if err != nil {
			return err
		}
		fmt.Print(string(data))
		return nil
	default:
		return errs.Fail(errs.ExitUsage, cli.UsageVmMmdsDce9)
	}
}

// APICmd implements koto vm api raw VM METHOD PATH [--allow-write] [-f FILE].
func APICmd(rest []string) error {
	if len(rest) < 4 || rest[0] != "raw" {
		return errs.Fail(errs.ExitUsage, cli.UsageVmApiRaw)
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	method, path := strings.ToUpper(rest[2]), rest[3]
	var allowedWrite bool
	var file string
	fs := cli.NewFlags()
	fs.Bool("allow-write", &allowedWrite)
	fs.Str("f,file", &file)
	if _, err := fs.Parse(rest[4:], cli.UsageVmApiRaw); err != nil {
		return err
	}
	if method != "GET" && !allowedWrite {
		return errs.Fail(errs.ExitUsage, "firecracker API write blocked; add --allow-write")
	}
	client := fc.NewClient(APIPath(v.Name))
	if method == "GET" {
		data, err := client.Get(path)
		if err != nil {
			return err
		}
		fmt.Print(string(data))
		return nil
	}
	var body any
	if file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		if err := json.Unmarshal(data, &body); err != nil {
			return errs.Fail(errs.ExitUsage, "invalid json payload: %v", err)
		}
	}
	return client.Do(method, path, body)
}

// ActionCmd implements koto vm action VM FlushMetrics|InstanceStart|SendCtrlAltDel.
func ActionCmd(rest []string) error {
	if len(rest) != 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmAction)
	}
	v, err := Load(rest[0])
	if err != nil {
		return err
	}
	switch rest[1] {
	case "FlushMetrics", "InstanceStart", "SendCtrlAltDel":
		return fc.NewClient(APIPath(v.Name)).PutAction(rest[1])
	}
	return errs.Fail(errs.ExitUsage, "invalid action %q", rest[1])
}

// ConfigCmd implements koto vm config show|diff|export|apply|validate.
func ConfigCmd(rest []string) error {
	if len(rest) == 2 && rest[0] == "validate" {
		data, err := os.ReadFile(rest[1])
		if err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		next, err := decodeVMConfig(data)
		if err != nil {
			return err
		}
		_ = next
		util.Outf("valid")
		return nil
	}
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmConfig)
	}
	verb, name := rest[0], rest[1]
	v, err := Load(name)
	if err != nil {
		return err
	}
	switch verb {
	case "full":
		// GET /vm/config: the live FullVmConfiguration from Firecracker.
		if v.State != "running" && v.State != "paused" {
			return errs.Fail(errs.ExitFailed, "vm %s is %s; full config needs a running VM (use vm config show for the stored record)", v.Name, v.State)
		}
		data, err := fc.NewClient(APIPath(v.Name)).Get("/vm/config")
		if err != nil {
			return err
		}
		var raw any
		if json.Unmarshal(data, &raw) != nil {
			fmt.Print(string(data))
			return nil
		}
		out, _ := json.MarshalIndent(raw, "", "  ")
		fmt.Println(string(out))
		return nil
	case "show":
		data, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		fmt.Println(string(data))
	case "diff":
		return DiffCmd([]string{name})
	case "export":
		var output string
		fs := cli.NewFlags()
		fs.Str("o,output", &output)
		args, err := fs.Parse(rest[2:], cli.UsageVmConfigExport)
		if err != nil {
			return err
		}
		if len(args) != 0 || output == "" {
			return errs.Fail(errs.ExitUsage, cli.UsageVmConfigExport)
		}
		data, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		if err := os.WriteFile(output, data, 0o600); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		util.Outf("%s", output)
	case "apply":
		var file string
		fs := cli.NewFlags()
		fs.Str("f,file", &file)
		args, err := fs.Parse(rest[2:], cli.UsageVmConfigApply)
		if err != nil {
			return err
		}
		if len(args) != 0 || file == "" {
			return errs.Fail(errs.ExitUsage, cli.UsageVmConfigApply)
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		if v.State == "running" || v.State == "paused" {
			return errs.Fail(errs.ExitFailed, "stop vm %s before applying config", v.Name)
		}
		next, err := decodeVMConfig(data)
		if err != nil {
			return err
		}
		// Preserve identity/runtime fields the file must not wipe.
		next.Name, next.State = v.Name, v.State
		next.IP, next.MAC, next.PID, next.FCPID = v.IP, v.MAC, v.PID, v.FCPID
		next.CreatedAt = v.CreatedAt
		if len(next.Mounts) == 0 {
			next.Mounts = v.Mounts
		}
		if next.Image == "" {
			next.Image = v.Image
		}
		if next.Network == "" {
			next.Network = v.Network
		}
		if err := Save(next); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		util.Outf("%s", v.Name)
	default:
		return errs.Fail(errs.ExitUsage, "unknown vm config command %q", verb)
	}
	return nil
}

// NetworkInterfaceCmd implements koto vm network-interface ls|add|rm|mac|rate-limit (Firecracker v1.19.0).
func NetworkInterfaceCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmNetworkInterfaceD0F8)
	}
	verb := rest[0]
	if verb == "rate-limit" {
		if len(rest) < 2 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmNetworkInterfaceRateLimit)
		}
		return networkRateLimit(rest[1:])
	}
	if verb == "mac" && len(rest) == 5 && rest[1] == "set" {
		v, err := Load(rest[2])
		if err != nil {
			return err
		}
		if rest[3] != "eth0" {
			return errs.Fail(errs.ExitUsage, "mac set only supports eth0 (got %q); extra interfaces set MAC at add time", rest[3])
		}
		if _, err := net.ParseMAC(rest[4]); err != nil {
			return errs.Fail(errs.ExitUsage, "invalid MAC %q", rest[4])
		}
		v.MAC = rest[4]
		if err := saveOrFail(v); err != nil {
			return err
		}
		util.Outf("%s %s", rest[3], v.MAC)
		return nil
	}
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmNetworkInterface, verb)
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	switch verb {
	case "ls", "list":
		util.Outf("eth0 %s %s", v.MAC, v.IP)
		for _, e := range v.ExtraInterfaces {
			util.Outf("%s %s %s", e.ID, e.MAC, e.HostDev)
		}
	case "add":
		var id, hostDev, mac string
		var mtu, queues, dmb int
		fs := cli.NewFlags()
		fs.Str("id", &id)
		fs.Str("host-dev", &hostDev)
		fs.Str("mac", &mac)
		fs.Int("mtu", &mtu)
		fs.Int("queues", &queues)
		fs.Int("dmb-size-mib,dmb-size", &dmb)
		if _, err := fs.Parse(rest[2:], cli.UsageVmNetworkInterfaceAdd); err != nil {
			return err
		}
		if id == "" || hostDev == "" {
			return errs.Fail(errs.ExitUsage, cli.UsageVmNetworkInterfaceAdd)
		}
		if mac != "" {
			if _, err := net.ParseMAC(mac); err != nil {
				return errs.Fail(errs.ExitUsage, "invalid --mac %q", mac)
			}
		}
		for _, e := range v.ExtraInterfaces {
			if e.ID == id {
				return errs.Fail(errs.ExitFailed, "interface %q already exists on vm %s", id, v.Name)
			}
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		v.ExtraInterfaces = append(v.ExtraInterfaces, VMInterface{ID: id, HostDev: hostDev, MAC: mac, MTU: mtu, Queues: queues, DmbSizeMiB: dmb})
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return fc.NewClient(APIPath(v.Name)).PutNetworkInterface(fc.NetworkInterface{
				IfaceID: id, HostDevName: hostDev, GuestMAC: mac, MTU: mtu, Queues: queues, DmbSizeMiB: dmb,
			})
		}); err != nil {
			return err
		}
		util.Outf("%s", id)
	case "rm":
		var force bool
		fs := cli.NewFlags()
		fs.Bool("f,force", &force)
		args, err := fs.Parse(rest[2:], cli.UsageVmNetworkInterfaceRm)
		if err != nil {
			return err
		}
		ifaceID := "eth0"
		if len(args) > 0 {
			ifaceID = args[0]
		}
		kept := make([]VMInterface, 0, len(v.ExtraInterfaces))
		for _, e := range v.ExtraInterfaces {
			if e.ID != ifaceID {
				kept = append(kept, e)
			}
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		v.ExtraInterfaces = kept
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return fc.NewClient(APIPath(v.Name)).DeleteNetworkInterface(ifaceID, force)
		}); err != nil {
			return err
		}
		util.Outf("%s", v.Name)
	case "mac":
		if len(rest) == 4 && rest[2] == "set" {
			v.MAC = rest[3]
			if err := saveOrFail(v); err != nil {
				return err
			}
		}
		util.Outf("%s", v.MAC)
	default:
		return errs.Fail(errs.ExitUsage, "unknown vm network-interface command %q", verb)
	}
	return nil
}

// networkRateLimit implements rate-limit set|rm VM IFACE-ID. The limiters are
// stored on the VM record and re-applied at boot; a running/paused VM is
// also PATCHed live. Changing one direction leaves the other unchanged.
func networkRateLimit(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmNetworkInterfaceRateLimit)
	}
	verb := rest[0]
	if verb != "set" && verb != "rm" {
		return errs.Fail(errs.ExitUsage, "unknown network-interface rate-limit command %q", verb)
	}
	fs := cli.NewFlags()
	var rlFlags *netRateLimitFlags
	if verb == "set" {
		rlFlags = registerNetRateLimitFlags(fs)
	}
	args, err := fs.Parse(rest[1:], usageNetRateLimitSet)
	if err != nil {
		return err
	}
	if len(args) != 2 {
		if verb == "rm" {
			return errs.Fail(errs.ExitUsage, cli.UsageVmNetworkInterfaceRateLimitRm)
		}
		return errs.Fail(errs.ExitUsage, "%s", usageNetRateLimitSet)
	}
	v, err := Load(args[0])
	if err != nil {
		return err
	}
	if verb == "rm" {
		return applyNetRateLimit(v, args[1], nil, nil, true)
	}
	rx, tx, err := rlFlags.build()
	if err != nil {
		return err
	}
	return applyNetRateLimit(v, args[1], rx, tx, false)
}

// VsockCmd implements koto vm vsock ls|inspect|show|set|rm|connect|listen|exec.
func VsockCmd(rest []string, c Cmds) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmVsockAb59)
	}
	verb := rest[0]
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmVsock, verb)
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	switch verb {
	case "ls", "list", "inspect", "show":
		if v.VsockDisabled {
			util.Outf("disabled")
		} else {
			util.Outf("%d %s", VsockCIDOf(v), VsockPathOf(v))
		}
	case "set":
		var uds string
		var dmb, cid int
		fs := cli.NewFlags()
		fs.Str("uds-path", &uds)
		fs.Int("cid", &cid)
		fs.Int("dmb-size-mib,dmb-size", &dmb)
		args, err := fs.Parse(rest[2:], cli.UsageVmVsockSet)
		if err != nil {
			return err
		}
		if len(args) != 0 || uds == "" {
			return errs.Fail(errs.ExitUsage, cli.UsageVmVsockSet6A74)
		}
		if v.State == "running" || v.State == "paused" {
			return errs.Fail(errs.ExitFailed, "stop vm %s before changing its vsock socket", v.Name)
		}
		if !strings.HasPrefix(uds, "/") || len(uds) > 100 {
			return errs.Fail(errs.ExitUsage, "--uds-path must be absolute and at most 100 bytes")
		}
		v.VsockPath = uds
		v.VsockDisabled = false
		if cid != 0 {
			if cid < 3 {
				return errs.Fail(errs.ExitUsage, "invalid --cid %d (minimum 3)", cid)
			}
			v.VsockCID = cid
		}
		if dmb > 0 {
			v.VsockDmbMiB = dmb
		}
		if err := saveOrFail(v); err != nil {
			return err
		}
		util.Outf("%s", uds)
	case "rm":
		if len(rest) != 2 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmVsockRm)
		}
		if v.State == "running" || v.State == "paused" {
			return errs.Fail(errs.ExitFailed, "stop vm %s before removing its vsock device", v.Name)
		}
		v.VsockPath = ""
		v.VsockDisabled = true
		if err := saveOrFail(v); err != nil {
			return err
		}
		util.Outf("%s", v.Name)
	case "exec":
		return c.Exec(append([]string{v.Name}, rest[2:]...))
	case "listen":
		return errs.NotBuilt("koto vm vsock listen", "The Firecracker host UDS protocol supports host-to-guest connections, not a host-side guest service listener.")
	case "connect":
		if len(rest) < 3 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmVsockConnect)
		}
		return vsockConnect(v, rest[2])
	default:
		return errs.Fail(errs.ExitUsage, "unknown vm vsock command %q", verb)
	}
	return nil
}

// vsockConnect opens a host-to-guest stream on one port and copies it to stdin and stdout.
func vsockConnect(v *KotoVM, portText string) error {
	port, err := parseVsockPort(portText)
	if err != nil {
		return err
	}
	conn, err := net.DialTimeout("unix", VsockPathOf(v), 2*time.Second)
	if err != nil {
		return errs.Fail(errs.ExitHost, "connect to vm %s vsock: %v", v.Name, err)
	}
	if _, err := fmt.Fprintf(conn, "CONNECT %d\n", port); err != nil {
		conn.Close()
		return errs.Fail(errs.ExitHost, "vsock handshake: %v", err)
	}
	reader := newBufReader(conn)
	response, err := reader.ReadString('\n')
	if err != nil {
		conn.Close()
		return errs.Fail(errs.ExitHost, "vsock handshake: %v", err)
	}
	if !strings.HasPrefix(response, "OK ") {
		conn.Close()
		return errs.Fail(errs.ExitFailed, "vsock connect rejected: %s", strings.TrimSpace(response))
	}
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(conn, os.Stdin)
		_ = conn.Close()
		close(done)
	}()
	_, copyErr := io.Copy(os.Stdout, reader)
	_ = conn.Close()
	<-done
	if copyErr != nil && !isClosedErr(copyErr) {
		return errs.Fail(errs.ExitFailed, "vsock stream: %v", copyErr)
	}
	return nil
}

// decodeVMConfig strictly decodes + validates a VM config file.
func decodeVMConfig(data []byte) (*KotoVM, error) {
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	var next KotoVM
	if err := dec.Decode(&next); err != nil {
		return nil, errs.Fail(errs.ExitUsage, "invalid VM config: %v", err)
	}
	if next.CPUs < 0 || next.CPUs > 64 {
		return nil, errs.Fail(errs.ExitUsage, "invalid CPUs %d (1..64)", next.CPUs)
	}
	if next.MemoryMiB < 0 || (next.MemoryMiB > 0 && next.MemoryMiB < 16) {
		return nil, errs.Fail(errs.ExitUsage, "invalid MemoryMiB %d (minimum 16)", next.MemoryMiB)
	}
	if next.Restart != "" && next.Restart != "no" && next.Restart != "on-failure" && next.Restart != "always" {
		return nil, errs.Fail(errs.ExitUsage, "invalid Restart %q", next.Restart)
	}
	return &next, nil
}
