package main

import (
	"encoding/json"
	"fmt"
	"github.com/coffeeinit/koto/internal/cli"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/host"
	"github.com/coffeeinit/koto/internal/snapshot"
	"github.com/coffeeinit/koto/internal/supervisor"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
)

// consoleCmd implements koto console <attach|detach|logs|inspect> NAME (or koto console NAME).
func consoleCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageConsole)
	}
	if len(rest) == 1 {
		switch rest[0] {
		case "attach", "detach", "logs", "inspect":
			return errs.Fail(errs.ExitUsage, cli.UsageConsole)
		}
		return vm.AttachCmd(rest)
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "attach":
		return vm.AttachCmd(args)
	case "logs":
		return vm.LogsCmd(args)
	case "inspect":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageConsoleInspect)
		}
		v, err := vm.Load(args[0])
		if err != nil {
			return err
		}
		util.Outf("vm=%s state=%s console=%s api=%s vsock=%s", v.Name, v.State, vm.ConsolePath(v.Name), vm.APIPath(v.Name), vm.VsockPathOf(v))
		return nil
	case "detach":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageConsoleDetach)
		}
		if _, err := vm.Load(args[0]); err != nil {
			return err
		}
		util.Outf("detached %s (press Ctrl-] in active console)", args[0])
		return nil
	default:
		return vm.AttachCmd(rest)
	}
}

// supervisorCmd is internal. Detached VMs run "koto supervisor NAME" or "koto supervisor NAME restore LABEL".
// No args (or a bad shape) is a usage error; it never supervises an
// empty name. help/--help/-h are answered centrally in dispatch.
func supervisorCmd(rest []string) error {
	if len(rest) == 1 && rest[0] != "" {
		return supervisor.Supervise(rest[0], "", false)
	}
	if len(rest) == 3 && rest[1] == "restore" {
		return supervisor.Supervise(rest[0], rest[2], false)
	}
	return errs.Fail(errs.ExitUsage, "%s", cli.UsageByCmd["supervisor"])
}

// checkpointGroup implements koto checkpoint create|restore|ls as aliases of snapshot commands.
// Flags pass through to the snapshot command unchanged, so every
// snapshot create/restore/ls flag works on the checkpoint spelling:
//
//	koto checkpoint create VM [--label L] [--diff] [--sync-files]
//	koto checkpoint restore ID [restore flags]
//	koto checkpoint restore VM --label L [restore flags]
//	koto checkpoint ls [VM] [list flags]
func checkpointGroup(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageCheckpointC11D)
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "ls", "list":
		return snapshot.Group(append([]string{"ls"}, args...), snapshotHooks())
	case "create":
		if len(args) < 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageCheckpoint, verb)
		}
		return snapshot.Group(append([]string{"create"}, args...), snapshotHooks())
	case "restore":
		if len(args) < 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageCheckpoint, verb)
		}
		// VM --label L form (or VM/LABEL): pass through as-is.
		for _, a := range args {
			if a == "--label" || a == "--name" || strings.HasPrefix(a, "--label=") || strings.HasPrefix(a, "--name=") {
				return snapshot.Group(append([]string{"restore"}, args...), snapshotHooks())
			}
		}
		if vmName, label, ok := strings.Cut(args[0], "/"); ok && vmName != "" && label != "" {
			return snapshot.Group(append([]string{"restore"}, args...), snapshotHooks())
		}
		// Bare checkpoint ID: find its VM, forward the remaining flags.
		for _, v := range vm.List() {
			if util.FileExists(filepath.Join(vm.Dir(v.Name), "snapshots", args[0], "snapshot.json")) {
				return snapshot.Group(append([]string{"restore", v.Name, "--label", args[0]}, args[1:]...), snapshotHooks())
			}
		}
		return errs.NotFound("checkpoint", args[0])
	}
	return errs.Fail(errs.ExitUsage, cli.UsageCheckpointC11D)
}

// firecrackerVersionJSON is the stable --json shape for
// koto firecracker version|info (UI-ready; fields never rename).
type firecrackerVersionJSON struct {
	Name          string `json:"name"`
	Version       string `json:"version"`
	TargetVersion string `json:"target_version"`
	Installed     bool   `json:"installed"`
	Binary        string `json:"binary"`
}

func printFirecrackerVersionJSON() error {
	bin, _ := exec.LookPath("firecracker")
	ver := fc.Version()
	b, err := json.MarshalIndent(firecrackerVersionJSON{
		Name: "firecracker", Version: ver, TargetVersion: fc.TargetVersion,
		Installed: bin != "" && ver != "", Binary: bin,
	}, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}

// splitJSONFlag extracts --json anywhere in args; unknown --flags are
// a usage error naming usage, positionals are returned in order.
func splitJSONFlag(args []string, usage string) (pos []string, asJSON bool, err error) {
	for _, a := range args {
		switch {
		case a == "--json":
			asJSON = true
		case strings.HasPrefix(a, "-"):
			return nil, false, errs.Fail(errs.ExitUsage, "%s", usage)
		default:
			pos = append(pos, a)
		}
	}
	return pos, asJSON, nil
}

// firecrackerGroup implements koto firecracker <version|info|start|stop|describe-snapshot|seccomp>.
func firecrackerGroup(rest []string) error {
	if len(rest) == 0 {
		util.Outf("%s", fc.Version())
		return nil
	}
	if len(rest) == 1 && rest[0] == "--json" {
		return printFirecrackerVersionJSON()
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "version":
		pos, asJSON, err := splitJSONFlag(args, cli.UsageByCmd["firecracker"])
		if err != nil {
			return err
		}
		if len(pos) > 1 {
			return errs.Fail(errs.ExitUsage, "%s", cli.UsageByCmd["firecracker"])
		}
		if len(pos) == 1 {
			v, err := vm.Load(pos[0])
			if err != nil {
				return err
			}
			data, err := fc.NewClient(vm.APIPath(v.Name)).Get("/version")
			if err != nil {
				return err
			}
			// The API already answers JSON; --json prints it as-is.
			fmt.Print(string(data))
			if !strings.HasSuffix(string(data), "\n") {
				fmt.Println()
			}
			return nil
		}
		if asJSON {
			return printFirecrackerVersionJSON()
		}
		util.Outf("%s", fc.Version())
		return nil
	case "info":
		pos, asJSON, err := splitJSONFlag(args, cli.UsageByCmd["firecracker"])
		if err != nil {
			return err
		}
		if len(pos) > 0 {
			return errs.Fail(errs.ExitUsage, "%s", cli.UsageByCmd["firecracker"])
		}
		if asJSON {
			return printFirecrackerVersionJSON()
		}
		util.Outf("Firecracker %s", fc.Version())
		return nil
	case "start":
		if len(args) < 1 {
			return errs.Fail(errs.ExitUsage, supervisor.UsageFirecrackerStart)
		}
		return supervisor.CmdFirecrackerStart(args)
	case "stop":
		if len(args) < 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageFirecrackerStop)
		}
		return supervisor.CmdStop(args)
	case "describe-snapshot":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageFirecrackerDescribeSnapshot)
		}
		if !util.FileExists(args[0]) {
			return errs.NotFound("snapshot file", args[0])
		}
		bin, err := exec.LookPath("firecracker")
		if err != nil {
			return errs.Fail(errs.ExitHost, "firecracker binary not found on PATH (needed for --describe-snapshot); install Firecracker v"+fc.TargetVersion)
		}
		cmd := exec.Command(bin, "--describe-snapshot", args[0])
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			return errs.Fail(errs.ExitFailed, "firecracker --describe-snapshot %s: %v", args[0], err)
		}
		return nil
	case "seccomp":
		if len(args) != 2 || args[0] != "inspect" {
			return errs.Fail(errs.ExitUsage, cli.UsageFirecrackerSeccompInspect)
		}
		v, err := vm.Load(args[1])
		if err != nil {
			return err
		}
		mode := v.SeccompMode
		if mode == "" {
			mode = "advanced"
		}
		secFile := filepath.Join(vm.Dir(v.Name), "seccomp.json")
		if v.SeccompFilter != "" {
			util.Outf("vm=%s mode=%s custom_filter=%s staged=%s", v.Name, mode, v.SeccompFilter, secFile)
		} else {
			util.Outf("vm=%s mode=%s seccomp_json=%s", v.Name, mode, secFile)
		}
		return nil
	}
	return errs.Fail(errs.ExitUsage, "unknown firecracker command %q", verb)
}

// cpuTemplateGroup implements koto cpu-template list|show|init|validate|helper.
func cpuTemplateGroup(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageCpuTemplate)
	}
	descs := map[string]string{
		"None": "Host CPU pass-through (no Firecracker masking)",
		"C3":   "Intel Cascade Lake baseline",
		"T2":   "Cross-generation Intel Skylake/Cascade Lake compatibility",
		"T2S":  "T2 + Spectre/Meltdown mitigations",
		"T2CL": "T2 + AVX-512 / Ice Lake compatibility",
		"T2A":  "AMD Milan/Genoa uniform CPUID profile",
		"V1N1": "ARM Neoverse N1 uniform profile",
	}
	// Stable --json shape for list/show (UI-ready).
	type cpuTemplateJSON struct {
		Name        string          `json:"name"`
		Description string          `json:"description,omitempty"`
		Builtin     bool            `json:"builtin"`
		Config      json.RawMessage `json:"config,omitempty"`
	}
	switch rest[0] {
	case "list":
		pos, asJSON, err := splitJSONFlag(rest[1:], cli.UsageCpuTemplate)
		if err != nil {
			return err
		}
		if len(pos) > 0 {
			return errs.Fail(errs.ExitUsage, cli.UsageCpuTemplate)
		}
		if asJSON {
			out := []cpuTemplateJSON{}
			for _, t := range fc.ValidCPUTemplates {
				out = append(out, cpuTemplateJSON{Name: t, Description: descs[t], Builtin: true})
			}
			b, err := json.MarshalIndent(out, "", "  ")
			if err != nil {
				return err
			}
			fmt.Println(string(b))
			return nil
		}
		for _, t := range fc.ValidCPUTemplates {
			util.Outf("%-6s  %s", t, descs[t])
		}
		return nil
	case "show":
		pos, asJSON, err := splitJSONFlag(rest[1:], cli.UsageCpuTemplateShow)
		if err != nil {
			return err
		}
		if len(pos) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageCpuTemplateShow)
		}
		if desc, ok := descs[pos[0]]; ok {
			if asJSON {
				b, err := json.MarshalIndent(cpuTemplateJSON{Name: pos[0], Description: desc, Builtin: true}, "", "  ")
				if err != nil {
					return err
				}
				fmt.Println(string(b))
				return nil
			}
			util.Outf("%s: %s (Firecracker built-in machine-config cpu_template)", pos[0], desc)
			return nil
		}
		data, err := os.ReadFile(pos[0])
		if err != nil {
			return errs.NotFound("CPU template", pos[0])
		}
		if asJSON {
			if !json.Valid(data) {
				return errs.Fail(errs.ExitUsage, "invalid CPU template json: %s", pos[0])
			}
			b, err := json.MarshalIndent(cpuTemplateJSON{Name: pos[0], Builtin: false, Config: json.RawMessage(data)}, "", "  ")
			if err != nil {
				return err
			}
			fmt.Println(string(b))
			return nil
		}
		fmt.Print(string(data))
		return nil
	case "init":
		outPath := "cpu-config.json"
		if len(rest) == 3 && (rest[1] == "-o" || rest[1] == "--output") {
			outPath = rest[2]
		} else if len(rest) == 2 {
			outPath = rest[1]
		} else if len(rest) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageCpuTemplateInit)
		}
		sample := fc.CpuConfig{
			KvmCapabilities: []string{},
			CpuidModifiers:  []fc.CpuidLeafModifier{},
			MsrModifiers:    []fc.MsrModifier{},
			RegModifiers:    []fc.ArmRegisterModifier{},
			VcpuFeatures:    []fc.VcpuFeatures{},
		}
		if err := util.WriteJSON(outPath, &sample); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		util.Outf("%s", outPath)
		return nil
	case "validate":
		if len(rest) != 2 {
			return errs.Fail(errs.ExitUsage, cli.UsageCpuTemplateValidate)
		}
		data, err := os.ReadFile(rest[1])
		if err != nil {
			return errs.NotFound("CPU template", rest[1])
		}
		var cfg fc.CpuConfig
		dec := json.NewDecoder(strings.NewReader(string(data)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&cfg); err != nil {
			return errs.Fail(errs.ExitUsage, "invalid CPU template json: %v", err)
		}
		for _, m := range cfg.CpuidModifiers {
			for _, r := range m.Modifiers {
				switch r.Register {
				case "eax", "ebx", "ecx", "edx":
				default:
					return errs.Fail(errs.ExitUsage, "invalid cpuid register %q (eax|ebx|ecx|edx)", r.Register)
				}
				if err := validBitmap(r.Bitmap, 32); err != nil {
					return err
				}
			}
		}
		for _, m := range cfg.MsrModifiers {
			if err := validBitmap(m.Bitmap, 64); err != nil {
				return err
			}
		}
		for _, m := range cfg.RegModifiers {
			if err := validBitmap(m.Bitmap, 128); err != nil {
				return err
			}
		}
		for _, f := range cfg.VcpuFeatures {
			if err := validBitmap(f.Bitmap, 32); err != nil {
				return err
			}
		}
		util.Outf("valid")
		return nil
	case "helper":
		p, err := exec.LookPath("cpu-template-helper")
		if err != nil {
			return errs.Fail(errs.ExitHost, "cpu-template-helper not found on PATH; it ships with the Firecracker v"+fc.TargetVersion+" release (install it next to firecracker/jailer)")
		}
		cmd := exec.Command(p, rest[1:]...)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		return cmd.Run()
	}
	return errs.Fail(errs.ExitUsage, "unknown cpu-template command %q", rest[0])
}

// metricsGroup implements koto metrics host|node|firecracker.
func metricsGroup(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageMetrics)
	}
	switch rest[0] {
	case "prometheus":
		fmt.Print(vm.PrometheusMetrics())
		return nil
	case "host":
		return host.MetricsHostCmd(rest[1:])
	case "node":
		// NAME optional; the old required-NAME form keeps working.
		return host.MetricsNodeCmd(rest[1:])
	case "firecracker":
		// Firecracker has no GET /metrics; koto configures a per-VM
		// metrics file (PUT /metrics) and reads the latest record.
		// --flush writes a fresh record first.
		var name string
		flush, asJSON, raw := false, false, false
		for _, arg := range rest[1:] {
			switch arg {
			case "--flush":
				flush = true
			case "--json":
				asJSON = true
			case "--raw":
				raw = true
			default:
				if name != "" || len(arg) > 0 && arg[0] == '-' {
					return errs.Fail(errs.ExitUsage, cli.UsageMetricsFirecracker)
				}
				name = arg
			}
		}
		if name == "" {
			return errs.Fail(errs.ExitUsage, cli.UsageMetricsFirecracker)
		}
		line, err := vm.FirecrackerMetrics(name, flush)
		if err != nil {
			return err
		}
		if raw {
			util.Outf("%s", line)
			return nil
		}
		if asJSON {
			out, err := vm.MetricsJSON(line)
			if err != nil {
				return err
			}
			util.Outf("%s", out)
			return nil
		}
		out, err := vm.FormatMetricsHuman(name, line)
		if err != nil {
			return err
		}
		util.Outf("%s", out)
		return nil
	}
	return errs.Fail(errs.ExitUsage, "unknown metrics command %q", rest[0])
}

// validBitmap checks a cpu-config bitmap string: "0b" + up to n chars of 0/1/x.
func validBitmap(b string, n int) error {
	if !strings.HasPrefix(b, "0b") || len(b) <= 2 || len(b)-2 > n {
		return errs.Fail(errs.ExitUsage, "invalid bitmap %q (want 0b + up to %d chars of 0/1/x)", b, n)
	}
	for _, c := range b[2:] {
		if c != '0' && c != '1' && c != 'x' && c != '_' {
			return errs.Fail(errs.ExitUsage, "invalid bitmap %q (chars must be 0/1/x)", b)
		}
	}
	return nil
}
