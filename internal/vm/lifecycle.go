package vm

import (
	"fmt"
	"os"
	"time"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/kernel"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/snapshot"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/volume"
)

// liveDisplay reconciles a recorded running/paused VM against
// Firecracker (GET / + GET /vm/config via ReconcileLiveState).
// Display only: ps/inspect never rewrite the record (the supervisor
// owns state); recorded vs live are both shown so a stale record
// never silently outranks Firecracker, and an unreachable API is
// labelled instead of presenting the record as live truth.
func liveDisplay(v *KotoVM) (live string, cfg *fc.FullVmConfiguration, err error) {
	if v.State != "running" && v.State != "paused" {
		return "", nil, nil
	}
	return ReconcileLiveState(v)
}

// psState shows exited reason inline so ps explains vanished VMs.
func psState(v *KotoVM) string {
	if v.State == "exited" && v.ExitReason != "" {
		// Table stays one line; full reason in inspect/--json.
		reason := v.ExitReason
		if len(reason) > 48 {
			reason = reason[:45] + "..."
		}
		return "exited (" + reason + ")"
	}
	if v.State == "exited" && v.ExitCode != nil {
		return fmt.Sprintf("exited (code %d; koto logs %s)", *v.ExitCode, v.Name)
	}
	return v.State
}

// PSCmd implements koto ps.
func PSCmd(rest []string) error {
	var all bool
	var selector string
	var lf cli.ListFlags
	fs := cli.NewFlags()
	fs.Bool("a,all", &all)
	cli.AddListFlags(fs, &lf)
	fs.Str("selector", &selector)
	args, err := fs.Parse(rest, cli.UsageByCmd["ps"])
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return errs.Fail(errs.ExitUsage, "ps takes no arguments")
	}
	var rows []map[string]any
	for _, v := range List() {
		if selector != "" && !matchSelector(v.Labels, selector) {
			continue
		}
		if !all && v.State != "starting" && v.State != "running" && v.State != "paused" && v.State != "hibernated" && v.State != "exited" {
			continue
		}
		state := psState(v)
		live, _, liveErr := liveDisplay(v)
		liveErrStr := ""
		if live != "" {
			state = live // Firecracker GET / wins over the record
		} else if liveErr != nil {
			liveErrStr = liveErr.Error()
			state = v.State + " (api unreachable)"
		}
		rows = append(rows, map[string]any{
			"ID": util.ShortID(v.ID), "FullID": v.ID,
			"Name": v.Name, "Image": v.Image, "State": state, "ExitReason": v.ExitReason, "ExitCode": v.ExitCode,
			"RecordedState": v.State, "LiveState": live, "LiveError": liveErrStr,
			"CPUs": v.CPUs, "Memory": fmt.Sprintf("%dMiB", v.MemoryMiB),
			"IP": v.IP, "Labels": v.Labels,
			"CreatedAt": v.CreatedAt, "networking": v.NetworkingViewOf(),
		})
	}
	cols := []cli.Column{
		{Key: "ID", Header: "ID"}, {Key: "Name", Header: "NAME"}, {Key: "Image", Header: "IMAGE"}, {Key: "State", Header: "STATE"},
		{Key: "CPUs", Header: "CPUS"}, {Key: "Memory", Header: "MEMORY"}, {Key: "IP", Header: "IP"},
	}
	return cli.RenderRows(rows, cols, lf, "FullID")
}

// RmCmd implements koto rm [-f] NAME...
// Every named VM is attempted; the first error is returned at the end.
// Duplicate names are removed once. Confirmation happens before a running
// VM is force-killed, and a VM that is still running after the kill is
// reported instead of having its folder deleted from under its supervisor.
func RmCmd(rest []string, c Cmds) error {
	var force bool
	fs := cli.NewFlags()
	fs.Bool("f,force", &force)
	args, err := fs.Parse(rest, cli.UsageByCmd["rm"])
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageRm)
	}
	var firstErr error
	seen := map[string]bool{}
	for _, name := range args {
		key := name
		if v, err := Load(name); err == nil {
			key = v.Name
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		if err := rmOne(name, force, c); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// rmKillWait bounds how long rm -f waits for a force-killed VM to exit.
var rmKillWait = 5 * time.Second

func rmOne(name string, force bool, c Cmds) error {
	// Resolve first so the lock, folder and messages all use the
	// canonical name even when rm was given an ID prefix; locking
	// the prefix would serialise against nobody.
	probe, err := Load(name)
	if err != nil {
		return err
	}
	name = probe.Name
	unlock, err := LockVM(name)
	if err != nil {
		return err
	}
	defer unlock()
	v, err := Load(name)
	if err != nil {
		return err
	}
	if v.Protected {
		return errs.Fail(errs.ExitFailed, "vm %s is protected; run koto vm unprotect %s first", name, name)
	}
	running := v.State == "starting" || v.State == "running" || v.State == "paused"
	if running && !force {
		return errs.Fail(errs.ExitFailed, "vm %s is running; stop it first or use -f", name)
	}
	if err := util.Confirm(force, "remove vm "+name); err != nil {
		return err
	}
	if running {
		v.StopRequested = true
		_ = Save(v)
		if c.ForceKill != nil {
			c.ForceKill(v)
		}
		// Wait for the supervisor to actually exit before deleting the
		// folder; it may still be writing state and tearing down rules.
		deadline := time.Now().Add(rmKillWait)
		for {
			cur, err := Load(name)
			if err != nil {
				if errs.CodeOf(err) == errs.ExitNotFound {
					// The supervisor (AutoRemove) or a concurrent rm
					// already removed it: that is the requested end state.
					util.Outf("%s", name)
					return nil
				}
				return err
			}
			v = cur
			if v.State != "starting" && v.State != "running" && v.State != "paused" {
				break
			}
			if time.Now().After(deadline) {
				return errs.Fail(errs.ExitFailed, "vm %s is still %s after force kill; not removing it (check: koto ps -a)", name, v.State)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	if !running && (v.FCPID > 0 || v.PID > 0) && c.ForceKill != nil {
		// Exited record, live stale process: reap before folder delete
		// so the chroot firecracker binary and drives are released.
		c.ForceKill(v)
	}
	CleanupVM(v)
	util.Outf("%s", name)
	return nil
}

// RenameCmd implements koto rename OLD NEW.
func RenameCmd(rest []string) error {
	args, err := cli.NewFlags().Parse(rest, cli.UsageByCmd["rename"])
	if err != nil {
		return err
	}
	if len(args) != 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageRename)
	}
	old, newName := args[0], args[1]
	probe, err := Load(old)
	if err != nil {
		return err
	}
	old = probe.Name // canonical: rename by ID prefix renames the real folder
	if old == newName {
		return errs.Fail(errs.ExitUsage, "vm %q already has that name", old)
	}
	if err := util.ValidName("vm", newName); err != nil {
		return err
	}
	// Lock both names (sorted, so opposite renames cannot deadlock):
	// the source against lifecycle ops, the target against a
	// concurrent create/rename landing on it.
	first, second := old, newName
	if second < first {
		first, second = second, first
	}
	unlockFirst, err := LockVM(first)
	if err != nil {
		return err
	}
	defer unlockFirst()
	unlockSecond, err := LockVM(second)
	if err != nil {
		return err
	}
	defer unlockSecond()
	v, err := Load(old)
	if err != nil {
		return err
	}
	if v.State == "starting" || v.State == "running" || v.State == "paused" {
		return errs.Fail(errs.ExitFailed, "stop vm %s before renaming (its sockets and drives live under its name)", old)
	}
	if util.FileExists(Dir(newName)) {
		return errs.Fail(errs.ExitFailed, "vm %q already exists", newName)
	}
	if err := os.Rename(Dir(old), Dir(newName)); err != nil {
		return errs.Fail(errs.ExitFailed, "rename: %v", err)
	}
	v.Name = newName
	if err := Save(v); err != nil {
		// Roll the folder back so the record and its path agree again.
		v.Name = old
		_ = os.Rename(Dir(newName), Dir(old))
		return errs.Fail(errs.ExitFailed, "rename: %v", err)
	}
	if v.Network != "" && v.Network != "none" {
		if n, err := network.Load(v.Network); err == nil {
			n.Members = util.AppendUnique(util.RemoveString(n.Members, old), newName)
			if err := network.Save(n); err != nil {
				return errs.Fail(errs.ExitFailed, "vm renamed to %s but updating network %s members failed: %v", newName, v.Network, err)
			}
		}
	}
	state.EmitEvent("vm", newName, "rename", "from "+old)
	util.Outf("%s", newName)
	return nil
}

// InspectCmd implements koto inspect [-f FORMAT] NAME... It looks at VMs, volumes, networks, kernels, snapshots and images.
func InspectCmd(rest []string) error {
	var format, output string
	var asJSON, showSecrets bool
	fs := cli.NewFlags()
	fs.Str("f,format", &format)
	fs.Str("o,output", &output)
	fs.Bool("json", &asJSON)
	fs.Bool("show-secrets", &showSecrets)
	args, err := fs.Parse(rest, cli.UsageByCmd["inspect"])
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageInspect)
	}
	if output != "" && output != "json" && output != "table" {
		return errs.Fail(errs.ExitUsage, "invalid -o/--output %q (want table or json)", output)
	}
	var objs []any
	for _, name := range args {
		// Every object carries its Kind so generic inspect output is
		// unambiguous when names collide across kinds. An ambiguous
		// ID prefix in any kind is reported, never masked by falling
		// through to another kind.
		if v, err := Load(name); err == nil {
			// Env values that look secret-bearing are masked by
			// default: inspect output ends up in logs and tickets.
			// --show-secrets is the explicit opt-in.
			if !showSecrets {
				v = v.RedactedCopy()
			}
			live, effCfg, liveErr := liveDisplay(v)
			liveErrStr := ""
			if liveErr != nil {
				liveErrStr = liveErr.Error()
			}
			objs = append(objs, struct {
				Kind string `json:"Kind"`
				*KotoVM
				GuestIP         string                  `json:"GuestIP"`
				Networking      NetworkingView          `json:"networking"`
				RecordedState   string                  `json:"recorded_state"`
				LiveState       string                  `json:"live_state,omitempty"`
				LiveError       string                  `json:"live_error,omitempty"`
				EffectiveConfig *fc.FullVmConfiguration `json:"effective_config,omitempty"`
			}{"vm", v, v.IP, v.NetworkingViewOf(), v.State, live, liveErrStr, effCfg})
			continue
		} else if errs.IsAmbiguous(err) {
			return err
		}
		if vol, err := volume.Load(name); err == nil {
			objs = append(objs, struct {
				Kind string `json:"Kind"`
				*volume.Volume
			}{"volume", vol})
			continue
		} else if errs.IsAmbiguous(err) {
			return err
		}
		if n, err := network.Load(name); err == nil {
			objs = append(objs, struct {
				Kind string `json:"Kind"`
				*network.Network
			}{"network", n})
			continue
		} else if errs.IsAmbiguous(err) {
			return err
		}
		if k, err := kernel.Load(name); err == nil {
			objs = append(objs, struct {
				Kind string `json:"Kind"`
				*kernel.Kernel
			}{"kernel", k})
			continue
		} else if errs.IsAmbiguous(err) {
			return err
		}
		if m, err := snapshot.Find(name); err == nil {
			objs = append(objs, struct {
				Kind string `json:"Kind"`
				*snapshot.Meta
			}{"snapshot", m})
			continue
		} else if errs.IsAmbiguous(err) {
			return err
		}
		if img, err := image.ResolveImage(name); err == nil {
			if !showSecrets {
				cp := *img
				cp.Config.Env = RedactEnv(img.Config.Env)
				img = &cp
			}
			objs = append(objs, struct {
				Kind string `json:"Kind"`
				*image.Image
			}{"image", img})
			continue
		}
		return errs.NotFound("object", name)
	}
	_ = asJSON // inspect is JSON by default; --json/-o json accepted for UI consistency
	return cli.InspectObjects(objs, format)
}

// matchSelector matches k=v,k2=v2 (and bare k = exists) against labels.
func matchSelector(labels map[string]string, sel string) bool {
	for _, part := range selectorSplit(sel) {
		if part == "" {
			continue
		}
		k, val, hasVal := selectorCut(part)
		got, ok := labels[k]
		if !ok || (hasVal && got != val) {
			return false
		}
	}
	return true
}

func selectorSplit(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == ',' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

func selectorCut(s string) (string, string, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] == '=' {
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}
