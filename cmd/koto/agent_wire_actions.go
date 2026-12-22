package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/compose"
	"github.com/coffeeinit/koto/internal/guestagent"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/nodeagent"
	"github.com/coffeeinit/koto/internal/supervisor"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
)

// Payload caps for Central command bodies. A larger payload fails
// with a clear result; it never truncates silently.
const (
	cpMaxBytes      = 8 << 20  // vm.cp content, each direction
	imageMaxBytes   = 16 << 20 // image.save / image.load content
	composeMaxBytes = 1 << 20  // inline compose file content
	logsMaxBytes    = 256 << 10
)

func payloadBool(cmd nodeagent.Command, keys ...string) bool {
	for _, k := range keys {
		switch v := cmd.Payload[k].(type) {
		case bool:
			return v
		case string:
			if b, err := strconv.ParseBool(v); err == nil {
				return b
			}
		}
	}
	return false
}

func payloadStrs(cmd nodeagent.Command, keys ...string) []string {
	for _, k := range keys {
		if arr, ok := cmd.Payload[k].([]any); ok {
			var out []string
			for _, v := range arr {
				if s, ok := v.(string); ok && s != "" {
					out = append(out, s)
				}
			}
			return out
		}
		if s := payloadStr(cmd, k); s != "" {
			return []string{s}
		}
	}
	return nil
}

func capLogs(s string) string {
	if len(s) > logsMaxBytes {
		return s[len(s)-logsMaxBytes:]
	}
	return s
}

// runCaptured runs one CLI operation and packs stdout into Logs.
func runCaptured(detail string, fn func() error) nodeagent.Result {
	out, err := captureStdout(fn)
	if err != nil {
		return nodeagent.Result{OK: false, Detail: err.Error(), Logs: capLogs(out)}
	}
	return nodeagent.Result{OK: true, Detail: detail, Logs: capLogs(out)}
}

// --- vm.wait -------------------------------------------------------

// normalizeVMState maps Central status spellings to local states.
// "stopped" matches created or exited; it returns both via a set.
func normalizeVMState(s string) map[string]bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "running":
		return map[string]bool{"running": true}
	case "paused":
		return map[string]bool{"paused": true}
	case "created":
		return map[string]bool{"created": true}
	case "exited", "exit", "finished":
		return map[string]bool{"exited": true}
	case "stopped", "stop":
		return map[string]bool{"created": true, "exited": true}
	}
	return nil
}

func execVMWait(cmd nodeagent.Command, name string) nodeagent.Result {
	wantRaw := payloadStr(cmd, "state", "target_state", "want", "status", "condition")
	if wantRaw == "" {
		wantRaw = "exited"
	}
	want := normalizeVMState(wantRaw)
	if want == nil {
		return nodeagent.Result{OK: false, Detail: fmt.Sprintf("vm.wait: unknown target state %q (want running|paused|created|exited|stopped)", wantRaw)}
	}
	timeout := payloadInt(cmd, "timeout_seconds", "timeout")
	if timeout <= 0 {
		timeout = 120
	}
	if timeout > 900 {
		timeout = 900
	}
	deadline := time.Now().Add(time.Duration(timeout) * time.Second)
	for {
		v, err := vm.Load(name)
		if err != nil {
			return nodeagent.Result{OK: false, Detail: err.Error()}
		}
		if want[v.State] {
			data := map[string]any{"name": name, "state": v.State}
			if v.ExitCode != nil {
				data["exit_code"] = *v.ExitCode
			}
			return nodeagent.Result{OK: true, Detail: fmt.Sprintf("VM %s is %s.", name, v.State), Data: data}
		}
		if v.State == "exited" {
			return nodeagent.Result{OK: false, Detail: fmt.Sprintf("vm %s exited before reaching %s", name, wantRaw),
				Data: map[string]any{"name": name, "state": v.State}}
		}
		if time.Now().After(deadline) {
			return nodeagent.Result{OK: false, Detail: fmt.Sprintf("vm %s did not reach %s within %ds (state %s)", name, wantRaw, timeout, v.State),
				Data: map[string]any{"name": name, "state": v.State}}
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// --- vm.attach -----------------------------------------------------

func execVMAttach(cmd nodeagent.Command, name string) nodeagent.Result {
	v, err := vm.Load(name)
	if err != nil {
		return nodeagent.Result{OK: false, Detail: err.Error()}
	}
	tail := payloadInt(cmd, "tail", "tail_lines", "lines")
	if tail <= 0 {
		tail = 200
	}
	if tail > 1000 {
		tail = 1000
	}
	// No interactive console session exists over the command wire.
	// The result holds the console tail plus session detail.
	logs, _ := tailFile(vm.ConsolePath(name), tail)
	return nodeagent.Result{
		OK:     true,
		Detail: fmt.Sprintf("Console tail for VM %s (no interactive attach over the command wire).", name),
		Logs:   capLogs(logs),
		Data: map[string]any{
			"name": v.Name, "state": v.State, "image": v.Image, "ip": v.IP,
			"pid": v.PID, "fc_pid": v.FCPID, "started_at": v.StartedAt,
			"console_path": vm.ConsolePath(name), "api_path": vm.APIPath(name),
			"vsock_path": vm.VsockPathOf(v), "supervisor_log_path": vm.SupLogPath(name),
			"attach_mode": "console-tail", "interactive": false, "tail_lines": tail,
		},
	}
}

// --- vm.cp ---------------------------------------------------------

func decodeCapped(b64 string, capBytes int, what string) ([]byte, error) {
	if b64 == "" {
		return nil, fmt.Errorf("%s payload lacks content_base64", what)
	}
	if len(b64) > base64.StdEncoding.EncodedLen(capBytes)+4 {
		return nil, fmt.Errorf("%s content exceeds the %d byte cap", what, capBytes)
	}
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, fmt.Errorf("%s content_base64 is not valid base64: %v", what, err)
	}
	if len(data) > capBytes {
		return nil, fmt.Errorf("%s content is %d bytes; the cap is %d bytes", what, len(data), capBytes)
	}
	return data, nil
}

func execVMCP(cmd nodeagent.Command, name string) nodeagent.Result {
	fail := func(err error) nodeagent.Result {
		return nodeagent.Result{OK: false, Detail: err.Error()}
	}
	direction := strings.ToLower(payloadStr(cmd, "direction", "mode"))
	guestPath := payloadStr(cmd, "guest_path", "path", "destination", "dest", "source", "src", "target_path")
	if guestPath == "" || !strings.HasPrefix(guestPath, "/") {
		return fail(fmt.Errorf("vm.cp payload needs an absolute guest_path"))
	}
	if direction == "" {
		// Content present means upload; no content means download.
		if payloadStr(cmd, "content_base64", "data_base64", "content") != "" {
			direction = "upload"
		} else {
			direction = "download"
		}
	}
	switch direction {
	case "upload", "in", "to_guest", "to-guest", "put":
		data, err := decodeCapped(payloadStr(cmd, "content_base64", "data_base64", "content"), cpMaxBytes, "vm.cp upload")
		if err != nil {
			return fail(err)
		}
		// With filename set, guest_path is the destination folder.
		// Without it, guest_path is the full destination file path.
		filename := payloadStr(cmd, "filename", "file_name")
		guestDir := guestPath
		if filename == "" {
			guestDir = path.Dir(guestPath)
			filename = path.Base(guestPath)
		}
		filename = filepath.Base(filename)
		if filename == "." || filename == "/" || filename == "" {
			return fail(fmt.Errorf("vm.cp upload needs a filename"))
		}
		dir, err := os.MkdirTemp("", "koto-agent-cp-")
		if err != nil {
			return fail(err)
		}
		defer os.RemoveAll(dir)
		local := filepath.Join(dir, filename)
		if err := os.WriteFile(local, data, 0o600); err != nil {
			return fail(err)
		}
		if err := guestagent.CmdCP([]string{local, name + ":" + guestDir}); err != nil {
			return fail(err)
		}
		final := path.Join(guestDir, filename)
		return nodeagent.Result{OK: true, Detail: fmt.Sprintf("Uploaded %d bytes to VM %s at %s.", len(data), name, final),
			Data: map[string]any{"name": name, "direction": "upload", "guest_path": final, "filename": filename, "size_bytes": len(data)}}
	case "download", "out", "from_guest", "from-guest", "get":
		dir, err := os.MkdirTemp("", "koto-agent-cp-")
		if err != nil {
			return fail(err)
		}
		defer os.RemoveAll(dir)
		local := filepath.Join(dir, "download")
		if err := guestagent.CmdCP([]string{name + ":" + guestPath, local}); err != nil {
			return fail(err)
		}
		st, err := os.Stat(local)
		if err != nil {
			return fail(err)
		}
		if st.IsDir() {
			return fail(fmt.Errorf("vm.cp download of a folder is not supported over the command wire; name one file"))
		}
		if st.Size() > cpMaxBytes {
			return fail(fmt.Errorf("vm.cp download is %d bytes; the cap is %d bytes", st.Size(), cpMaxBytes))
		}
		data, err := os.ReadFile(local)
		if err != nil {
			return fail(err)
		}
		encoded := base64.StdEncoding.EncodeToString(data)
		return nodeagent.Result{OK: true, Detail: fmt.Sprintf("Downloaded %d bytes from VM %s at %s.", len(data), name, guestPath),
			ContentBase64: encoded,
			Data: map[string]any{"name": name, "direction": "download", "guest_path": guestPath,
				"filename": path.Base(guestPath), "size_bytes": len(data), "content_base64": encoded}}
	}
	return fail(fmt.Errorf("vm.cp: unknown direction %q (want upload|download)", direction))
}

// --- vm.stats / vm.top ---------------------------------------------

func execVMStats(name string) nodeagent.Result {
	out, err := captureStdout(func() error {
		return guestagent.CmdStats([]string{"--json", name})
	})
	if err != nil {
		return nodeagent.Result{OK: false, Detail: err.Error(), Logs: capLogs(out)}
	}
	res := nodeagent.Result{OK: true, Detail: "Stats for VM " + name + ".", Logs: capLogs(out)}
	var rows []map[string]any
	if json.Unmarshal([]byte(out), &rows) == nil && len(rows) > 0 {
		res.Data = rows[0]
	}
	return res
}

func execVMTop(name string) nodeagent.Result {
	out, err := captureStdout(func() error {
		return guestagent.CmdTop([]string{name})
	})
	if err != nil {
		return nodeagent.Result{OK: false, Detail: err.Error(), Logs: capLogs(out)}
	}
	procs := 0
	if lines := strings.Split(strings.TrimSpace(out), "\n"); len(lines) > 1 {
		procs = len(lines) - 1
	}
	return nodeagent.Result{OK: true, Detail: "Top for VM " + name + ".", Logs: capLogs(out),
		Data: map[string]any{"name": name, "process_count": procs}}
}

// --- image.build / image.save / image.load -------------------------

func execImageBuild(cmd nodeagent.Command) nodeagent.Result {
	contextDir := payloadStr(cmd, "context", "path", "dir", "context_dir")
	if contextDir == "" {
		contextDir = "."
	}
	args := []string{}
	if tag := payloadStr(cmd, "tag", "image", "name", "ref"); tag != "" {
		args = append(args, "-t", tag)
	}
	if f := payloadStr(cmd, "file", "koto_yml", "dockerfile"); f != "" {
		args = append(args, "-f", f)
	}
	if payloadBool(cmd, "no_cache", "no-cache") {
		args = append(args, "--no-cache")
	}
	for k, v := range payloadLabels(cmd) {
		args = append(args, "--label", k+"="+v)
	}
	args = append(args, contextDir)
	return runCaptured("Image built from "+contextDir+".", func() error {
		return image.BuildGroup(args)
	})
}

func execImageSave(cmd nodeagent.Command, target string) nodeagent.Result {
	ref := payloadStr(cmd, "image", "ref", "name")
	if ref == "" {
		ref = target
	}
	if ref == "" {
		return nodeagent.Result{OK: false, Detail: "image.save payload lacks image"}
	}
	format := payloadStr(cmd, "format")
	outputPath := payloadStr(cmd, "output_path", "path", "output")
	if outputPath != "" {
		args := []string{"-o", outputPath}
		if format != "" {
			args = append(args, "--format", format)
		}
		args = append(args, ref)
		res := runCaptured("Image "+ref+" saved to "+outputPath+".", func() error {
			return image.SaveCmd(args)
		})
		if res.OK {
			var size int64
			if st, err := os.Stat(outputPath); err == nil {
				size = st.Size()
			}
			res.Data = map[string]any{"image": ref, "output_path": outputPath, "size_bytes": size}
		}
		return res
	}
	dir, err := os.MkdirTemp("", "koto-agent-save-")
	if err != nil {
		return nodeagent.Result{OK: false, Detail: err.Error()}
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, "image.tar")
	args := []string{"-o", tmp}
	if format != "" {
		args = append(args, "--format", format)
	}
	args = append(args, ref)
	out, err := captureStdout(func() error { return image.SaveCmd(args) })
	if err != nil {
		return nodeagent.Result{OK: false, Detail: err.Error(), Logs: capLogs(out)}
	}
	st, err := os.Stat(tmp)
	if err != nil {
		return nodeagent.Result{OK: false, Detail: err.Error()}
	}
	if st.Size() > imageMaxBytes {
		return nodeagent.Result{OK: false, Logs: capLogs(out),
			Detail: fmt.Sprintf("image.save archive is %d bytes; the command wire cap is %d bytes. Send output_path to save on the node.", st.Size(), imageMaxBytes),
			Data:   map[string]any{"image": ref, "size_bytes": st.Size()}}
	}
	data, err := os.ReadFile(tmp)
	if err != nil {
		return nodeagent.Result{OK: false, Detail: err.Error()}
	}
	encoded := base64.StdEncoding.EncodeToString(data)
	return nodeagent.Result{OK: true, Detail: "Image " + ref + " saved.", Logs: capLogs(out),
		ContentBase64: encoded,
		Data:          map[string]any{"image": ref, "size_bytes": len(data), "content_base64": encoded}}
}

func execImageLoad(cmd nodeagent.Command) nodeagent.Result {
	if p := payloadStr(cmd, "path", "input_path", "file"); p != "" {
		return runCaptured("Image loaded from "+p+".", func() error {
			return image.LoadCmd([]string{p})
		})
	}
	data, err := decodeCapped(payloadStr(cmd, "content_base64", "data_base64", "content"), imageMaxBytes, "image.load")
	if err != nil {
		return nodeagent.Result{OK: false, Detail: err.Error() + ". Send path to load a file that rests on the node."}
	}
	dir, err := os.MkdirTemp("", "koto-agent-load-")
	if err != nil {
		return nodeagent.Result{OK: false, Detail: err.Error()}
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, "image.tar")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return nodeagent.Result{OK: false, Detail: err.Error()}
	}
	return runCaptured("Image loaded.", func() error {
		return image.LoadCmd([]string{tmp})
	})
}

// --- compose.up / compose.down -------------------------------------

func execCompose(cmd nodeagent.Command, verb string) nodeagent.Result {
	file := payloadStr(cmd, "file", "compose_file", "path")
	project := payloadStr(cmd, "project", "project_name", "name")
	if project == "" && cmd.TargetType == "project" {
		project = cmd.TargetID
	}
	content := payloadStr(cmd, "compose_yaml", "compose_yml", "content", "yaml")
	if content != "" {
		if len(content) > composeMaxBytes {
			return nodeagent.Result{OK: false, Detail: fmt.Sprintf("compose file content is %d bytes; the cap is %d bytes", len(content), composeMaxBytes)}
		}
		dir, err := os.MkdirTemp("", "koto-agent-compose-")
		if err != nil {
			return nodeagent.Result{OK: false, Detail: err.Error()}
		}
		defer os.RemoveAll(dir)
		file = filepath.Join(dir, "compose.yaml")
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			return nodeagent.Result{OK: false, Detail: err.Error()}
		}
	}
	if verb == "up" && file == "" {
		return nodeagent.Result{OK: false, Detail: "compose.up payload needs compose_yaml content or a file path on the node"}
	}
	if verb == "down" && file == "" && project == "" {
		return nodeagent.Result{OK: false, Detail: "compose.down payload needs a project, compose_yaml content, or a file path on the node"}
	}
	args := []string{verb}
	if file != "" {
		args = append(args, "-f", file)
	}
	if project != "" {
		args = append(args, "-p", project)
	}
	if verb == "down" && payloadBool(cmd, "volumes", "remove_volumes") {
		args = append(args, "-v")
	}
	if verb == "up" {
		args = append(args, payloadStrs(cmd, "services", "service")...)
	}
	res := runCaptured("Compose "+verb+" done.", func() error {
		return compose.Group(args, vmCmds())
	})
	if res.OK {
		res.Data = map[string]any{"project": project}
	}
	return res
}

// --- node.logs -----------------------------------------------------

func execNodeLogs(cmd nodeagent.Command) nodeagent.Result {
	tail := payloadInt(cmd, "tail", "tail_lines", "lines")
	if tail <= 0 {
		tail = 200
	}
	if tail > nodeagent.LogTailMaxLines {
		tail = nodeagent.LogTailMaxLines
	}
	lines := nodeagent.NodeLogLines(tail)
	return nodeagent.Result{OK: true, Detail: fmt.Sprintf("Node log tail (%d lines).", len(lines)),
		Logs: capLogs(strings.Join(lines, "\n")),
		Data: map[string]any{"line_count": len(lines), "tail": tail}}
}

// --- supervisor status / action ------------------------------------
// No supervisor status command exists in the CLI. Status derives
// from VM records and process presence. Action maps to the existing
// lifecycle commands.

func supervisorRow(v *vm.KotoVM) map[string]any {
	return map[string]any{
		"name": v.Name, "state": v.State, "image": v.Image,
		"pid": v.PID, "fc_pid": v.FCPID,
		"supervisor_alive":    util.PidMatches(v.PID, "supervisor", v.Name),
		"firecracker_alive":   util.PidAlive(v.FCPID),
		"started_at":          v.StartedAt,
		"supervisor_log_path": vm.SupLogPath(v.Name),
	}
}

func execSupervisorStatus(name string) nodeagent.Result {
	if name != "" {
		v, err := vm.Load(name)
		if err != nil {
			return nodeagent.Result{OK: false, Detail: err.Error()}
		}
		return nodeagent.Result{OK: true, Detail: "Supervisor status for VM " + name + ".",
			Data: map[string]any{"vm": supervisorRow(v)}}
	}
	rows := []map[string]any{}
	for _, v := range vm.List() {
		rows = append(rows, supervisorRow(v))
	}
	return nodeagent.Result{OK: true, Detail: fmt.Sprintf("Supervisor status for %d VM(s).", len(rows)),
		Data: map[string]any{"vms": rows}}
}

func execSupervisorAction(cmd nodeagent.Command, name, verb string) nodeagent.Result {
	if verb == "" {
		verb = strings.ToLower(payloadStr(cmd, "action", "verb", "operation"))
	}
	if name == "" {
		return nodeagent.Result{OK: false, Detail: "supervisor.action needs a target VM"}
	}
	var fn func([]string) error
	switch verb {
	case "start":
		fn = supervisor.CmdStart
	case "stop":
		fn = supervisor.CmdStop
	case "restart":
		fn = supervisor.CmdRestart
	case "kill":
		fn = supervisor.CmdKill
	case "pause":
		fn = supervisor.CmdPause
	case "unpause":
		fn = supervisor.CmdUnpause
	default:
		return nodeagent.Result{OK: false, Detail: fmt.Sprintf("supervisor.action: unknown verb %q (want start|stop|restart|kill|pause|unpause)", verb)}
	}
	if err := fn([]string{name}); err != nil {
		return nodeagent.Result{OK: false, Detail: err.Error()}
	}
	return nodeagent.Result{OK: true, Detail: fmt.Sprintf("Supervisor %s done for VM %s.", verb, name),
		Data: map[string]any{"name": name, "verb": verb}}
}
