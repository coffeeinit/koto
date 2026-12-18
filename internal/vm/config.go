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
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/util"
)

// InstanceInfoCmd implements koto vm instance-info NAME via Firecracker GET /.
func InstanceInfoCmd(rest []string) error {
	if len(rest) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm instance-info NAME")
	}
	v, err := Load(rest[0])
	if err != nil {
		return err
	}
	if v.State == "running" || v.State == "paused" {
		info, err := fc.NewClient(APIPath(v.Name)).GetInstanceInfo()
		if err == nil {
			return cli.InspectObjects([]any{info}, "")
		}
	}
	return cli.InspectObjects([]any{fc.InstanceInfo{
		ID:         v.Name,
		State:      v.State,
		VmmVersion: fc.TargetVersion,
		AppName:    "koto",
	}}, "")
}

// MetricsCmd implements koto vm metrics NAME [-o FILE] and koto vm metrics-export.
func MetricsCmd(rest []string, export bool) error {
	var output string
	var watch bool
	var interval int
	fs := cli.NewFlags()
	fs.Bool("watch", &watch)
	fs.Int("interval", &interval)
	fs.Str("o,output", &output)
	args, err := fs.Parse(rest, "usage: koto vm metrics NAME [--interval SECONDS] [--watch]")
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm metrics NAME")
	}
	v, err := Load(args[0])
	if err != nil {
		return err
	}
	line := fmt.Sprintf("CPU=%d MemoryMiB=%d State=%s IP=%s", v.CPUs, v.MemoryMiB, v.State, v.IP)
	if export && output != "" {
		if err := os.WriteFile(output, []byte(line+"\n"), 0o600); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		util.Outf("%s", output)
		return nil
	}
	util.Outf("%s", line)
	return nil
}

// DiffCmd implements koto vm diff NAME. It is not built: the rootfs is read-only.
func DiffCmd(rest []string) error {
	if len(rest) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm diff NAME")
	}
	if _, err := Load(rest[0]); err != nil {
		return err
	}
	return errs.NotBuilt("koto vm diff", "The rootfs is read-only and the runtime does not retain a writable-root overlay to compare.")
}

// CommitCmd implements koto vm commit NAME IMAGE. It is not built for the same reason as diff.
func CommitCmd(rest []string) error {
	if len(rest) != 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm commit NAME IMAGE")
	}
	if _, err := Load(rest[0]); err != nil {
		return err
	}
	if _, err := image.ParseImageRef(rest[1]); err != nil {
		return err
	}
	return errs.NotBuilt("koto vm commit", "The rootfs is read-only and the runtime does not retain a writable-root overlay to commit.")
}

// ResizeCmd implements koto vm resize NAME --cpus N --memory MiB (also koto vm update).
func ResizeCmd(rest []string) error {
	var cpus int
	var memory string
	fs := cli.NewFlags()
	fs.Int("cpus", &cpus)
	fs.Str("memory", &memory)
	args, err := fs.Parse(rest, "usage: koto vm resize NAME --cpus N --memory MiB")
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm resize NAME --cpus N --memory MiB")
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
		return errs.Fail(errs.ExitUsage, "usage: koto vm boot-source <show|set> VM")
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
		args, err := fs.Parse(rest[2:], "usage: koto vm boot-source set VM --kernel PATH [--args ARGS] [--initrd PATH]")
		if err != nil {
			return err
		}
		if len(args) != 0 || kernel == "" {
			return errs.Fail(errs.ExitUsage, "usage: koto vm boot-source set VM --kernel PATH [--args ARGS] [--initrd PATH]")
		}
		v.Kernel = kernel
		if argsText != "" {
			v.BootArgs = argsText
		}
		if initrd != "" {
			v.Initrd = initrd
		}
		if err := saveOrFail(v); err != nil {
			return err
		}
		if v.State == "running" || v.State == "paused" {
			return client.PutBootSource(fc.BootSource{
				KernelImagePath: kernel,
				BootArgs:        argsText,
				InitrdPath:      initrd,
			})
		}
		util.Outf("%s", v.Name)
		return nil
	default:
		return errs.Fail(errs.ExitUsage, "usage: koto vm boot-source <show|set> VM")
	}
}

// MachineConfigCmd implements koto vm machine-config show|set|patch (Firecracker v1.19.0).
func MachineConfigCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm machine-config <show|set|patch>")
	}
	verb := rest[0]
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm machine-config %s VM", verb)
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	client := fc.NewClient(APIPath(v.Name))
	switch verb {
	case "show":
		if v.State == "running" || v.State == "paused" {
			data, err := client.Get("/machine-config")
			if err != nil {
				return err
			}
			fmt.Print(string(data))
			return nil
		}
		return cli.InspectObjects([]any{fc.MachineConfiguration{
			VcpuCount:        v.CPUs,
			MemSizeMiB:       v.MemoryMiB,
			SMT:              v.SMT,
			CPUTemplate:      v.CPUTemplate,
			HugePages:        v.HugePages,
			TrackDirtyPages:  v.TrackDirtyPages,
			PCIeHotplugPorts: v.PCIeHotplugPorts,
		}}, "")
	case "set":
		var cpus, memMiB, pciePorts int
		var smt, trackDirty bool
		var cpuTemplate, hugePages, memStr string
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
		args, err := fs.Parse(rest[2:], "usage: koto vm machine-config set VM [--vcpus N] [--memory MiB] [--smt] [--cpu-template T] [--huge-pages H] [--track-dirty-pages] [--pcie-hotplug-ports N]")
		if err != nil {
			return err
		}
		if len(args) != 0 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm machine-config set VM [flags]")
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
		if err := saveOrFail(v); err != nil {
			return err
		}
		if v.State == "running" || v.State == "paused" {
			return client.PatchMachineConfig(patch)
		}
		util.Outf("%s", v.Name)
		return nil
	case "patch":
		var file string
		fs := cli.NewFlags()
		fs.Str("f,file", &file)
		args, err := fs.Parse(rest[2:], "usage: koto vm machine-config patch VM -f FILE")
		if err != nil {
			return err
		}
		if len(args) != 0 || file == "" {
			return errs.Fail(errs.ExitUsage, "usage: koto vm machine-config patch VM -f FILE")
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		var body fc.MachineConfigPatch
		if err := json.Unmarshal(data, &body); err != nil {
			return errs.Fail(errs.ExitUsage, "invalid machine config: %v", err)
		}
		return client.PatchMachineConfig(body)
	default:
		return errs.Fail(errs.ExitUsage, "unknown vm machine-config command %q", verb)
	}
}

// CPUConfigCmd implements koto vm cpu-config show|set (Firecracker v1.19.0).
func CPUConfigCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm cpu-config <show|set> VM [-f FILE | TEMPLATE]")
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
		args, err := fs.Parse(rest[2:], "usage: koto vm cpu-config set VM [-f FILE | TEMPLATE]")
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
			v.CustomCPUConfig = &cfg
			if err := saveOrFail(v); err != nil {
				return err
			}
			if v.State == "running" || v.State == "paused" {
				return client.PutCpuConfig(cfg)
			}
			util.Outf("%s", v.Name)
			return nil
		}
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm cpu-config set VM [-f FILE | TEMPLATE]")
		}
		template := args[0]
		if !fc.IsValidCPUTemplate(template) {
			return errs.Fail(errs.ExitUsage, "invalid CPU template %q (valid: %s)", template, strings.Join(fc.ValidCPUTemplates, ", "))
		}
		v.CPUTemplate = template
		if err := saveOrFail(v); err != nil {
			return err
		}
		if v.State == "running" || v.State == "paused" {
			return client.PatchMachineConfig(fc.MachineConfigPatch{CPUTemplate: &template})
		}
		util.Outf("%s", template)
		return nil
	}
	return errs.Fail(errs.ExitUsage, "usage: koto vm cpu-config <show|set> VM")
}

// BalloonCmd implements koto vm balloon show|set|statistics|hinting|reporting (Firecracker v1.19.0).
func BalloonCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm balloon <show|set|statistics|hinting|reporting> VM")
	}
	verb := rest[0]
	// Handle "balloon hinting <status|start|stop> VM" and "balloon reporting <enable|disable> VM"
	if verb == "hinting" {
		if len(rest) < 3 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm balloon hinting <status|start|stop> VM [--ack-count N]")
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
			var ack int
			fs := cli.NewFlags()
			fs.Int("ack-count", &ack)
			if _, err := fs.Parse(rest[3:], "usage: koto vm balloon hinting start VM [--ack-count N]"); err != nil {
				return err
			}
			var req *fc.BalloonHintingStart
			if ack > 0 {
				req = &fc.BalloonHintingStart{AcknowledgeCount: ack}
			}
			if v.Balloon != nil {
				v.Balloon.FreePageHinting = true
				_ = saveOrFail(v)
			}
			return client.StartBalloonHinting(req)
		case "stop":
			if v.Balloon != nil {
				v.Balloon.FreePageHinting = false
				_ = saveOrFail(v)
			}
			return client.StopBalloonHinting()
		default:
			return errs.Fail(errs.ExitUsage, "usage: koto vm balloon hinting <status|start|stop> VM")
		}
	}
	if verb == "reporting" {
		if len(rest) != 3 || (rest[1] != "enable" && rest[1] != "disable") {
			return errs.Fail(errs.ExitUsage, "usage: koto vm balloon reporting <enable|disable> VM")
		}
		v, err := Load(rest[2])
		if err != nil {
			return err
		}
		if v.Balloon == nil {
			v.Balloon = &BalloonConfig{DeflateOnOOM: true}
		}
		v.Balloon.FreePageReporting = rest[1] == "enable"
		if err := saveOrFail(v); err != nil {
			return err
		}
		if v.State == "running" || v.State == "paused" {
			return fc.NewClient(APIPath(v.Name)).PutBalloon(fc.Balloon{
				AmountMiB:             v.Balloon.TargetMiB,
				DeflateOnOOM:          v.Balloon.DeflateOnOOM,
				StatsPollingIntervalS: v.Balloon.StatsPollingIntervalS,
				FreePageReporting:     v.Balloon.FreePageReporting,
				FreePageHinting:       v.Balloon.FreePageHinting,
			})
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
		args, err := fs.Parse(rest[2:], "usage: koto vm balloon set VM --target MiB [--deflate-on-oom] [--stats-polling S] [--free-page-reporting] [--free-page-hinting]")
		if err != nil {
			return err
		}
		if len(args) != 0 || target < 0 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm balloon set VM --target MiB")
		}
		v.Balloon = &BalloonConfig{
			TargetMiB:             target,
			DeflateOnOOM:          deflateOnOOM,
			StatsPollingIntervalS: statsPolling,
			FreePageReporting:     reporting,
			FreePageHinting:       hinting,
		}
		if err := saveOrFail(v); err != nil {
			return err
		}
		if v.State == "running" || v.State == "paused" {
			if err := client.PatchBalloon(fc.BalloonUpdate{AmountMiB: target}); err != nil {
				return client.PutBalloon(fc.Balloon{
					AmountMiB:             target,
					DeflateOnOOM:          deflateOnOOM,
					StatsPollingIntervalS: statsPolling,
					FreePageReporting:     reporting,
					FreePageHinting:       hinting,
				})
			}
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
		return errs.Fail(errs.ExitUsage, "usage: koto vm balloon <show|set|statistics|hinting|reporting> VM")
	}
}

// EntropyCmd implements koto vm entropy show|set VM (Firecracker v1.19.0).
func EntropyCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm entropy <show|set> VM")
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
		args, err := fs.Parse(rest[2:], "usage: koto vm entropy set VM [--bw-bytes SIZE] [--ops-per-sec N] [--disable]")
		if err != nil {
			return err
		}
		if len(args) != 0 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm entropy set VM [--bw-bytes SIZE] [--ops-per-sec N] [--disable]")
		}
		if disable {
			v.Entropy = &EntropyConfig{Enabled: false}
			return saveOrFail(v)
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
			rl.Ops = &fc.TokenBucket{Size: opsSize, RefillTime: opsRefill}
		}
		v.Entropy = &EntropyConfig{Enabled: true, RateLimiter: rl}
		if err := saveOrFail(v); err != nil {
			return err
		}
		if v.State == "running" || v.State == "paused" {
			return client.PutEntropy(fc.EntropyDevice{RateLimiter: rl})
		}
		util.Outf("%s", v.Name)
		return nil
	}
	return errs.Fail(errs.ExitUsage, "usage: koto vm entropy <show|set> VM")
}

// SerialCmd implements koto vm serial show|set VM (Firecracker v1.19.0).
func SerialCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm serial <show|set> VM")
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
		fs := cli.NewFlags()
		fs.Str("out-path", &outPath)
		fs.Str("bw-bytes", &bwStr)
		args, err := fs.Parse(rest[2:], "usage: koto vm serial set VM [--out-path PATH] [--bw-bytes SIZE]")
		if err != nil {
			return err
		}
		if len(args) != 0 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm serial set VM [--out-path PATH] [--bw-bytes SIZE]")
		}
		var rl *fc.RateLimiter
		if bwStr != "" {
			sz, err := util.ParseSize(bwStr)
			if err != nil || sz < 1 {
				return errs.Fail(errs.ExitUsage, "invalid --bw-bytes %q", bwStr)
			}
			rl = &fc.RateLimiter{Bandwidth: &fc.TokenBucket{Size: sz, RefillTime: 1000}}
		}
		v.Serial = &SerialConfig{OutPath: outPath, RateLimiter: rl}
		if err := saveOrFail(v); err != nil {
			return err
		}
		if v.State == "running" || v.State == "paused" {
			return fc.NewClient(APIPath(v.Name)).PutSerial(fc.SerialConfig{SerialOutPath: outPath, RateLimiter: rl})
		}
		util.Outf("%s", v.Name)
		return nil
	}
	return errs.Fail(errs.ExitUsage, "usage: koto vm serial <show|set> VM")
}

// HotplugCmd implements koto vm hotplug-memory show|set|resize (Firecracker v1.19.0).
func HotplugCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm hotplug-memory <show|set|resize> VM")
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
		args, err := fs.Parse(rest[2:], "usage: koto vm hotplug-memory set VM --total-size MiB [--slot-size MiB] [--block-size MiB]")
		if err != nil {
			return err
		}
		if totalSize == 0 {
			totalSize = size
		}
		if len(args) != 0 || totalSize <= 0 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm hotplug-memory set VM --total-size MiB")
		}
		v.MemoryHotplug = &MemoryHotplugConfig{TotalSizeMiB: totalSize, SlotSizeMiB: slotSize, BlockSizeMiB: blockSize}
		if err := saveOrFail(v); err != nil {
			return err
		}
		if v.State == "running" || v.State == "paused" {
			return client.PutHotplugMemory(fc.HotplugMemory{
				TotalSizeMiB: totalSize, SlotSizeMiB: slotSize, BlockSizeMiB: blockSize,
			})
		}
		util.Outf("%s", v.Name)
		return nil
	case "resize":
		var requested int
		fs := cli.NewFlags()
		fs.Int("requested-size,size", &requested)
		args, err := fs.Parse(rest[2:], "usage: koto vm hotplug-memory resize VM --requested-size MiB")
		if err != nil {
			return err
		}
		if len(args) != 0 || requested < 0 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm hotplug-memory resize VM --requested-size MiB")
		}
		return client.PatchHotplugMemory(fc.HotplugMemoryUpdate{RequestedSizeMiB: requested})
	}
	return errs.Fail(errs.ExitUsage, "usage: koto vm hotplug-memory <show|set|resize> VM")
}

// EnclaveCmd implements koto vm enclave show|set (Firecracker v1.19.0).
func EnclaveCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm enclave <show|set> VM [--enabled] [-f FILE]")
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
		var enabled bool
		var file string
		fs := cli.NewFlags()
		fs.Bool("enabled", &enabled)
		fs.Str("f,file", &file)
		args, err := fs.Parse(rest[2:], "usage: koto vm enclave set VM [--enabled] [-f FILE]")
		if err != nil {
			return err
		}
		if len(args) != 0 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm enclave set VM [--enabled] [-f FILE]")
		}
		var cfg map[string]any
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
		v.Enclave = &EnclaveConfig{Enabled: enabled, Config: cfg}
		if err := saveOrFail(v); err != nil {
			return err
		}
		if v.State == "running" || v.State == "paused" {
			return client.PutEnclave(fc.Enclave{Enabled: enabled, Config: cfg})
		}
		util.Outf("%s", v.Name)
		return nil
	default:
		return errs.Fail(errs.ExitUsage, "usage: koto vm enclave <show|set> VM")
	}
}

// PmemCmd implements koto vm pmem ls|add|inspect|rm|rate-limit (Firecracker v1.19.0).
func PmemCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm pmem <ls|add|inspect|rm|rate-limit> VM")
	}
	verb := rest[0]
	if verb == "rate-limit" {
		if len(rest) < 4 || rest[1] != "set" {
			return errs.Fail(errs.ExitUsage, "usage: koto vm pmem rate-limit set VM ID --bw-bytes SIZE")
		}
		var bwStr string
		fs := cli.NewFlags()
		fs.Str("bw-bytes", &bwStr)
		args, err := fs.Parse(rest[2:], "usage: koto vm pmem rate-limit set VM ID --bw-bytes SIZE")
		if err != nil {
			return err
		}
		if len(args) != 2 || bwStr == "" {
			return errs.Fail(errs.ExitUsage, "usage: koto vm pmem rate-limit set VM ID --bw-bytes SIZE")
		}
		v, err := Load(args[0])
		if err != nil {
			return err
		}
		sz, err := util.ParseSize(bwStr)
		if err != nil || sz < 1 {
			return errs.Fail(errs.ExitUsage, "invalid --bw-bytes %q", bwStr)
		}
		return fc.NewClient(APIPath(v.Name)).PatchPmem(fc.PmemPatch{
			ID:          args[1],
			RateLimiter: &fc.RateLimiter{Bandwidth: &fc.TokenBucket{Size: sz, RefillTime: 1000}},
		})
	}
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm pmem %s VM", verb)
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
		args, err := fs.Parse(rest[2:], "usage: koto vm pmem add VM --id ID --path FILE [--read-only] [--root]")
		if err != nil {
			return err
		}
		if len(args) != 0 || id == "" || pathOnHost == "" {
			return errs.Fail(errs.ExitUsage, "usage: koto vm pmem add VM --id ID --path FILE")
		}
		p := VMPmemConfig{ID: id, PathOnHost: pathOnHost, ReadOnly: ro, RootDevice: rootDev}
		v.Pmem = append(v.Pmem, p)
		if err := saveOrFail(v); err != nil {
			return err
		}
		if v.State == "running" || v.State == "paused" {
			return client.PutPmem(fc.Pmem{ID: id, PathOnHost: pathOnHost, ReadOnly: ro, RootDevice: rootDev})
		}
		util.Outf("%s", id)
		return nil
	case "inspect":
		if len(rest) != 3 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm pmem inspect VM ID")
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
		args, err := fs.Parse(rest[2:], "usage: koto vm pmem rm VM ID [--force]")
		if err != nil {
			return err
		}
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm pmem rm VM ID [--force]")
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
		if v.State == "running" || v.State == "paused" {
			if err := client.DeletePmem(id, force); err != nil {
				return err
			}
		}
		v.Pmem = kept
		if err := saveOrFail(v); err != nil {
			return err
		}
		util.Outf("%s", id)
		return nil
	default:
		return errs.Fail(errs.ExitUsage, "usage: koto vm pmem <ls|add|inspect|rm|rate-limit> VM")
	}
}

// DevicePassthroughCmd implements koto vm device-passthrough ls|add|inspect|rm (Firecracker v1.19.0).
func DevicePassthroughCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm device-passthrough <ls|add|inspect|rm> VM")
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
		args, err := fs.Parse(rest[2:], "usage: koto vm device-passthrough add VM --id ID [--host-device PATH] [--pci-address BDF]")
		if err != nil {
			return err
		}
		if len(args) != 0 || id == "" {
			return errs.Fail(errs.ExitUsage, "usage: koto vm device-passthrough add VM --id ID")
		}
		dev := VMPassthroughConfig{
			ID: id, Type: typ, HostDevice: hostDev, PCIAddress: pciAddr,
			IOMMUGroup: iommuGroup, MSIVectors: msi, BarSizeMiB: barMiB,
		}
		v.Passthrough = append(v.Passthrough, dev)
		if err := saveOrFail(v); err != nil {
			return err
		}
		if v.State == "running" || v.State == "paused" {
			return client.PutDevicePassthrough(fc.DevicePassthrough{
				ID: id, Type: typ, HostDevice: hostDev, PCIAddress: pciAddr,
				IOMMUGroup: iommuGroup, MSIVectors: msi, BarSizeMiB: barMiB,
			})
		}
		util.Outf("%s", id)
		return nil
	case "inspect":
		if len(rest) != 3 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm device-passthrough inspect VM ID")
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
		args, err := fs.Parse(rest[2:], "usage: koto vm device-passthrough rm VM ID [--force]")
		if err != nil {
			return err
		}
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm device-passthrough rm VM ID [--force]")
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
		if v.State == "running" || v.State == "paused" {
			if err := client.DeleteDevicePassthrough(id, force); err != nil {
				return err
			}
		}
		v.Passthrough = kept
		if err := saveOrFail(v); err != nil {
			return err
		}
		util.Outf("%s", id)
		return nil
	default:
		return errs.Fail(errs.ExitUsage, "usage: koto vm device-passthrough <ls|add|inspect|rm> VM")
	}
}

// LoggerCmd implements koto vm logger set VM --level LEVEL.
func LoggerCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm logger set VM --level LEVEL")
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	var level, logPath string
	fs := cli.NewFlags()
	fs.Str("level", &level)
	fs.Str("log-path", &logPath)
	args, err := fs.Parse(rest[2:], "usage: koto vm logger set VM --level LEVEL [--log-path PATH]")
	if err != nil {
		return err
	}
	if len(args) == 1 && level == "" {
		level = args[0]
		args = nil
	}
	if len(args) != 0 || level == "" {
		return errs.Fail(errs.ExitUsage, "usage: koto vm logger set VM <LEVEL|--level LEVEL>")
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
		return errs.Fail(errs.ExitUsage, "usage: koto vm mmds <show|inspect|enable|disable|version|set|patch|get|config>")
	}
	verb := rest[0]
	if verb == "config" {
		if len(rest) < 3 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm mmds config <show|set> VM [flags]")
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
			args, err := fs.Parse(rest[3:], "usage: koto vm mmds config set VM [--version V1|V2] [--ipv4 ADDR] [--imds-compat] [--disable-host-get] [--iface ID]")
			if err != nil {
				return err
			}
			if len(args) != 0 {
				return errs.Fail(errs.ExitUsage, "usage: koto vm mmds config set VM [flags]")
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
			if err := saveOrFail(v); err != nil {
				return err
			}
			if v.State == "running" || v.State == "paused" {
				return fc.NewClient(APIPath(v.Name)).PutMMDSConfig(fc.MmdsConfig{
					Version:           v.MMDS.Version,
					IPv4Address:       v.MMDS.IPv4Address,
					NetworkInterfaces: v.MMDS.Interfaces,
					ImdsCompat:        v.MMDS.ImdsCompat,
					DisableHostGet:    v.MMDS.DisableHostGet,
				})
			}
			util.Outf("%s", v.Name)
			return nil
		default:
			return errs.Fail(errs.ExitUsage, "usage: koto vm mmds config <show|set> VM")
		}
	}
	if verb == "version" {
		if len(rest) != 4 || rest[1] != "set" {
			return errs.Fail(errs.ExitUsage, "usage: koto vm mmds version set VM <V1|V2>")
		}
		version := strings.ToUpper(rest[3])
		if version != "V1" && version != "V2" {
			return errs.Fail(errs.ExitUsage, "usage: koto vm mmds version set VM <V1|V2>")
		}
		v, err := Load(rest[2])
		if err != nil {
			return err
		}
		if v.MMDS == nil {
			v.MMDS = &MMDSConfig{Enabled: true}
		}
		v.MMDS.Version = version
		if err := saveOrFail(v); err != nil {
			return err
		}
		if v.State == "running" || v.State == "paused" {
			ifaces := v.MMDS.Interfaces
			if len(ifaces) == 0 && v.Network != "none" {
				ifaces = []string{"eth0"}
			}
			return fc.NewClient(APIPath(v.Name)).PutMMDSConfig(fc.MmdsConfig{
				Version:           v.MMDS.Version,
				IPv4Address:       v.MMDS.IPv4Address,
				NetworkInterfaces: ifaces,
				ImdsCompat:        v.MMDS.ImdsCompat,
				DisableHostGet:    v.MMDS.DisableHostGet,
			})
		}
		util.Outf("%s", v.MMDS.Version)
		return nil
	}

	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm mmds %s VM", verb)
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	client := fc.NewClient(APIPath(v.Name))
	switch verb {
	case "enable":
		if v.MMDS == nil {
			v.MMDS = &MMDSConfig{Enabled: true, Version: "V2", IPv4Address: "169.254.169.254"}
		} else {
			v.MMDS.Enabled = true
		}
		if len(v.MMDS.Interfaces) == 0 && v.Network != "none" {
			v.MMDS.Interfaces = []string{"eth0"}
		}
		if err := saveOrFail(v); err != nil {
			return err
		}
		if v.State == "running" {
			return client.PutMMDSConfig(fc.MmdsConfig{
				Version:           v.MMDS.Version,
				IPv4Address:       v.MMDS.IPv4Address,
				NetworkInterfaces: v.MMDS.Interfaces,
				ImdsCompat:        v.MMDS.ImdsCompat,
				DisableHostGet:    v.MMDS.DisableHostGet,
			})
		}
		util.Outf("%s", v.Name)
		return nil
	case "disable":
		if v.MMDS == nil {
			v.MMDS = &MMDSConfig{}
		}
		v.MMDS.Enabled = false
		if err := saveOrFail(v); err != nil {
			return err
		}
		if v.State == "running" || v.State == "paused" {
			// Firecracker has no MMDS off switch: clear the data now,
			// persisted Enabled=false stops re-apply on next boot.
			if err := client.PutMMDS(map[string]any{}); err != nil {
				return err
			}
			util.Outf("%s (mmds data cleared; fully off after restart)", v.Name)
			return nil
		}
		util.Outf("%s", v.Name)
		return nil
	case "set", "patch":
		var file string
		fs := cli.NewFlags()
		fs.Str("f,file", &file)
		args, err := fs.Parse(rest[2:], "usage: koto vm mmds "+verb+" VM -f FILE")
		if err != nil {
			return err
		}
		if len(args) != 0 || file == "" {
			return errs.Fail(errs.ExitUsage, "usage: koto vm mmds %s VM -f FILE", verb)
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
		return errs.Fail(errs.ExitUsage, "usage: koto vm mmds <show|inspect|enable|disable|version|set|patch|get|config>")
	}
}

// APICmd implements koto vm api raw VM METHOD PATH [--allow-write] [-f FILE].
func APICmd(rest []string) error {
	if len(rest) < 4 || rest[0] != "raw" {
		return errs.Fail(errs.ExitUsage, "usage: koto vm api raw VM METHOD PATH [--allow-write] [-f FILE]")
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
	if _, err := fs.Parse(rest[4:], "usage: koto vm api raw VM METHOD PATH [--allow-write] [-f FILE]"); err != nil {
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
		return errs.Fail(errs.ExitUsage, "usage: koto vm action VM <FlushMetrics|InstanceStart|SendCtrlAltDel>")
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
		var next KotoVM
		if err := json.Unmarshal(data, &next); err != nil {
			return errs.Fail(errs.ExitUsage, "invalid VM config: %v", err)
		}
		util.Outf("valid")
		return nil
	}
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm config <show|diff|export|apply|validate> VM")
	}
	verb, name := rest[0], rest[1]
	v, err := Load(name)
	if err != nil {
		return err
	}
	switch verb {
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
		args, err := fs.Parse(rest[2:], "usage: koto vm config export VM -o FILE")
		if err != nil {
			return err
		}
		if len(args) != 0 || output == "" {
			return errs.Fail(errs.ExitUsage, "usage: koto vm config export VM -o FILE")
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
		args, err := fs.Parse(rest[2:], "usage: koto vm config apply VM -f FILE")
		if err != nil {
			return err
		}
		if len(args) != 0 || file == "" {
			return errs.Fail(errs.ExitUsage, "usage: koto vm config apply VM -f FILE")
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		var next KotoVM
		if err := json.Unmarshal(data, &next); err != nil {
			return errs.Fail(errs.ExitUsage, "invalid VM config: %v", err)
		}
		next.Name = v.Name
		next.State = v.State
		if err := Save(&next); err != nil {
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
		return errs.Fail(errs.ExitUsage, "usage: koto vm network-interface <ls|add|rm|mac|rate-limit>")
	}
	verb := rest[0]
	if verb == "rate-limit" {
		if len(rest) < 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm network-interface rate-limit <set|rm> VM IFACE-ID")
		}
		return networkRateLimit(rest[1:])
	}
	if verb == "mac" && len(rest) == 5 && rest[1] == "set" {
		v, err := Load(rest[2])
		if err != nil {
			return err
		}
		v.MAC = rest[4]
		if err := saveOrFail(v); err != nil {
			return err
		}
		util.Outf("%s %s", rest[3], v.MAC)
		return nil
	}
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm network-interface %s VM", verb)
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	switch verb {
	case "ls", "list":
		util.Outf("eth0 %s %s", v.MAC, v.IP)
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
		if _, err := fs.Parse(rest[2:], "usage: koto vm network-interface add VM [--id ID --host-dev TAP --mac MAC]"); err != nil {
			return err
		}
		if id != "" && hostDev != "" && (v.State == "running" || v.State == "paused") {
			return fc.NewClient(APIPath(v.Name)).PutNetworkInterface(fc.NetworkInterface{
				IfaceID:     id,
				HostDevName: hostDev,
				GuestMAC:    mac,
				MTU:         mtu,
				Queues:      queues,
				DmbSizeMiB:  dmb,
			})
		}
		util.Outf("%s", v.MAC)
	case "rm":
		var force bool
		fs := cli.NewFlags()
		fs.Bool("f,force", &force)
		args, err := fs.Parse(rest[2:], "usage: koto vm network-interface rm VM [IFACE-ID] [--force]")
		if err != nil {
			return err
		}
		ifaceID := "eth0"
		if len(args) > 0 {
			ifaceID = args[0]
		}
		if v.State == "running" || v.State == "paused" {
			if err := fc.NewClient(APIPath(v.Name)).DeleteNetworkInterface(ifaceID, force); err != nil {
				return err
			}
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

// networkRateLimit implements rate-limit set|rm VM IFACE-ID.
func networkRateLimit(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm network-interface rate-limit <set|rm> VM IFACE-ID")
	}
	verb := rest[0]
	if verb != "set" && verb != "rm" {
		return errs.Fail(errs.ExitUsage, "unknown network-interface rate-limit command %q", verb)
	}
	var rxBW, txBW string
	fs := cli.NewFlags()
	if verb == "set" {
		fs.Str("rx-bw", &rxBW)
		fs.Str("tx-bw", &txBW)
	}
	args, err := fs.Parse(rest[1:], "usage: koto vm network-interface rate-limit set VM IFACE-ID [--rx-bw BYTES-PER-SECOND] [--tx-bw BYTES-PER-SECOND]")
	if err != nil {
		return err
	}
	if len(args) != 2 || (verb == "set" && rxBW == "" && txBW == "") {
		if verb == "rm" {
			return errs.Fail(errs.ExitUsage, "usage: koto vm network-interface rate-limit rm VM IFACE-ID")
		}
		return errs.Fail(errs.ExitUsage, "usage: koto vm network-interface rate-limit set VM IFACE-ID [--rx-bw BYTES-PER-SECOND] [--tx-bw BYTES-PER-SECOND]")
	}
	v, err := Load(args[0])
	if err != nil {
		return err
	}
	if v.State != "running" {
		return errs.Fail(errs.ExitFailed, "vm %s must be running to change its network rate limit", v.Name)
	}
	if args[1] != "eth0" {
		return errs.NotFound("network interface", args[1])
	}
	payload, err := networkRateLimiterPayload(args[1], rxBW, txBW, verb == "rm")
	if err != nil {
		return err
	}
	if err := fc.NewClient(APIPath(v.Name)).Do("PATCH", "/network-interfaces/"+args[1], payload); err != nil {
		return err
	}
	util.Outf("%s %s", v.Name, args[1])
	return nil
}

// networkRateLimiterPayload builds the Firecracker rate limiter body.
func networkRateLimiterPayload(ifaceID, rxBW, txBW string, remove bool) (map[string]any, error) {
	payload := map[string]any{"iface_id": ifaceID}
	makeLimiter := func(size int64) map[string]any {
		return map[string]any{"bandwidth": map[string]any{
			"size": size, "refill_time": 1000,
		}}
	}
	if remove {
		for _, direction := range []string{"rx", "tx"} {
			payload[direction+"_rate_limiter"] = map[string]any{
				"bandwidth": map[string]any{"size": 0, "refill_time": 0},
				"ops":       map[string]any{"size": 0, "refill_time": 0},
			}
		}
		return payload, nil
	}
	for _, rate := range []struct {
		direction string
		value     string
	}{
		{"rx", rxBW},
		{"tx", txBW},
	} {
		if rate.value == "" {
			continue
		}
		size, err := util.ParseSize(rate.value)
		if err != nil || size < 1 {
			return nil, errs.Fail(errs.ExitUsage, "invalid --%s-bw %q (want a positive bytes-per-second value)", rate.direction, rate.value)
		}
		payload[rate.direction+"_rate_limiter"] = makeLimiter(size)
	}
	if rxBW == "" && txBW == "" {
		return nil, errs.Fail(errs.ExitUsage, "at least one of --rx-bw or --tx-bw is required")
	}
	return payload, nil
}

// VsockCmd implements koto vm vsock ls|inspect|show|set|rm|connect|listen|exec.
func VsockCmd(rest []string, c Cmds) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm vsock <ls|inspect|show|set|rm|connect|listen|exec>")
	}
	verb := rest[0]
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm vsock %s VM", verb)
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	switch verb {
	case "ls", "list", "inspect", "show":
		util.Outf("%d %s", guestCID, VsockPathOf(v))
	case "set":
		var uds string
		var dmb, cid int
		fs := cli.NewFlags()
		fs.Str("uds-path", &uds)
		fs.Int("cid", &cid)
		fs.Int("dmb-size-mib,dmb-size", &dmb)
		args, err := fs.Parse(rest[2:], "usage: koto vm vsock set VM --uds-path PATH [--dmb-size-mib MiB]")
		if err != nil {
			return err
		}
		if len(args) != 0 || uds == "" {
			return errs.Fail(errs.ExitUsage, "usage: koto vm vsock set VM --uds-path PATH")
		}
		if v.State == "running" || v.State == "paused" {
			return errs.Fail(errs.ExitFailed, "stop vm %s before changing its vsock socket", v.Name)
		}
		if !strings.HasPrefix(uds, "/") || len(uds) > 100 {
			return errs.Fail(errs.ExitUsage, "--uds-path must be absolute and at most 100 bytes")
		}
		v.VsockPath = uds
		if dmb > 0 {
			v.VsockDmbMiB = dmb
		}
		if err := saveOrFail(v); err != nil {
			return err
		}
		util.Outf("%s", uds)
	case "rm":
		if len(rest) != 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm vsock rm VM")
		}
		if v.State == "running" || v.State == "paused" {
			return errs.Fail(errs.ExitFailed, "stop vm %s before removing its vsock device", v.Name)
		}
		v.VsockPath = ""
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
			return errs.Fail(errs.ExitUsage, "usage: koto vm vsock connect VM PORT")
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
