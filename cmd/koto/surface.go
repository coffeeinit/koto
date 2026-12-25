package main

// surface.go keeps the full Docker-v1 command surface working on top
// of the official-only internals (one firecracker.yml: Firecracker
// FullVmConfiguration + build + networking.firewall, guest
// /sbin/init, no guest agent). Compose/apply map to that one file's
// single VM; exec/cp/agent clear-error removed (bare VM, ssh
// root@<vm-ip> yourself), stats/top/debug host-side.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/host"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/kernel"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/snapshot"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/supervisor"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
	"github.com/coffeeinit/koto/internal/volume"
)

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

// checkpointGroup: checkpoint create|restore|ls = snapshot aliases,
// flags pass through unchanged.
func checkpointGroup(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageCheckpointC11D)
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "ls", "list", "create":
		return snapshot.Group(append([]string{verb}, args...), snapshotHooks())
	case "restore":
		if len(args) < 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageCheckpoint, verb)
		}
		for _, a := range args {
			if a == "--label" || a == "--name" || strings.HasPrefix(a, "--label=") || strings.HasPrefix(a, "--name=") {
				return snapshot.Group(append([]string{"restore"}, args...), snapshotHooks())
			}
		}
		if vmName, label, ok := strings.Cut(args[0], "/"); ok && vmName != "" && label != "" {
			return snapshot.Group(append([]string{"restore"}, args...), snapshotHooks())
		}
		for _, v := range vm.List() {
			if util.FileExists(filepath.Join(vm.Dir(v.Name), "snapshots", args[0], "snapshot.json")) {
				return snapshot.Group(append([]string{"restore", v.Name, "--label", args[0]}, args[1:]...), snapshotHooks())
			}
		}
		return errs.NotFound("checkpoint", args[0])
	}
	return errs.Fail(errs.ExitUsage, cli.UsageCheckpointC11D)
}

func metricsGroup(rest []string) error {
	if len(rest) == 0 {
		return host.MetricsHostCmd(nil)
	}
	switch rest[0] {
	case "prometheus":
		fmt.Print(vm.PrometheusMetrics())
		return nil
	case "host":
		return host.MetricsHostCmd(rest[1:])
	case "node":
		return host.MetricsNodeCmd(rest[1:])
	case "firecracker":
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
				if name != "" || strings.HasPrefix(arg, "-") {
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
			fmt.Println(out)
			return nil
		}
		util.Outf("%s", line)
		return nil
	default:
		// koto metrics VM = per-VM metrics.
		return vm.MetricsCmd(rest, false)
	}
}

// eventsCmd prints the host event log (state/events.log, JSON lines
// written by state.EmitEvent). -f follows, --json passes lines
// through, --filter type=T|object=O|action=A filters.
func eventsCmd(rest []string) error {
	follow, asJSON := false, false
	var filters []string
	for i := 0; i < len(rest); i++ {
		switch {
		case rest[i] == "-f" || rest[i] == "--follow":
			follow = true
		case rest[i] == "--json":
			asJSON = true
		case rest[i] == "--filter" && i+1 < len(rest):
			i++
			filters = append(filters, rest[i])
		case strings.HasPrefix(rest[i], "--filter="):
			filters = append(filters, strings.TrimPrefix(rest[i], "--filter="))
		default:
			return errs.Fail(errs.ExitUsage, cli.UsageEvents)
		}
	}
	path := state.StatePath("events.log")
	printLine := func(line string) {
		var ev map[string]string
		if json.Unmarshal([]byte(line), &ev) != nil {
			return
		}
		for _, f := range filters {
			k, v, _ := strings.Cut(f, "=")
			if ev[k] != v {
				return
			}
		}
		if asJSON {
			fmt.Println(line)
		} else {
			util.Outf("%s %s %s %s %s", ev["time"], ev["type"], ev["object"], ev["action"], ev["msg"])
		}
	}
	var offset int64
	for {
		data, err := os.ReadFile(path)
		if err == nil && int64(len(data)) > offset {
			for _, line := range strings.Split(strings.TrimRight(string(data[offset:]), "\n"), "\n") {
				if line != "" {
					printLine(line)
				}
			}
			offset = int64(len(data))
		}
		if !follow {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// --- compose / apply / delete / get / diff -f: one firecracker.yml,
// one VM (build.name). No compose schema, no services: the file is
// official Firecracker + build + networking.firewall only.

type fileOpts struct {
	file, project string
	dryRun        bool
	rest          []string
}

func parseFileOpts(rest []string, usage string) (fileOpts, error) {
	o := fileOpts{file: image.CanonicalConfigName}
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		switch {
		case (a == "-f" || a == "--file") && i+1 < len(rest):
			i++
			o.file = rest[i]
		case strings.HasPrefix(a, "--file="):
			o.file = strings.TrimPrefix(a, "--file=")
		case (a == "-p" || a == "--project") && i+1 < len(rest):
			i++
			o.project = rest[i]
		case strings.HasPrefix(a, "--project="):
			o.project = strings.TrimPrefix(a, "--project=")
		case a == "--dry-run":
			o.dryRun = true
		case a == "-d" || a == "--detach":
			// compose up is detached by default here
		default:
			o.rest = append(o.rest, a)
		}
	}
	if o.file == "" {
		return o, errs.Fail(errs.ExitUsage, "%s", usage)
	}
	return o, nil
}

func fileVMName(o fileOpts) (string, *image.KotoYML, error) {
	y, err := image.LoadKotoYML(o.file)
	if err != nil {
		return "", nil, err
	}
	name := o.project
	if name == "" {
		name = y.Name
	}
	if name == "" && len(y.Images) == 1 {
		name = strings.Split(y.Images[0].Name, ":")[0]
	}
	if name == "" {
		name = "app"
	}
	return name, y, nil
}

func applyCmd(rest []string, c vm.Cmds) error {
	o, err := parseFileOpts(rest, cli.UsageApply)
	if err != nil {
		return err
	}
	name, y, err := fileVMName(o)
	if err != nil {
		return err
	}
	if o.dryRun {
		util.Outf("apply %s: build %s, run vm %s (networking.firewall baked in image)", o.file, y.Name, name)
		return nil
	}
	if len(y.Images) > 0 {
		if err := image.BuildGroup([]string{"-f", o.file}); err != nil {
			return err
		}
	}
	if v, err := vm.Load(name); err == nil {
		if v.State == "running" || v.State == "paused" {
			util.Outf("%s already running", name)
			return nil
		}
		return supervisor.CmdStart([]string{name})
	}
	return vm.RunCmd([]string{"-d", "-f", o.file, "--name", name}, true, c)
}

func deleteCmd(rest []string, c vm.Cmds) error {
	o, err := parseFileOpts(rest, cli.UsageDelete)
	if err != nil {
		return err
	}
	name, _, err := fileVMName(o)
	if err != nil {
		return err
	}
	return vm.RmCmd([]string{"-f", name}, c)
}

func getCmd(rest []string) error {
	kind := "vm"
	var name string
	for _, a := range rest {
		if a == "--json" || a == "-o" || a == "json" {
			continue
		}
		if kind == "vm" && name == "" && (a == "vm" || a == "vms" || a == "image" || a == "images" || a == "volume" || a == "volumes" || a == "network" || a == "networks" || a == "kernel" || a == "kernels" || a == "snapshot" || a == "snapshots") {
			kind = a
			continue
		}
		name = a
	}
	switch kind {
	case "image", "images":
		return image.ImagesCmd(nil)
	case "volume", "volumes":
		return volume.Group([]string{"ls"}, vm.VolumeHooks())
	case "network", "networks":
		return network.Group([]string{"ls"}, vm.NetworkHooks())
	case "kernel", "kernels":
		return kernel.Group([]string{"ls"})
	case "snapshot", "snapshots":
		if name != "" {
			return snapshot.Group([]string{"ls", name}, snapshotHooks())
		}
		return snapshot.Group([]string{"ls"}, snapshotHooks())
	default:
		if name != "" {
			return vm.InspectCmd([]string{name})
		}
		return vm.PSCmd([]string{"-a"})
	}
}

// diffCmd: koto diff VM (Docker container diff) or diff -f FILE
// (declared file vs existing VM record summary).
func diffCmd(rest []string, c vm.Cmds) error {
	for _, a := range rest {
		if a == "-f" || a == "--file" || strings.HasPrefix(a, "--file=") {
			o, err := parseFileOpts(rest, cli.UsageDiff)
			if err != nil {
				return err
			}
			name, y, err := fileVMName(o)
			if err != nil {
				return err
			}
			util.Outf("file %s declares vm %s image %s", o.file, name, y.Name)
			if v, err := vm.Load(name); err == nil {
				util.Outf("existing vm %s state=%s image=%s cpus=%d memory=%dMiB network=%s", v.Name, v.State, v.Image, v.CPUs, v.MemoryMiB, v.Network)
			} else {
				util.Outf("no existing vm %s (apply would create it)", name)
			}
			return nil
		}
	}
	return vm.DiffCmd(rest)
}

func composeCmd(rest []string, c vm.Cmds) error {
	// -f/-p may precede the verb (Docker compose form).
	var pre, post []string
	verb := ""
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		if verb == "" && (a == "-f" || a == "--file" || a == "-p" || a == "--project") && i+1 < len(rest) {
			pre = append(pre, a, rest[i+1])
			i++
			continue
		}
		if verb == "" && !strings.HasPrefix(a, "-") {
			verb = a
			continue
		}
		post = append(post, a)
	}
	if verb == "" {
		return errs.Fail(errs.ExitUsage, "%s", cli.UsageByCmd["compose"])
	}
	args := append(pre, post...)
	o, err := parseFileOpts(args, cli.UsageByCmd["compose"])
	if err != nil {
		return err
	}
	name, y, err := fileVMName(o)
	if err != nil {
		return err
	}
	switch verb {
	case "up":
		return applyCmd(args, c)
	case "down", "rm":
		_ = supervisor.CmdStop([]string{name})
		if verb == "rm" || hasFlag(post, "-v") || hasFlag(post, "--volumes") {
			return vm.RmCmd([]string{"-f", name}, c)
		}
		util.Outf("%s stopped", name)
		return nil
	case "ps":
		return vm.PSCmd([]string{"-a"})
	case "logs":
		return vm.LogsCmd(append(post, name))
	case "config":
		data, err := os.ReadFile(o.file)
		if err != nil {
			return err
		}
		fmt.Print(string(data))
		util.Outf("# vm %s image %s", name, y.Name)
		return nil
	case "build":
		return image.BuildGroup([]string{"-f", o.file})
	case "restart":
		return supervisor.CmdRestart([]string{name})
	case "stop":
		return supervisor.CmdStop([]string{name})
	case "start":
		return supervisor.CmdStart([]string{name})
	case "exec":
		return guestCmd(verb)(append([]string{name}, post...))
	case "top":
		return vm.StatsCmd([]string{name})
	default:
		return errs.Fail(errs.ExitUsage, "%s", cli.UsageByCmd["compose"])
	}
}

func hasFlag(args []string, flag string) bool {
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}
