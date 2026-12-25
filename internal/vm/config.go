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

// printJSON prints one JSON object (the swagger shape of a config
// resource), matching what the live Firecracker GET returns.
func printJSON(v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	fmt.Println(string(data))
	return nil
}

// requireDevice is the device-API matrix pre-check: several
// Firecracker endpoints only work when the device was configured
// before boot (balloon, virtio-mem, entropy, serial, MMDS, vsock);
// calling them on a live VM without that device is an opaque FC 400.
// Fail first, naming the missing device and the fix. Stopped VMs are
// fine: the set commands configure the device for next boot.
func requireDevice(v *KotoVM, device, endpoint string, configured bool) error {
	if isLive(v) && !configured {
		return errs.Fail(errs.ExitFailed,
			"vm %s has no %s device configured; %s requires it (Firecracker would return 400) — stop the VM, configure %s in firecracker.yml (or the set command while stopped), then start it",
			v.Name, device, endpoint, device)
	}
	return nil
}

// requireHotplugPorts guards live device hotplug add/delete
// (drives, network interfaces, pmem, device-passthrough): Firecracker
// needs machine-config pcie_hotplug_ports > 0 (and --enable-pci) at
// boot, otherwise the hotplug call is a 400.
func requireHotplugPorts(v *KotoVM, action string) error {
	if isLive(v) && v.PCIeHotplugPorts <= 0 {
		return errs.Fail(errs.ExitFailed,
			"vm %s: %s on a running VM requires machine-config pcie_hotplug_ports > 0 (currently 0; Firecracker would return 400) — stop the VM, set firecracker.machine_config.pcie_hotplug_ports (and firecracker.enable_pci: true) in firecracker.yml, then start it",
			v.Name, action)
	}
	return nil
}

// requireStopped is the pre-boot-only guard: Firecracker rejects
// these PUT/PATCH config calls after InstanceStart with an opaque
// 400. Fail first, in koto, naming the stop-first fix. The change is
// NOT silently recorded for next boot.
func requireStopped(v *KotoVM, what string) error {
	if isLive(v) || v.State == "starting" {
		return errs.Fail(errs.ExitFailed,
			"vm %s is %s: %s is pre-boot only — stop the VM first (koto stop %s), set it, then start it; nothing was changed",
			v.Name, v.State, what, v.Name)
	}
	return nil
}

// requireLiveState is the action state guard (pause only running,
// resume only paused, ...): wrong state is a clear koto error
// before any Firecracker call.
func requireLiveState(v *KotoVM, action string, states ...string) error {
	for _, st := range states {
		if v.State == st {
			return nil
		}
	}
	return errs.Fail(errs.ExitFailed, "vm %s is %s: %s requires %s", v.Name, v.State, action, strings.Join(states, " or "))
}

// ReconcileLiveState asks Firecracker (GET /) for the true state of
// a live VM and returns the koto state it maps to, plus the
// effective config (GET /vm/config). ps/inspect wiring lives in
// lifecycle.go; this is the shared live check it (and instance-info
// / config full) uses so a stale record never outranks Firecracker.
func ReconcileLiveState(v *KotoVM) (string, *fc.FullVmConfiguration, error) {
	client := fc.NewClient(APIPath(v.Name))
	info, err := client.GetInstanceInfo()
	if err != nil {
		return "", nil, err
	}
	cfg, err := client.GetVmConfig()
	if err != nil {
		return "", nil, err
	}
	switch info.State {
	case "Running":
		return "running", cfg, nil
	case "Paused":
		return "paused", cfg, nil
	case "Not started":
		return "starting", cfg, nil
	}
	return strings.ToLower(info.State), cfg, nil
}

// rlJSON renders a rate limiter compactly for ls lines ("null" when unset).
func rlJSON(rl *fc.RateLimiter) string {
	if rl == nil {
		return "null"
	}
	data, _ := json.Marshal(rl)
	return string(data)
}

// parseBurst parses a one_time_burst size; "0" clears the burst.
func parseBurst(s string) (int64, error) {
	if s == "0" {
		return 0, nil
	}
	return util.ParseSize(s)
}

func balloonShape(v *KotoVM) map[string]any {
	b := BalloonConfig{}
	if v.Balloon != nil {
		b = *v.Balloon
	}
	return map[string]any{
		"amount_mib": b.TargetMiB, "deflate_on_oom": b.DeflateOnOOM,
		"stats_polling_interval_s": b.StatsPollingIntervalS,
		"free_page_reporting":      b.FreePageReporting,
		"free_page_hinting":        b.FreePageHinting,
	}
}

func fcBalloon(v *KotoVM) fc.Balloon {
	b := BalloonConfig{}
	if v.Balloon != nil {
		b = *v.Balloon
	}
	return fc.Balloon{
		AmountMiB: b.TargetMiB, DeflateOnOOM: b.DeflateOnOOM,
		StatsPollingIntervalS: b.StatsPollingIntervalS,
		FreePageReporting:     b.FreePageReporting,
		FreePageHinting:       b.FreePageHinting,
	}
}

func enclaveShape(v *KotoVM) map[string]any {
	var cfg fc.EnclaveConfig
	if v.Enclave != nil && v.Enclave.Config != nil {
		if raw, err := json.Marshal(v.Enclave.Config); err == nil {
			_ = json.Unmarshal(raw, &cfg)
		}
	}
	cpuIDs := cfg.CPUIDs
	if cpuIDs == nil {
		cpuIDs = []int{}
	}
	numa := cfg.NumaNodes
	if numa == nil {
		numa = []fc.EnclaveNumaNode{}
	}
	return map[string]any{
		"cpu_ids": cpuIDs, "debug_mode": cfg.DebugMode, "direct_mode": cfg.DirectMode,
		"cpu_overcommit": cfg.CPUOvercommit, "cpu_accounting": cfg.CPUAccounting,
		"hotplug_mode": cfg.HotplugMode, "numa_nodes": numa,
	}
}

func cpuConfigShape(v *KotoVM) map[string]any {
	var cfg fc.CpuConfig
	if v.CustomCPUConfig != nil {
		cfg = *v.CustomCPUConfig
	}
	orEmpty := func(s []string) []string {
		if s == nil {
			return []string{}
		}
		return s
	}
	cpuid := cfg.CpuidModifiers
	if cpuid == nil {
		cpuid = []fc.CpuidLeafModifier{}
	}
	msr := cfg.MsrModifiers
	if msr == nil {
		msr = []fc.MsrModifier{}
	}
	reg := cfg.RegModifiers
	if reg == nil {
		reg = []fc.ArmRegisterModifier{}
	}
	vcpu := cfg.VcpuFeatures
	if vcpu == nil {
		vcpu = []fc.VcpuFeatures{}
	}
	return map[string]any{
		"kvm_capabilities": orEmpty(cfg.KvmCapabilities),
		"cpuid_modifiers":  cpuid, "msr_modifiers": msr,
		"reg_modifiers": reg, "vcpu_features": vcpu,
	}
}

func loggerShape(v *KotoVM) map[string]any {
	l := LoggerOf(v)
	return map[string]any{
		"log_path": l.LogPath, "level": l.Level, "show_level": l.ShowLevel,
		"show_log_origin": l.ShowLogOrigin, "module": l.Module,
	}
}

func fcLogger(v *KotoVM) fc.Logger {
	l := LoggerOf(v)
	return fc.Logger{
		LogPath: l.LogPath, Level: l.Level, ShowLevel: l.ShowLevel,
		ShowLogOrigin: l.ShowLogOrigin, Module: l.Module,
	}
}

func metricsShape(v *KotoVM) map[string]any {
	m := MetricsOf(v)
	props := m.Properties
	if props == nil {
		props = map[string]string{}
	}
	return map[string]any{
		"metrics_path": m.MetricsPath, "emit_id": m.EmitID, "properties": props,
	}
}

func fcMetrics(v *KotoVM) fc.Metrics {
	m := MetricsOf(v)
	return fc.Metrics{MetricsPath: m.MetricsPath, EmitID: m.EmitID, Properties: m.Properties}
}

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
		live, cfg, err := ReconcileLiveState(v)
		if err != nil {
			return errs.Fail(errs.ExitFailed, "vm %s recorded %s but Firecracker API does not answer (%v); state may be stale (koto ps -a)", v.Name, v.State, err)
		}
		fcState := map[string]string{"running": "Running", "paused": "Paused", "starting": "Not started"}[live]
		return cli.InspectObjects([]any{map[string]any{
			"id": v.Name, "state": fcState, "live_state": live, "recorded_state": v.State,
			"vmm_version": fc.TargetVersion, "app_name": "koto",
			"effective_config": cfg,
		}}, "")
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
	if fs.Seen("cpus") {
		if cpus < 1 || cpus > 64 {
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
	if !fs.Seen("cpus") && memory == "" {
		return errs.Fail(errs.ExitUsage, "at least one of --cpus or --memory is required")
	}
	if err := ValidateRecordForBoot(v); err != nil {
		return err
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
		// No swagger GET for this resource (PUT-only in 1.19.0):
		// print the stored shape, live or stopped.
		return printJSON(map[string]any{
			"kernel_image_path": KernelPathFor(v),
			"boot_args":         v.BootArgs,
			"initrd_path":       v.Initrd,
		})
	case "set":
		if err := requireStopped(v, "boot-source (PUT /boot-source)"); err != nil {
			return err
		}
		var kernel, argsText, initrd string
		fs := cli.NewFlags()
		fs.Str("kernel", &kernel)
		fs.Str("args", &argsText)
		fs.Str("initrd", &initrd)
		args, err := fs.Parse(rest[2:], cli.UsageVmBootSourceSet)
		if err != nil {
			return err
		}
		if len(args) != 0 || !fs.Seen("kernel,args,initrd") {
			return errs.Fail(errs.ExitUsage, cli.UsageVmBootSourceSet)
		}
		if fs.Seen("kernel") && kernel == "" {
			return errs.Fail(errs.ExitUsage, "--kernel must not be empty")
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		if fs.Seen("kernel") {
			v.Kernel = kernel
		}
		if fs.Seen("args") {
			v.BootArgs = argsText
		}
		if fs.Seen("initrd") {
			v.Initrd = initrd
		}
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return client.PutBootSource(fc.BootSource{
				KernelImagePath: KernelPathFor(v),
				BootArgs:        v.BootArgs,
				InitrdPath:      v.Initrd,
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
		if err := requireStopped(v, "machine-config (PATCH /machine-config)"); err != nil {
			return err
		}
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
		if fs.Seen("vcpus") && cpus < 1 {
			return errs.Fail(errs.ExitUsage, "invalid --vcpus %d (1..64)", cpus)
		}
		if fs.Seen("mem-size-mib") && memMiB < 1 {
			return errs.Fail(errs.ExitUsage, "invalid --mem-size-mib %d (minimum 16)", memMiB)
		}
		if fs.Seen("pcie-hotplug-ports") && pciePorts < 0 {
			return errs.Fail(errs.ExitUsage, "invalid --pcie-hotplug-ports %d (0..31)", pciePorts)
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
		clearMemBackend := fs.Seen("mem-backend") &&
			(memBackend == "" || strings.EqualFold(memBackend, "none"))
		if memBackend != "" && !clearMemBackend {
			typ, path, ok := strings.Cut(memBackend, ":")
			if typ == "File" {
				return errs.Fail(errs.ExitUsage, "invalid --mem-backend %q: machine-config accepts SharedMemfd:/path only (File is a snapshot-load backend)", memBackend)
			}
			if !ok || typ != "SharedMemfd" || path == "" {
				return errs.Fail(errs.ExitUsage, "invalid --mem-backend %q (want SharedMemfd:/path, or --mem-backend= to unset)", memBackend)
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
		if fs.Seen("smt") {
			v.SMT = smt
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
		if fs.Seen("track-dirty-pages") {
			v.TrackDirtyPages = trackDirty
			patch.TrackDirtyPages = &trackDirty
		}
		if pciePorts >= 0 {
			v.PCIeHotplugPorts = pciePorts
			patch.PCIeHotplugPorts = &pciePorts
		}
		if clearMemBackend {
			v.MemBackendType, v.MemBackendPath = "", ""
		} else if memBackend != "" {
			v.MemBackendType, v.MemBackendPath = memBackendType, memBackendPath
			patch.MemBackend = &fc.MemBackend{BackendType: memBackendType, BackendPath: memBackendPath}
		}
		if err := ValidateRecordForBoot(v); err != nil {
			return err
		}
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			if clearMemBackend {
				// Clearing needs an explicit null; the typed patch
				// omits a nil mem_backend.
				raw, _ := json.Marshal(patch)
				body := map[string]any{}
				_ = json.Unmarshal(raw, &body)
				body["mem_backend"] = nil
				return client.Do("PATCH", "/machine-config", body)
			}
			return client.PatchMachineConfig(patch)
		}); err != nil {
			return err
		}
		util.Outf("%s", v.Name)
		return nil
	case "patch":
		if err := requireStopped(v, "machine-config (PATCH /machine-config)"); err != nil {
			return err
		}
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
		var rawBody map[string]json.RawMessage
		_ = json.Unmarshal(data, &rawBody)
		_, clearMemBackend := rawBody["mem_backend"]
		clearMemBackend = clearMemBackend && body.MemBackend == nil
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
		} else if clearMemBackend {
			v.MemBackendType, v.MemBackendPath = "", ""
		}
		// Explicit zero/negative in the patch file is a value, not
		// "unset": reject it here, since the effective validator
		// treats a stored 0 as the create default.
		if body.VcpuCount != nil && *body.VcpuCount < 1 {
			return errs.Fail(errs.ExitUsage, "invalid vcpu_count %d (1..64)", *body.VcpuCount)
		}
		if body.MemSizeMiB != nil && *body.MemSizeMiB < 16 {
			return errs.Fail(errs.ExitUsage, "invalid mem_size_mib %d (min 16)", *body.MemSizeMiB)
		}
		if err := ValidateRecordForBoot(v); err != nil {
			return err
		}
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			if clearMemBackend {
				raw, _ := json.Marshal(body)
				m := map[string]any{}
				_ = json.Unmarshal(raw, &m)
				m["mem_backend"] = nil
				return client.Do("PATCH", "/machine-config", m)
			}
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
		// No swagger GET for this resource (PUT-only in 1.19.0):
		// print the stored shape, live or stopped.
		return printJSON(cpuConfigShape(v))
	case "set":
		if err := requireStopped(v, "cpu-config (PUT /cpu-config)"); err != nil {
			return err
		}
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
		if err := requireDevice(v, "balloon", "balloon hinting", v.Balloon != nil); err != nil {
			return err
		}
		if rest[1] != "status" {
			if err := requireLiveState(v, "balloon hinting "+rest[1], "running"); err != nil {
				return err
			}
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
		if err := requireDevice(v, "balloon", "PUT /balloon (free_page_reporting)", v.Balloon != nil); err != nil {
			return err
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		if v.Balloon == nil {
			v.Balloon = &BalloonConfig{DeflateOnOOM: true}
		}
		if isLive(v) || v.State == "starting" {
			return errs.Fail(errs.ExitFailed, "vm %s is %s: free_page_reporting is pre-boot only (PUT /balloon fails after startup) — stop the VM, set it, then start it", v.Name, v.State)
		}
		v.Balloon.FreePageReporting = rest[1] == "enable"
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return fc.NewClient(APIPath(v.Name)).PutBalloon(fcBalloon(v))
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
	if verb == "show" || verb == "resize" || verb == "set" || verb == "statistics" || verb == "stats" {
		if err := requireDevice(v, "balloon", "/balloon", v.Balloon != nil); err != nil {
			return err
		}
	}
	if verb == "show" {
		if v.State == "running" || v.State == "paused" {
			data, err := client.GetBalloon()
			if err != nil {
				return err
			}
			fmt.Print(string(data))
			return nil
		}
		return printJSON(balloonShape(v))
	}
	switch verb {
	case "resize":
		var target int
		fs := cli.NewFlags()
		fs.Int("target", &target)
		fs.Int("amount-mib", &target)
		args, err := fs.Parse(rest[2:], cli.UsageVmBalloonResize)
		if err != nil {
			return err
		}
		if len(args) == 1 && !fs.Seen("target,amount-mib") {
			n, err := strconv.Atoi(args[0])
			if err != nil {
				return errs.Fail(errs.ExitUsage, cli.UsageVmBalloonResize)
			}
			target = n
		} else if len(args) != 0 || !fs.Seen("target,amount-mib") {
			return errs.Fail(errs.ExitUsage, cli.UsageVmBalloonResize)
		}
		if target < 0 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmBalloonResize)
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		if v.Balloon == nil {
			v.Balloon = &BalloonConfig{DeflateOnOOM: true}
		}
		v.Balloon.TargetMiB = target
		if err := ValidateRecordForBoot(v); err != nil {
			return err
		}
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return client.PatchBalloon(fc.BalloonUpdate{AmountMiB: target})
		}); err != nil {
			return err
		}
		util.Outf("%s", v.Name)
		return nil
	case "set":
		var target, statsPolling int
		var deflateOnOOM, reporting, hinting bool
		fs := cli.NewFlags()
		fs.Int("target", &target)
		fs.Int("amount-mib", &target)
		fs.Bool("deflate-on-oom", &deflateOnOOM)
		fs.Int("stats-polling,stats-polling-interval-s,interval", &statsPolling)
		fs.Bool("free-page-reporting", &reporting)
		fs.Bool("free-page-hinting", &hinting)
		args, err := fs.Parse(rest[2:], cli.UsageVmBalloonSet)
		if err != nil {
			return err
		}
		if len(args) != 0 || target < 0 || statsPolling < 0 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmBalloonSet8471)
		}
		if (isLive(v) || v.State == "starting") && (fs.Seen("deflate-on-oom") || fs.Seen("free-page-reporting") || fs.Seen("free-page-hinting")) {
			return errs.Fail(errs.ExitFailed, "vm %s is %s: balloon deflate_on_oom/free_page_reporting/free_page_hinting are pre-boot only (PUT /balloon fails after startup) — stop the VM, set them, then start it; live changes: --target and --stats-polling only", v.Name, v.State)
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		// Merge onto the stored config: flags not given keep their
		// stored value, so the full config below is what boot and a
		// live PUT both apply.
		if v.Balloon == nil {
			v.Balloon = &BalloonConfig{DeflateOnOOM: true}
		}
		if fs.Seen("target,amount-mib") {
			v.Balloon.TargetMiB = target
		}
		if fs.Seen("deflate-on-oom") {
			v.Balloon.DeflateOnOOM = deflateOnOOM
		}
		if fs.Seen("stats-polling,stats-polling-interval-s,interval") {
			v.Balloon.StatsPollingIntervalS = statsPolling
		}
		if fs.Seen("free-page-reporting") {
			v.Balloon.FreePageReporting = reporting
		}
		if fs.Seen("free-page-hinting") {
			v.Balloon.FreePageHinting = hinting
		}
		if err := ValidateRecordForBoot(v); err != nil {
			return err
		}
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			// Live: PUT /balloon fails after startup. PATCH is
			// the post-start route: amount, then stats interval.
			if fs.Seen("target,amount-mib") {
				if err := client.PatchBalloon(fc.BalloonUpdate{AmountMiB: v.Balloon.TargetMiB}); err != nil {
					return err
				}
			}
			if fs.Seen("stats-polling,stats-polling-interval-s,interval") {
				return client.PatchBalloonStats(fc.BalloonStatsUpdate{StatsPollingIntervalS: v.Balloon.StatsPollingIntervalS})
			}
			return nil
		}); err != nil {
			return err
		}
		util.Outf("%s", v.Name)
		return nil
	case "statistics", "stats":
		var interval int
		fs := cli.NewFlags()
		fs.Int("interval,stats-polling-interval-s", &interval)
		args, err := fs.Parse(rest[2:], cli.UsageVmBalloonStatistics)
		if err != nil {
			return err
		}
		if len(args) != 0 || interval < 0 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmBalloonStatistics)
		}
		if fs.Seen("interval,stats-polling-interval-s") {
			orig, err := cloneVM(v)
			if err != nil {
				return err
			}
			if v.Balloon == nil {
				v.Balloon = &BalloonConfig{DeflateOnOOM: true}
			}
			v.Balloon.StatsPollingIntervalS = interval
			if err := ValidateRecordForBoot(v); err != nil {
				return err
			}
			if err := recordBeforeAPI(v, orig, isLive(v), func() error {
				return client.PatchBalloonStats(fc.BalloonStatsUpdate{StatsPollingIntervalS: interval})
			}); err != nil {
				return err
			}
			if !isLive(v) {
				util.Outf("%s", v.Name)
				return nil
			}
		}
		if !isLive(v) {
			return errs.Fail(errs.ExitFailed, "vm %s is %s, not running: balloon statistics are post-start only (GET /balloon/statistics)", v.Name, v.State)
		}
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
		// No swagger GET for this resource (PUT-only in 1.19.0):
		// print the stored shape, live or stopped.
		var rl *fc.RateLimiter
		if v.Entropy != nil && v.Entropy.Enabled {
			rl = v.Entropy.RateLimiter
		}
		return printJSON(map[string]any{"rate_limiter": rl})
	case "set":
		var disable bool
		var bwStr, bwBurstStr, opsStr, opsBurstStr string
		var bwRefill, opsRefill int
		fs := cli.NewFlags()
		fs.Bool("disable", &disable)
		fs.Str("bw-bytes,bw-size,bw", &bwStr)
		fs.Str("bw-burst,one-time-burst,burst", &bwBurstStr)
		fs.Int("bw-refill,refill", &bwRefill)
		fs.Str("ops-per-sec,ops-size,ops", &opsStr)
		fs.Str("ops-burst", &opsBurstStr)
		fs.Int("ops-refill", &opsRefill)
		args, err := fs.Parse(rest[2:], cli.UsageVmEntropySet)
		if err != nil {
			return err
		}
		if len(args) != 0 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmEntropySet)
		}
		if !disable {
			if err := requireDevice(v, "entropy", "PUT /entropy", v.Entropy != nil && v.Entropy.Enabled); err != nil {
				return err
			}
		}
		if disable {
			if err := requireStopped(v, "entropy disable (device removal)"); err != nil {
				return err
			}
			orig, err := cloneVM(v)
			if err != nil {
				return err
			}
			v.Entropy = &EntropyConfig{Enabled: false}
			return recordBeforeAPI(v, orig, false, nil)
		}
		// Merge onto the stored limiter: a lone --bw-refill/--bw-burst
		// updates the stored bucket instead of being dropped.
		var rl *fc.RateLimiter
		if v.Entropy != nil && v.Entropy.RateLimiter != nil {
			raw, _ := json.Marshal(v.Entropy.RateLimiter)
			rl = &fc.RateLimiter{}
			_ = json.Unmarshal(raw, rl)
		}
		bucket := func(dst **fc.TokenBucket, sizeStr, burstStr string, refill int, sizeSeen, burstSeen, refillSeen bool, sizeFlag string) error {
			if !sizeSeen && !burstSeen && !refillSeen {
				return nil
			}
			if *dst == nil {
				if !sizeSeen {
					return errs.Fail(errs.ExitUsage, "--%s is required to define this bucket (burst/refill alone do not)", sizeFlag)
				}
				*dst = &fc.TokenBucket{RefillTime: 1000}
			}
			if sizeSeen {
				sz, err := util.ParseSize(sizeStr)
				if err != nil || sz < 1 {
					return errs.Fail(errs.ExitUsage, "invalid --%s %q", sizeFlag, sizeStr)
				}
				(*dst).Size = sz
			}
			if burstSeen {
				burst, err := parseBurst(burstStr)
				if err != nil || burst < 0 {
					return errs.Fail(errs.ExitUsage, "invalid burst %q", burstStr)
				}
				(*dst).OneTimeBurst = burst
			}
			if refillSeen {
				if refill < 1 {
					return errs.Fail(errs.ExitUsage, "invalid refill %d (want positive milliseconds)", refill)
				}
				(*dst).RefillTime = int64(refill)
			}
			return nil
		}
		anyBucket := fs.Seen("bw-bytes,bw-size,bw,bw-burst,one-time-burst,burst,bw-refill,refill,ops-per-sec,ops-size,ops,ops-burst,ops-refill")
		if anyBucket && rl == nil {
			rl = &fc.RateLimiter{}
		}
		if rl != nil {
			if err := bucket(&rl.Bandwidth, bwStr, bwBurstStr, bwRefill,
				fs.Seen("bw-bytes,bw-size,bw"), fs.Seen("bw-burst,one-time-burst,burst"),
				fs.Seen("bw-refill,refill"), "bw-bytes"); err != nil {
				return err
			}
			// Ops size is a plain count, not a byte size.
			if fs.Seen("ops-per-sec,ops-size,ops") {
				ops, err := strconv.ParseInt(opsStr, 10, 64)
				if err != nil || ops < 1 {
					return errs.Fail(errs.ExitUsage, "invalid --ops-per-sec %q", opsStr)
				}
				if rl.Ops == nil {
					rl.Ops = &fc.TokenBucket{RefillTime: 1000}
				}
				rl.Ops.Size = ops
			}
			if err := bucket(&rl.Ops, "", opsBurstStr, opsRefill,
				false, fs.Seen("ops-burst"), fs.Seen("ops-refill"), "ops-per-sec"); err != nil {
				return err
			}
			if rl.Bandwidth == nil && rl.Ops == nil {
				rl = nil
			}
		}
		if err := requireStopped(v, "entropy (PUT /entropy)"); err != nil {
			return err
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		v.Entropy = &EntropyConfig{Enabled: true, RateLimiter: rl}
		if err := ValidateRecordForBoot(v); err != nil {
			return err
		}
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
		outPath := ConsolePath(v.Name)
		var bucket *fc.TokenBucket
		if v.Serial != nil {
			if v.Serial.OutPath != "" {
				outPath = v.Serial.OutPath
			}
			if v.Serial.RateLimiter != nil {
				bucket = v.Serial.RateLimiter.Bandwidth
			}
		}
		if bucket == nil {
			// Effective bound: supervisor applies this default at
			// boot (and console.log rotates at 16MiB by default).
			bucket = fc.DefaultSerialRateLimiter()
		}
		return printJSON(map[string]any{
			"serial_out_path": outPath,
			"rate_limiter":    bucket,
		})
	case "set":
		if err := requireStopped(v, "serial (PUT /serial)"); err != nil {
			return err
		}
		if err := requireDevice(v, "serial", "PUT /serial", v.Serial != nil); err != nil {
			return err
		}
		var outPath, bwStr, bwBurstStr string
		var bwRefill, opsSize, opsRefill int
		var opsBurstStr string
		fs := cli.NewFlags()
		fs.Str("out-path", &outPath)
		fs.Str("bw-bytes,bw-size,bw", &bwStr)
		fs.Str("bw-burst,one-time-burst,burst", &bwBurstStr)
		fs.Int("bw-refill,refill", &bwRefill)
		// Registered only so they can be rejected clearly: the serial
		// rate_limiter is a single TokenBucket, there is no ops bucket.
		fs.Int("ops-size,ops-per-sec,ops", &opsSize)
		fs.Int("ops-refill", &opsRefill)
		fs.Str("ops-burst", &opsBurstStr)
		args, err := fs.Parse(rest[2:], cli.UsageVmSerialSet)
		if err != nil {
			return err
		}
		if len(args) != 0 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmSerialSet)
		}
		if fs.Seen("ops-size,ops-per-sec,ops,ops-refill,ops-burst") {
			return errs.Fail(errs.ExitUsage, "serial rate_limiter is a single token bucket; --ops-* flags have no serial equivalent (use --bw-bytes/--bw-burst/--bw-refill)")
		}
		// Merge onto the stored config.
		serial := SerialConfig{}
		if v.Serial != nil {
			serial = *v.Serial
		}
		if fs.Seen("out-path") {
			serial.OutPath = outPath
		}
		var bucket *fc.TokenBucket
		if serial.RateLimiter != nil && serial.RateLimiter.Bandwidth != nil {
			b := *serial.RateLimiter.Bandwidth
			bucket = &b
		}
		if fs.Seen("bw-bytes,bw-size,bw,bw-burst,one-time-burst,burst,bw-refill,refill") {
			if bucket == nil {
				if !fs.Seen("bw-bytes,bw-size,bw") {
					return errs.Fail(errs.ExitUsage, "--bw-bytes is required to define the serial bucket (burst/refill alone do not)")
				}
				bucket = &fc.TokenBucket{RefillTime: 1000}
			}
			if fs.Seen("bw-bytes,bw-size,bw") {
				sz, err := util.ParseSize(bwStr)
				if err != nil || sz < 1 {
					return errs.Fail(errs.ExitUsage, "invalid --bw-bytes %q", bwStr)
				}
				bucket.Size = sz
			}
			if fs.Seen("bw-burst,one-time-burst,burst") {
				burst, err := parseBurst(bwBurstStr)
				if err != nil || burst < 0 {
					return errs.Fail(errs.ExitUsage, "invalid --bw-burst %q", bwBurstStr)
				}
				bucket.OneTimeBurst = burst
			}
			if fs.Seen("bw-refill,refill") {
				if bwRefill < 1 {
					return errs.Fail(errs.ExitUsage, "invalid --bw-refill %d (want positive milliseconds)", bwRefill)
				}
				bucket.RefillTime = int64(bwRefill)
			}
		}
		if bucket == nil {
			bucket = fc.DefaultSerialRateLimiter()
		}
		serial.RateLimiter = &fc.RateLimiter{Bandwidth: bucket}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		v.Serial = &serial
		if err := ValidateRecordForBoot(v); err != nil {
			return err
		}
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return fc.NewClient(APIPath(v.Name)).PutSerial(fc.SerialConfig{SerialOutPath: serial.OutPath, RateLimiter: bucket})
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
	if err := requireDevice(v, "memory_hotplug (virtio-mem)", "/hotplug/memory", v.MemoryHotplug != nil); err != nil {
		return err
	}
	switch rest[0] {
	case "show":
		if isLive(v) {
			data, err := client.GetHotplugMemory()
			if err != nil {
				return err
			}
			fmt.Print(string(data))
			return nil
		}
		h := MemoryHotplugConfig{}
		if v.MemoryHotplug != nil {
			h = *v.MemoryHotplug
		}
		return printJSON(map[string]any{
			"total_size_mib": h.TotalSizeMiB, "slot_size_mib": h.SlotSizeMiB,
			"block_size_mib": h.BlockSizeMiB, "plugged_size_mib": 0,
			"requested_size_mib": h.RequestedSizeMiB,
		})
	case "set":
		var size, totalSize, slotSize, blockSize, requested int
		fs := cli.NewFlags()
		fs.Int("size", &size)
		fs.Int("total-size", &totalSize)
		fs.Int("slot-size", &slotSize)
		fs.Int("block-size", &blockSize)
		fs.Int("requested-size", &requested)
		args, err := fs.Parse(rest[2:], cli.UsageVmHotplugMemorySet)
		if err != nil {
			return err
		}
		if len(args) != 0 || requested < 0 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmHotplugMemorySet6Cbc)
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		if v.MemoryHotplug == nil {
			v.MemoryHotplug = &MemoryHotplugConfig{}
		}
		if fs.Seen("total-size") {
			v.MemoryHotplug.TotalSizeMiB = totalSize
		} else if fs.Seen("size") {
			v.MemoryHotplug.TotalSizeMiB = size
		}
		if fs.Seen("slot-size") {
			v.MemoryHotplug.SlotSizeMiB = slotSize
		}
		if fs.Seen("block-size") {
			v.MemoryHotplug.BlockSizeMiB = blockSize
		}
		if fs.Seen("requested-size") {
			v.MemoryHotplug.RequestedSizeMiB = requested
		}
		if v.MemoryHotplug.TotalSizeMiB <= 0 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmHotplugMemorySet6Cbc)
		}
		if err := ValidateRecordForBoot(v); err != nil {
			return err
		}
		if isLive(v) && fs.Seen("total-size,size,slot-size,block-size") {
			return errs.Fail(errs.ExitFailed, "vm %s is %s: memory-hotplug total/slot/block size are pre-boot only (PUT /hotplug/memory) — stop the VM, set them, then start it; live change: --requested-size only (PATCH)", v.Name, v.State)
		}
		h := *v.MemoryHotplug
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			// Live: only the requested-size PATCH (post-start).
			// Stopped: record-only, boot PUTs the config and
			// PATCHes requested after InstanceStart.
			if fs.Seen("requested-size") {
				return client.PatchHotplugMemory(fc.HotplugMemoryUpdate{RequestedSizeMiB: h.RequestedSizeMiB})
			}
			return nil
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
		if len(args) != 0 || !fs.Seen("requested-size,size") || requested < 0 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmHotplugMemoryResize)
		}
		if v.MemoryHotplug == nil {
			return errs.Fail(errs.ExitFailed, "vm %s has no memory_hotplug (virtio-mem) device configured; set it first: koto vm hotplug-memory set %s --total-size MiB", v.Name, v.Name)
		}
		if v.MemoryHotplug.TotalSizeMiB > 0 && requested > v.MemoryHotplug.TotalSizeMiB {
			return errs.Fail(errs.ExitUsage, "requested-size %d exceeds total-size %d", requested, v.MemoryHotplug.TotalSizeMiB)
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		v.MemoryHotplug.RequestedSizeMiB = requested
		if err := ValidateRecordForBoot(v); err != nil {
			return err
		}
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return client.PatchHotplugMemory(fc.HotplugMemoryUpdate{RequestedSizeMiB: requested})
		}); err != nil {
			return err
		}
		util.Outf("%s", v.Name)
		return nil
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
		return printJSON(enclaveShape(v))
	case "set":
		if err := requireStopped(v, "enclave (PUT /enclave)"); err != nil {
			return err
		}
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
			if hotplugMode != "" {
				hotplug, err := strconv.ParseBool(hotplugMode)
				if err != nil {
					return errs.Fail(errs.ExitUsage, "invalid --hotplug-mode %q (want true|false)", hotplugMode)
				}
				cfg.HotplugMode = hotplug
			}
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
			util.Outf("%s\t%s\tread_only=%v\troot_device=%v\trate_limiter=%s",
				p.ID, p.PathOnHost, p.ReadOnly, p.RootDevice, rlJSON(p.RateLimiter))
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
		if err := requireHotplugPorts(v, "pmem add (hotplug)"); err != nil {
			return err
		}
		id = fc.SanitizeID(id)
		for _, existing := range v.Pmem {
			if existing.ID == id {
				return errs.Fail(errs.ExitFailed, "pmem %q already exists on vm %s", id, v.Name)
			}
		}
		p := VMPmemConfig{ID: id, PathOnHost: pathOnHost, ReadOnly: ro, RootDevice: rootDev}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		v.Pmem = append(v.Pmem, p)
		if err := ValidateRecordForBoot(v); err != nil {
			return err
		}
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
			if p.ID == fc.SanitizeID(rest[2]) {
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
		id := fc.SanitizeID(args[0])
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
		if err := requireHotplugPorts(v, "pmem rm (hot-unplug)"); err != nil {
			return err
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
			// Firecracker v1.19 device-passthrough is id+sbdf only.
			util.Outf("%s\tsbdf=%s", d.ID, d.PCIAddress)
		}
		return nil
	case "add":
		// Removed non-swagger flags clear-error by name instead of
		// a generic unknown-flag error: passthrough is id+sbdf only.
		for _, a := range rest[2:] {
			name, _, _ := strings.Cut(a, "=")
			switch name {
			case "--type", "--host-device", "--iommu-group", "--msi-vectors", "--bar-size-mib", "--dmb-size":
				return errs.Fail(errs.ExitUsage, "device-passthrough %s is not a Firecracker v1.19 field (swagger is id+sbdf only); remove %s and pass --id ID --sbdf SBDF", name, name)
			}
		}
		var id, pciAddr string
		fs := cli.NewFlags()
		fs.Str("id", &id)
		fs.Str("pci-address,sbdf", &pciAddr)
		args, err := fs.Parse(rest[2:], cli.UsageVmDevicePassthroughAdd)
		if err != nil {
			return err
		}
		if len(args) != 0 || id == "" || pciAddr == "" {
			return errs.Fail(errs.ExitUsage, cli.UsageVmDevicePassthroughAdd4757)
		}
		if err := requireHotplugPorts(v, "device-passthrough add (hotplug)"); err != nil {
			return err
		}
		id = fc.SanitizeID(id)
		for _, existing := range v.Passthrough {
			if existing.ID == id {
				return errs.Fail(errs.ExitFailed, "device-passthrough %q already exists on vm %s", id, v.Name)
			}
		}
		dev := VMPassthroughConfig{ID: id, PCIAddress: pciAddr}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		v.Passthrough = append(v.Passthrough, dev)
		if err := ValidateRecordForBoot(v); err != nil {
			return err
		}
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
			if d.ID == fc.SanitizeID(rest[2]) {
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
		id := fc.SanitizeID(args[0])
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
		if err := requireHotplugPorts(v, "device-passthrough rm (hot-unplug)"); err != nil {
			return err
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

// LoggerCmd implements koto vm logger show|set VM [flags]. Every
// PUT /logger field is persisted on the record, shown by show, applied
// live when running, and re-applied by the supervisor at boot.
func LoggerCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmLoggerSet30D1)
	}
	verb, vmName, flagArgs := rest[0], rest[1], rest[2:]
	if verb != "show" && verb != "set" {
		// Legacy form: koto vm logger VM --level LEVEL
		verb, vmName, flagArgs = "set", rest[0], rest[1:]
	}
	v, err := Load(vmName)
	if err != nil {
		return err
	}
	if verb == "show" {
		if len(flagArgs) != 0 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmLoggerShow)
		}
		return printJSON(loggerShape(v))
	}
	var level, logPath, module string
	var showLevel, showLogOrigin bool
	fs := cli.NewFlags()
	fs.Str("level", &level)
	fs.Str("log-path", &logPath)
	fs.Bool("show-level", &showLevel)
	fs.Bool("show-log-origin", &showLogOrigin)
	fs.Str("module", &module)
	args, err := fs.Parse(flagArgs, cli.UsageVmLoggerSet)
	if err != nil {
		return err
	}
	if len(args) == 1 && level == "" {
		level = args[0]
		args = nil
	}
	if len(args) != 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmLoggerSet0647)
	}
	if level != "" {
		switch level {
		case "Error", "Warning", "Info", "Debug", "Trace", "Off":
		default:
			return errs.Fail(errs.ExitUsage, "invalid logger level %q (Error, Warning, Info, Debug, Trace or Off)", level)
		}
	}
	if !fs.Seen("level,log-path,show-level,show-log-origin,module") && level == "" {
		return errs.Fail(errs.ExitUsage, cli.UsageVmLoggerSet0647)
	}
	orig, err := cloneVM(v)
	if err != nil {
		return err
	}
	cfg := LoggerOf(v)
	if level != "" {
		cfg.Level = level
	}
	if fs.Seen("log-path") {
		cfg.LogPath = logPath // "" resets to the VM-dir default at use
	}
	if fs.Seen("show-level") {
		cfg.ShowLevel = showLevel
	}
	if fs.Seen("show-log-origin") {
		cfg.ShowLogOrigin = showLogOrigin
	}
	if fs.Seen("module") {
		cfg.Module = module
	}
	v.Logger = &cfg
	if err := recordBeforeAPI(v, orig, isLive(v), func() error {
		return fc.NewClient(APIPath(v.Name)).PutLogger(fcLogger(v))
	}); err != nil {
		return err
	}
	util.Outf("%s", v.Name)
	return nil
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
			m := MMDSConfig{}
			if v.MMDS != nil {
				m = *v.MMDS
			}
			ifaces := m.Interfaces
			if ifaces == nil {
				ifaces = []string{}
			}
			return printJSON(map[string]any{
				"version": m.Version, "ipv4_address": m.IPv4Address,
				"network_interfaces": ifaces, "imds_compat": m.ImdsCompat,
				"disable_host_get": m.DisableHostGet, "enabled": m.Enabled,
			})
		case "set":
			if err := requireStopped(v, "mmds config (PUT /mmds/config)"); err != nil {
				return err
			}
			if err := requireDevice(v, "mmds", "PUT /mmds/config", v.MMDS != nil && v.MMDS.Enabled); err != nil {
				return err
			}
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
			if fs.Seen("imds-compat") {
				v.MMDS.ImdsCompat = imdsCompat
			}
			if fs.Seen("disable-host-get") {
				v.MMDS.DisableHostGet = disableHostGet
			}
			if len(ifaces) > 0 {
				v.MMDS.Interfaces = ifaces
			} else if len(v.MMDS.Interfaces) == 0 && v.Network != "none" {
				v.MMDS.Interfaces = []string{"eth0"}
			}
			if err := ValidateRecordForBoot(v); err != nil {
				return err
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
		if err := requireStopped(v, "mmds version (PUT /mmds/config)"); err != nil {
			return err
		}
		if err := requireDevice(v, "mmds", "PUT /mmds/config", v.MMDS != nil && v.MMDS.Enabled); err != nil {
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
		if err := ValidateRecordForBoot(v); err != nil {
			return err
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
		if err := requireStopped(v, "mmds enable (PUT /mmds/config)"); err != nil {
			return err
		}
		if err := requireDevice(v, "mmds", "PUT /mmds/config", v.MMDS != nil && v.MMDS.Enabled); err != nil {
			return err
		}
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
		if err := ValidateRecordForBoot(v); err != nil {
			return err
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
		if err := requireDevice(v, "mmds", "PUT /mmds", v.MMDS != nil && v.MMDS.Enabled); err != nil {
			return err
		}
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
		if err := requireLiveState(v, "mmds "+verb, "running", "paused"); err != nil {
			return err
		}
		if err := requireDevice(v, "mmds", "/mmds", v.MMDS != nil && v.MMDS.Enabled); err != nil {
			return err
		}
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
		if _, isObj := payload.(map[string]any); !isObj {
			return errs.Fail(errs.ExitUsage, "invalid mmds json: data must be a JSON object")
		}
		if verb == "patch" {
			return client.PatchMMDS(payload)
		}
		return client.PutMMDS(payload)
	case "show", "inspect", "get":
		if v.MMDS != nil && v.MMDS.DisableHostGet {
			return errs.Fail(errs.ExitFailed, "vm %s: MMDS host GET is disabled (disable_host_get=true); the guest can still read MMDS, the host cannot — stop the VM and set --disable-host-get=false (koto vm mmds config set %s --disable-host-get=false), then start it", v.Name, v.Name)
		}
		if err := requireLiveState(v, "mmds show", "running", "paused"); err != nil {
			return err
		}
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
	case "FlushMetrics":
		if err := requireLiveState(v, "action FlushMetrics", "running", "paused"); err != nil {
			return err
		}
	case "SendCtrlAltDel":
		if err := requireLiveState(v, "action SendCtrlAltDel", "running"); err != nil {
			return err
		}
	case "InstanceStart":
		// Only the supervisor starts a VM (it owns config + state);
		// a bare InstanceStart here would desync the record.
		return errs.Fail(errs.ExitFailed, "vm %s is %s: InstanceStart is supervisor-owned; start it with koto start %s", v.Name, v.State, v.Name)
	default:
		return errs.Fail(errs.ExitUsage, "invalid action %q", rest[1])
	}
	return fc.NewClient(APIPath(v.Name)).PutAction(rest[1])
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
		// GET /vm/config: the live effective FullVmConfiguration
		// from Firecracker (not the stored record; next-boot record
		// changes are not in here until restart).
		if v.State != "running" && v.State != "paused" {
			return errs.Fail(errs.ExitFailed, "vm %s is %s; full config needs a running VM (use vm config show for the stored record)", v.Name, v.State)
		}
		live, cfg, err := ReconcileLiveState(v)
		if err != nil {
			return errs.Fail(errs.ExitFailed, "vm %s recorded %s but Firecracker API does not answer (%v); state may be stale (koto ps -a)", v.Name, v.State, err)
		}
		return printJSON(map[string]any{
			"recorded_state": v.State, "live_state": live,
			"effective_config": cfg,
		})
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
		// Unset sizing in the file keeps the stored sizing instead
		// of wiping it to the create defaults at next boot.
		if next.CPUs == 0 {
			next.CPUs = v.CPUs
		}
		if next.MemoryMiB == 0 {
			next.MemoryMiB = v.MemoryMiB
		}
		if err := ValidateRecordForBoot(next); err != nil {
			return err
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

// NetworkInterfaceCmd implements koto vm network-interface ls|add|set|rm|mac|rate-limit (Firecracker v1.19.0).
func NetworkInterfaceCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmNetworkInterfaceD0F8)
	}
	verb := rest[0]
	if verb == "mac" && !(len(rest) == 5 && rest[1] == "set") {
		return errs.Fail(errs.ExitUsage, cli.UsageVmNetworkInterfaceMacSet)
	}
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
		v.MAC = rest[4]
		if err := ValidateRecordForBoot(v); err != nil {
			return err
		}
		if err := saveOrFail(v); err != nil {
			return err
		}
		if isLive(v) || v.State == "starting" {
			util.Outf("%s %s (next boot only: vm %s is %s, stop/start to apply)", rest[3], v.MAC, v.Name, v.State)
		} else {
			util.Outf("%s %s", rest[3], v.MAC)
		}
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
		util.Outf("eth0 %s %s host_dev_name=%s guest_mac=%s mtu=%d dmb_size_mib=%d rx_rate_limiter=%s tx_rate_limiter=%s",
			v.MAC, v.IP, v.TapName(), v.MAC, v.Eth0MTU, v.Eth0DmbSizeMiB,
			rlJSON(v.RxRateLimiter), rlJSON(v.TxRateLimiter))
		for _, e := range v.ExtraInterfaces {
			util.Outf("%s %s %s host_dev_name=%s guest_mac=%s ip=%s mtu=%d dmb_size_mib=%d rx_rate_limiter=%s tx_rate_limiter=%s",
				e.ID, e.MAC, e.HostDev, e.HostDev, e.MAC, e.IP, e.MTU, e.DmbSizeMiB,
				rlJSON(e.RxRateLimiter), rlJSON(e.TxRateLimiter))
		}
	case "set":
		// koto vm network-interface set VM IFACE-ID [--mtu N]
		//   [--dmb-size-mib N] [--mac MAC] [--host-dev TAP]
		// eth0 mtu/dmb persist on the record and apply at boot;
		// extra interfaces likewise (live: full PUT).
		if len(rest) < 3 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmNetworkInterfaceSet)
		}
		ifaceID := rest[2]
		var hostDev, mac string
		var mtu, dmb int
		fs := cli.NewFlags()
		fs.Str("host-dev", &hostDev)
		fs.Str("mac", &mac)
		fs.Int("mtu", &mtu)
		fs.Int("dmb-size-mib,dmb-size", &dmb)
		rlFlags := registerNetRateLimitFlags(fs)
		args, err := fs.Parse(rest[3:], cli.UsageVmNetworkInterfaceSet)
		if err != nil {
			return err
		}
		if len(args) != 0 || mtu < 0 || dmb < 0 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmNetworkInterfaceSet)
		}
		if mtu != 0 && (mtu < 68 || mtu > 65535) {
			return errs.Fail(errs.ExitUsage, "invalid --mtu %d (68..65535)", mtu)
		}
		if mac != "" {
			if _, err := net.ParseMAC(mac); err != nil {
				return errs.Fail(errs.ExitUsage, "invalid --mac %q", mac)
			}
		}
		var rx, tx *fc.RateLimiter
		if rlFlags.seen() {
			if rx, tx, err = rlFlags.build(); err != nil {
				return err
			}
		}
		if isLive(v) && (fs.Seen("mtu,dmb-size-mib,dmb-size,host-dev") || mac != "") {
			return errs.Fail(errs.ExitFailed, "vm %s is %s: network-interface mtu/dmb/mac/host-dev are pre-boot only — stop the VM first (koto stop %s), set them, then start it; live change: rate-limit only (PATCH); nothing was changed", v.Name, v.State, v.Name)
		}
		ifaceID = fc.SanitizeID(ifaceID)
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		var put fc.NetworkInterface
		if ifaceID == "eth0" {
			if fs.Seen("mtu") {
				v.Eth0MTU = mtu
			}
			if fs.Seen("dmb-size-mib,dmb-size") {
				v.Eth0DmbSizeMiB = dmb
			}
			if mac != "" {
				v.MAC = mac
			}
			if rx != nil {
				v.RxRateLimiter = rx
			}
			if tx != nil {
				v.TxRateLimiter = tx
			}
			put = fc.NetworkInterface{
				IfaceID: "eth0", HostDevName: v.TapName(), GuestMAC: v.MAC,
				MTU: v.Eth0MTU, DmbSizeMiB: v.Eth0DmbSizeMiB,
				RxRateLimiter: v.RxRateLimiter, TxRateLimiter: v.TxRateLimiter,
			}
		} else {
			idx := -1
			for i, e := range v.ExtraInterfaces {
				if e.ID == ifaceID {
					idx = i
					break
				}
			}
			if idx < 0 {
				return errs.NotFound("network interface", ifaceID)
			}
			e := &v.ExtraInterfaces[idx]
			if fs.Seen("mtu") {
				e.MTU = mtu
			}
			if fs.Seen("dmb-size-mib,dmb-size") {
				e.DmbSizeMiB = dmb
			}
			if mac != "" {
				e.MAC = mac
			}
			if hostDev != "" {
				e.HostDev = hostDev
			}
			if rx != nil {
				e.RxRateLimiter = rx
			}
			if tx != nil {
				e.TxRateLimiter = tx
			}
			put = fc.NetworkInterface{
				IfaceID: e.ID, HostDevName: e.HostDev, GuestMAC: e.MAC,
				MTU: e.MTU, DmbSizeMiB: e.DmbSizeMiB,
				RxRateLimiter: e.RxRateLimiter, TxRateLimiter: e.TxRateLimiter,
			}
		}
		if err := ValidateRecordForBoot(v); err != nil {
			return err
		}
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return fc.NewClient(APIPath(v.Name)).PutNetworkInterface(put)
		}); err != nil {
			return err
		}
		util.Outf("%s", ifaceID)
	case "add":
		var id, hostDev, mac string
		var mtu, dmb int
		fs := cli.NewFlags()
		fs.Str("id", &id)
		fs.Str("host-dev", &hostDev)
		fs.Str("mac", &mac)
		fs.Int("mtu", &mtu)
		fs.Int("dmb-size-mib,dmb-size", &dmb)
		rlFlags := registerNetRateLimitFlags(fs)
		if _, err := fs.Parse(rest[2:], cli.UsageVmNetworkInterfaceAdd); err != nil {
			return err
		}
		if id == "" || (hostDev == "" && id != "eth0") {
			return errs.Fail(errs.ExitUsage, cli.UsageVmNetworkInterfaceAdd)
		}
		if mtu < 0 || dmb < 0 || (mtu != 0 && (mtu < 68 || mtu > 65535)) {
			return errs.Fail(errs.ExitUsage, "invalid --mtu %d (68..65535) or --dmb-size-mib %d", mtu, dmb)
		}
		if mac != "" {
			if _, err := net.ParseMAC(mac); err != nil {
				return errs.Fail(errs.ExitUsage, "invalid --mac %q", mac)
			}
		}
		var rx, tx *fc.RateLimiter
		if rlFlags.seen() {
			var err error
			if rx, tx, err = rlFlags.build(); err != nil {
				return err
			}
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		id = fc.SanitizeID(id)
		if id == "eth0" {
			if err := requireStopped(v, "network-interface eth0 config (PUT /network-interfaces/eth0)"); err != nil {
				return err
			}
			// Configuring the primary interface: mtu/dmb/mac and
			// limiters persist and apply at boot.
			if fs.Seen("mtu") {
				v.Eth0MTU = mtu
			}
			if fs.Seen("dmb-size-mib,dmb-size") {
				v.Eth0DmbSizeMiB = dmb
			}
			if mac != "" {
				v.MAC = mac
			}
			if rx != nil {
				v.RxRateLimiter = rx
			}
			if tx != nil {
				v.TxRateLimiter = tx
			}
			put := fc.NetworkInterface{
				IfaceID: "eth0", HostDevName: v.TapName(), GuestMAC: v.MAC,
				MTU: v.Eth0MTU, DmbSizeMiB: v.Eth0DmbSizeMiB,
				RxRateLimiter: v.RxRateLimiter, TxRateLimiter: v.TxRateLimiter,
			}
			if err := ValidateRecordForBoot(v); err != nil {
				return err
			}
			if err := recordBeforeAPI(v, orig, isLive(v), func() error {
				return fc.NewClient(APIPath(v.Name)).PutNetworkInterface(put)
			}); err != nil {
				return err
			}
			util.Outf("%s", id)
			return nil
		}
		if err := requireHotplugPorts(v, "network-interface add (hotplug)"); err != nil {
			return err
		}
		for _, e := range v.ExtraInterfaces {
			if e.ID == id {
				return errs.Fail(errs.ExitFailed, "interface %q already exists on vm %s", id, v.Name)
			}
		}
		v.ExtraInterfaces = append(v.ExtraInterfaces, VMInterface{
			ID: id, HostDev: hostDev, MAC: mac, MTU: mtu, DmbSizeMiB: dmb,
			RxRateLimiter: rx, TxRateLimiter: tx,
		})
		if err := ValidateRecordForBoot(v); err != nil {
			return err
		}
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return fc.NewClient(APIPath(v.Name)).PutNetworkInterface(fc.NetworkInterface{
				IfaceID: id, HostDevName: hostDev, GuestMAC: mac, MTU: mtu, DmbSizeMiB: dmb,
				RxRateLimiter: rx, TxRateLimiter: tx,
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
			ifaceID = fc.SanitizeID(args[0])
		}
		if ifaceID == "eth0" && !isLive(v) {
			return errs.Fail(errs.ExitFailed, "vm %s is %s: eth0 is the primary interface and cannot be removed while stopped (use --network none at create, or hot-unplug it while running with pcie_hotplug_ports > 0)", v.Name, v.State)
		}
		if ifaceID != "eth0" {
			found := false
			for _, e := range v.ExtraInterfaces {
				if e.ID == ifaceID {
					found = true
				}
			}
			if !found {
				return errs.NotFound("network interface", ifaceID)
			}
		}
		if err := requireHotplugPorts(v, "network-interface rm (hot-unplug)"); err != nil {
			return err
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
			if err := ValidateRecordForBoot(v); err != nil {
				return err
			}
			if err := saveOrFail(v); err != nil {
				return err
			}
			if isLive(v) || v.State == "starting" {
				util.Outf("%s (next boot only: vm %s is %s, stop/start to apply)", v.MAC, v.Name, v.State)
				return nil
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
	case "ls", "list":
		if v.VsockDisabled {
			util.Outf("disabled")
		} else {
			util.Outf("%s %d %s dmb_size_mib=%d", VsockIDOf(v), VsockCIDOf(v), VsockPathOf(v), v.VsockDmbMiB)
		}
	case "inspect", "show":
		shape := map[string]any{
			"vsock_id":     VsockIDOf(v),
			"guest_cid":    VsockCIDOf(v),
			"uds_path":     VsockPathOf(v),
			"dmb_size_mib": v.VsockDmbMiB,
		}
		if v.VsockDisabled {
			shape["disabled"] = true
		}
		return printJSON(shape)
	case "set":
		var uds, vsockID string
		var dmb, cid int
		fs := cli.NewFlags()
		fs.Str("uds-path", &uds)
		fs.Str("vsock-id,id", &vsockID)
		fs.Int("cid,guest-cid", &cid)
		fs.Int("dmb-size-mib,dmb-size", &dmb)
		args, err := fs.Parse(rest[2:], cli.UsageVmVsockSet)
		if err != nil {
			return err
		}
		if len(args) != 0 || !fs.Seen("uds-path,vsock-id,id,cid,guest-cid,dmb-size-mib,dmb-size") {
			return errs.Fail(errs.ExitUsage, cli.UsageVmVsockSet6A74)
		}
		if v.State == "running" || v.State == "paused" {
			return errs.Fail(errs.ExitFailed, "stop vm %s before changing its vsock socket", v.Name)
		}
		if fs.Seen("uds-path") {
			if !strings.HasPrefix(uds, "/") || len(uds) > 100 {
				return errs.Fail(errs.ExitUsage, "--uds-path must be absolute and at most 100 bytes")
			}
			v.VsockPath = uds
		}
		if fs.Seen("vsock-id,id") {
			if vsockID == "" {
				return errs.Fail(errs.ExitUsage, "--vsock-id must not be empty")
			}
			v.VsockID = vsockID
		}
		v.VsockDisabled = false
		if fs.Seen("cid,guest-cid") {
			if cid < 3 {
				return errs.Fail(errs.ExitUsage, "invalid --cid %d (minimum 3)", cid)
			}
			v.VsockCID = cid
		}
		if fs.Seen("dmb-size-mib,dmb-size") {
			v.VsockDmbMiB = dmb
		}
		if err := ValidateRecordForBoot(v); err != nil {
			return err
		}
		if err := saveOrFail(v); err != nil {
			return err
		}
		util.Outf("%s", VsockPathOf(v))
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
		// Vsock is an app protocol, not generic exec (no guest agent).
		return errs.Fail(errs.ExitUsage, "vsock has no generic exec: guest app must listen on a vsock port (koto vm vsock connect %s PORT), or ssh yourself: ssh root@%s", v.Name, v.IP)
	case "listen":
		if len(rest) != 3 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmVsockListen)
		}
		if v.VsockDisabled {
			return errs.Fail(errs.ExitFailed, "vm %s has no vsock device configured (vsock disabled)", v.Name)
		}
		port, err := cli.ParseVsockPort(rest[2])
		if err != nil {
			return errs.Fail(errs.ExitUsage, "%v", err)
		}
		return cli.VsockListen(VsockPathOf(v), port, os.Stdin, os.Stdout)
	case "connect":
		if len(rest) < 3 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmVsockConnect)
		}
		if v.VsockDisabled {
			return errs.Fail(errs.ExitFailed, "vm %s has no vsock device configured (vsock disabled); stop the VM and enable it (firecracker.vsock in firecracker.yml, or koto vm vsock set %s) before connecting", v.Name, v.Name)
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
	// Shared effective validator over the imported record (unset
	// sizing reads as the create defaults here; config apply
	// re-validates after merging with the stored record).
	if err := ValidateRecordForBoot(&next); err != nil {
		return nil, err
	}
	return &next, nil
}
