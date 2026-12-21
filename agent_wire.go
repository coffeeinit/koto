package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/coffeeinit/koto/internal/guestagent"
	"github.com/coffeeinit/koto/internal/nodeagent"
	"github.com/coffeeinit/koto/internal/snapshot"
	"github.com/coffeeinit/koto/internal/supervisor"
	"github.com/coffeeinit/koto/internal/vm"
)

// agentExecutor runs Central commands on local VM operations.
func agentExecutor(cmd nodeagent.Command) nodeagent.Result {
	name := cmd.TargetID
	if n := payloadStr(cmd, "name"); n != "" && cmd.Action == "vm.create" {
		name = n
	}
	fail := func(err error) nodeagent.Result {
		return nodeagent.Result{OK: false, Detail: err.Error()}
	}
	ok := func(detail string) nodeagent.Result {
		return nodeagent.Result{OK: true, Detail: detail}
	}
	switch cmd.Action {
	case "vm.create":
		image := payloadStr(cmd, "image")
		if image == "" {
			return fail(fmt.Errorf("vm.create payload lacks image"))
		}
		args := vmCreateArgs(cmd, name, image)
		if err := vm.RunCmd(args, true, vmCmds()); err != nil {
			return fail(err)
		}
		return ok("VM " + name + " created and started.")
	case "vm.start":
		if err := supervisor.CmdStart([]string{name}); err != nil {
			return fail(err)
		}
		return ok("VM " + name + " started.")
	case "vm.stop":
		if err := supervisor.CmdStop([]string{name}); err != nil {
			return fail(err)
		}
		return ok("VM " + name + " stopped.")
	case "vm.restart":
		if err := supervisor.CmdRestart([]string{name}); err != nil {
			return fail(err)
		}
		return ok("VM " + name + " restarted.")
	case "vm.kill":
		if err := supervisor.CmdKill([]string{name}); err != nil {
			return fail(err)
		}
		return ok("VM " + name + " killed.")
	case "vm.pause":
		if err := supervisor.CmdPause([]string{name}); err != nil {
			return fail(err)
		}
		return ok("VM " + name + " paused.")
	case "vm.unpause":
		if err := supervisor.CmdUnpause([]string{name}); err != nil {
			return fail(err)
		}
		return ok("VM " + name + " unpaused.")
	case "vm.delete", "vm.rm":
		if err := vm.RmCmd([]string{"-f", name}, vmCmds()); err != nil {
			return fail(err)
		}
		return ok("VM " + name + " deleted.")
	case "vm.resize":
		args := []string{}
		if n := payloadInt(cmd, "vcpus", "cpus"); n > 0 {
			args = append(args, "--cpus", strconv.Itoa(n))
		}
		if n := payloadInt(cmd, "memory_megabytes", "memory_mib"); n > 0 {
			args = append(args, "--memory", strconv.Itoa(n))
		}
		if len(args) == 0 {
			return fail(fmt.Errorf("vm.resize payload lacks vcpus and memory_megabytes"))
		}
		if err := vm.ResizeCmd(append(args, name)); err != nil {
			return fail(err)
		}
		return ok("VM " + name + " resized.")
	case "vm.snapshot":
		args := []string{}
		if label := payloadStr(cmd, "label", "snapshot", "name"); label != "" {
			args = append(args, "--label", label)
		}
		if err := snapshot.Group(append(append([]string{"create"}, args...), name), snapshotHooks()); err != nil {
			return fail(err)
		}
		return ok("Snapshot taken for VM " + name + ".")
	case "vm.restore":
		label := payloadStr(cmd, "label", "snapshot", "snapshot_label")
		if label == "" {
			return fail(fmt.Errorf("vm.restore payload lacks snapshot label"))
		}
		if err := snapshot.Group([]string{"restore", "--label", label, name}, snapshotHooks()); err != nil {
			return fail(err)
		}
		return ok("VM " + name + " restored from snapshot " + label + ".")
	case "vm.logs":
		logs, err := tailFile(vm.ConsolePath(name), 200)
		if err != nil {
			return fail(err)
		}
		return nodeagent.Result{OK: true, Detail: "Logs for VM " + name + ".", Logs: logs}
	case "vm.console":
		// No web console server runs on the node. Return the console
		// tail; Central shows it. console_url stays empty by design.
		logs, err := tailFile(vm.ConsolePath(name), 200)
		if err != nil {
			return fail(err)
		}
		return nodeagent.Result{OK: true, Detail: "Console tail for VM " + name + " (no console URL on node).", Logs: logs}
	case "vm.inspect":
		v, err := vm.Load(name)
		if err != nil {
			return fail(err)
		}
		b, _ := json.Marshal(v.RedactedCopy())
		return ok(string(b))
	case "vm.exec":
		argv := payloadArgv(cmd)
		if len(argv) == 0 {
			return fail(fmt.Errorf("vm.exec payload lacks command"))
		}
		out, err := captureStdout(func() error {
			return guestagent.CmdExec(append([]string{name}, argv...))
		})
		if err != nil {
			return nodeagent.Result{OK: false, Detail: err.Error(), Logs: out}
		}
		return nodeagent.Result{OK: true, Detail: "Exec in VM " + name + ".", Logs: out}
	case "vm.wait":
		return execVMWait(cmd, name)
	case "vm.rename":
		newName := payloadStr(cmd, "new_name", "name", "to", "rename_to")
		if newName == "" {
			return fail(fmt.Errorf("vm.rename payload lacks new_name"))
		}
		res := runCaptured("VM "+name+" renamed to "+newName+".", func() error {
			return vm.RenameCmd([]string{name, newName})
		})
		if res.OK {
			res.Data = map[string]any{"old_name": name, "name": newName}
		}
		return res
	case "vm.attach":
		return execVMAttach(cmd, name)
	case "vm.cp":
		return execVMCP(cmd, name)
	case "vm.stats":
		return execVMStats(name)
	case "vm.top":
		return execVMTop(name)
	case "vm.commit":
		ref := payloadStr(cmd, "image", "tag", "new_image", "ref", "name")
		if ref == "" {
			return fail(fmt.Errorf("vm.commit payload lacks image"))
		}
		res := runCaptured("VM "+name+" committed as image "+ref+".", func() error {
			return vm.CommitCmd([]string{name, ref})
		})
		if res.OK {
			res.Data = map[string]any{"name": name, "image": ref}
		}
		return res
	case "vm.debug":
		argv := payloadArgv(cmd)
		if len(argv) == 0 {
			argv = []string{"sh", "-c", "id; uname -a; uptime; df -h /; free -m 2>/dev/null || cat /proc/meminfo | head -3; ps aux 2>/dev/null | head -20 || ps"}
		}
		out, err := captureStdout(func() error {
			return guestagent.CmdExec(append([]string{name}, argv...))
		})
		if err != nil {
			return nodeagent.Result{OK: false, Detail: err.Error(), Logs: capLogs(out)}
		}
		return nodeagent.Result{OK: true, Detail: "Debug probe in VM " + name + ".", Logs: capLogs(out),
			Data: map[string]any{"name": name, "mode": "toolbox-exec", "command": argv}}
	case "image.build":
		return execImageBuild(cmd)
	case "image.save":
		return execImageSave(cmd, name)
	case "image.load":
		return execImageLoad(cmd)
	case "compose.up":
		return execCompose(cmd, "up")
	case "compose.down":
		return execCompose(cmd, "down")
	case "node.logs":
		return execNodeLogs(cmd)
	case "supervisor.status":
		return execSupervisorStatus(name)
	case "supervisor.action":
		return execSupervisorAction(cmd, name, "")
	case "supervisor.start", "supervisor.stop", "supervisor.restart",
		"supervisor.kill", "supervisor.pause", "supervisor.unpause":
		return execSupervisorAction(cmd, name, strings.TrimPrefix(cmd.Action, "supervisor."))
	case "node.drain":
		stopped := 0
		for _, v := range vm.List() {
			if v.State == "running" || v.State == "paused" {
				if err := supervisor.CmdStop([]string{v.Name}); err != nil {
					return fail(fmt.Errorf("drain stop %s: %w", v.Name, err))
				}
				stopped++
			}
		}
		return ok(fmt.Sprintf("Node drained; %d VM(s) stopped.", stopped))
	}
	return fail(fmt.Errorf("unsupported action %q on this node agent", cmd.Action))
}

func payloadStr(cmd nodeagent.Command, keys ...string) string {
	for _, k := range keys {
		if v, ok := cmd.Payload[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

func payloadInt(cmd nodeagent.Command, keys ...string) int {
	for _, k := range keys {
		switch v := cmd.Payload[k].(type) {
		case float64:
			return int(v)
		case int:
			return v
		case string:
			if n, err := strconv.Atoi(v); err == nil {
				return n
			}
		}
	}
	return 0
}

func payloadLabels(cmd nodeagent.Command) map[string]string {
	out := map[string]string{}
	if m, ok := cmd.Payload["labels"].(map[string]any); ok {
		for k, v := range m {
			if s, ok := v.(string); ok {
				out[k] = s
			}
		}
	}
	return out
}

func payloadArgv(cmd nodeagent.Command) []string {
	if arr, ok := cmd.Payload["command"].([]any); ok {
		var out []string
		for _, v := range arr {
			if s, ok := v.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	if s := payloadStr(cmd, "command", "cmd"); s != "" {
		return []string{"sh", "-c", s}
	}
	return nil
}

func tailFile(path string, lines int) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	parts := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(parts) > lines {
		parts = parts[len(parts)-lines:]
	}
	return strings.Join(parts, "\n"), nil
}

func captureStdout(fn func() error) (string, error) {
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		return "", err
	}
	os.Stdout = w
	done := make(chan string, 1)
	go func() {
		b, _ := readAllPipe(r)
		done <- b
	}()
	ferr := fn()
	w.Close()
	os.Stdout = old
	return <-done, ferr
}

func readAllPipe(r *os.File) (string, error) {
	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			sb.Write(buf[:n])
		}
		if err != nil {
			return sb.String(), nil
		}
	}
}

// vmCreateArgs builds run args from a Central vm.create payload.
// Deliberately NO egress/firewall/allow fields are read: the VM
// inherits its image's baked policy, and Central cannot widen it.
func vmCreateArgs(cmd nodeagent.Command, name, image string) []string {
	args := []string{"-d", "--name", name}
	if n := payloadInt(cmd, "vcpus", "cpus"); n > 0 {
		args = append(args, "--cpus", strconv.Itoa(n))
	}
	if n := payloadInt(cmd, "memory_megabytes", "memory_mib"); n > 0 {
		args = append(args, "--memory", strconv.Itoa(n))
	}
	if n := payloadInt(cmd, "disk_gigabytes", "disk_gb"); n > 0 {
		args = append(args, "--disk-size", strconv.Itoa(n)+"G")
	}
	if p := payloadStr(cmd, "project"); p != "" {
		args = append(args, "--label", "koto.io/project="+p)
	}
	for k, v := range payloadLabels(cmd) {
		args = append(args, "--label", k+"="+v)
	}
	return append(args, image)
}
