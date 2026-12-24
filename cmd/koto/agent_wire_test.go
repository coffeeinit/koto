package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/nodeagent"
)

func wireVM(t *testing.T, home, name, state string) {
	t.Helper()
	dir := filepath.Join(home, "vms", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	rec := map[string]any{
		"Name": name, "State": state, "Image": "alpine:latest",
		"CPUs": 1, "MemoryMiB": 512, "Network": "none",
		"CreatedAt": "2026-12-19T00:00:00Z",
	}
	b, _ := json.Marshal(rec)
	if err := os.WriteFile(filepath.Join(dir, "vm.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "console.log"), []byte("boot line\nready\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "supervisor.log"), []byte("sup ready\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func wireCmd(action, target string, payload map[string]any) nodeagent.Command {
	if payload == nil {
		payload = map[string]any{}
	}
	return nodeagent.Command{ID: "cmd-1", Action: action, TargetID: target, Payload: payload}
}

func TestExecutorWaitRenameAttach(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KOTO_HOME", home)
	wireVM(t, home, "app-01", "created")

	res := agentExecutor(wireCmd("vm.wait", "app-01", map[string]any{"state": "Stopped", "timeout_seconds": float64(5)}))
	if !res.OK || res.Data["state"] != "created" {
		t.Fatalf("wait stopped: %+v", res)
	}
	res = agentExecutor(wireCmd("vm.wait", "app-01", map[string]any{"state": "running", "timeout_seconds": float64(1)}))
	if res.OK || !strings.Contains(res.Detail, "did not reach") {
		t.Fatalf("wait timeout: %+v", res)
	}
	res = agentExecutor(wireCmd("vm.wait", "app-01", map[string]any{"state": "bogus"}))
	if res.OK || !strings.Contains(res.Detail, "unknown target state") {
		t.Fatalf("wait bogus: %+v", res)
	}

	res = agentExecutor(wireCmd("vm.attach", "app-01", map[string]any{"tail": float64(10)}))
	if !res.OK || !strings.Contains(res.Logs, "ready") || res.Data["attach_mode"] != "console-tail" || res.Data["interactive"] != false {
		t.Fatalf("attach: %+v", res)
	}

	res = agentExecutor(wireCmd("vm.rename", "app-01", map[string]any{"new_name": "app-02"}))
	if !res.OK || res.Data["name"] != "app-02" {
		t.Fatalf("rename: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(home, "vms", "app-02", "vm.json")); err != nil {
		t.Fatalf("renamed record: %v", err)
	}
	res = agentExecutor(wireCmd("vm.rename", "app-02", nil))
	if res.OK || !strings.Contains(res.Detail, "new_name") {
		t.Fatalf("rename without new_name: %+v", res)
	}
}

func TestExecutorGuestOpsFailClearWhenStopped(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KOTO_HOME", home)
	wireVM(t, home, "app-01", "created")

	for _, action := range []string{"vm.stats", "vm.top", "vm.debug"} {
		res := agentExecutor(wireCmd(action, "app-01", nil))
		if res.OK || res.Detail == "" {
			t.Fatalf("%s on stopped VM must fail clear: %+v", action, res)
		}
	}
	res := agentExecutor(wireCmd("vm.cp", "app-01", map[string]any{
		"direction": "download", "guest_path": "/etc/hosts",
	}))
	if res.OK || !strings.Contains(res.Detail, "not running") {
		t.Fatalf("cp download stopped: %+v", res)
	}
	res = agentExecutor(wireCmd("vm.cp", "app-01", map[string]any{
		"direction": "upload", "guest_path": "/tmp/x.txt",
		"content_base64": base64.StdEncoding.EncodeToString([]byte("hi")),
	}))
	if res.OK || !strings.Contains(res.Detail, "not running") {
		t.Fatalf("cp upload stopped: %+v", res)
	}
}

func TestExecutorCPPayloadValidation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KOTO_HOME", home)
	wireVM(t, home, "app-01", "created")

	res := agentExecutor(wireCmd("vm.cp", "app-01", map[string]any{"direction": "upload", "guest_path": "relative.txt", "content_base64": "aGk="}))
	if res.OK || !strings.Contains(res.Detail, "absolute guest_path") {
		t.Fatalf("cp relative path: %+v", res)
	}
	res = agentExecutor(wireCmd("vm.cp", "app-01", map[string]any{"direction": "sideways", "guest_path": "/tmp/x"}))
	if res.OK || !strings.Contains(res.Detail, "unknown direction") {
		t.Fatalf("cp direction: %+v", res)
	}
	res = agentExecutor(wireCmd("vm.cp", "app-01", map[string]any{"direction": "upload", "guest_path": "/tmp/x", "content_base64": "!!!"}))
	if res.OK || !strings.Contains(res.Detail, "base64") {
		t.Fatalf("cp bad base64: %+v", res)
	}
	big := base64.StdEncoding.EncodeToString(make([]byte, cpMaxBytes+1))
	res = agentExecutor(wireCmd("vm.cp", "app-01", map[string]any{"direction": "upload", "guest_path": "/tmp/x", "content_base64": big}))
	if res.OK || !strings.Contains(res.Detail, "cap") {
		t.Fatalf("cp oversize: %+v", res.Detail)
	}
}

func TestExecutorImageAndComposeValidation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KOTO_HOME", home)
	wireVM(t, home, "app-01", "created")

	res := agentExecutor(wireCmd("image.save", "no-such-image:latest", nil))
	if res.OK || res.Detail == "" {
		t.Fatalf("image.save unknown: %+v", res)
	}
	res = agentExecutor(wireCmd("image.load", "", map[string]any{"content_base64": "!!!"}))
	if res.OK || !strings.Contains(res.Detail, "base64") {
		t.Fatalf("image.load bad base64: %+v", res)
	}
	res = agentExecutor(wireCmd("image.load", "", nil))
	if res.OK || !strings.Contains(res.Detail, "content_base64") {
		t.Fatalf("image.load empty: %+v", res)
	}
	res = agentExecutor(wireCmd("image.build", "", map[string]any{"context": filepath.Join(home, "no-such-dir"), "tag": "x:latest"}))
	if res.OK || res.Detail == "" {
		t.Fatalf("image.build missing context: %+v", res)
	}
	res = agentExecutor(wireCmd("compose.up", "", map[string]any{"project": "demo"}))
	if res.OK || !strings.Contains(res.Detail, "compose_yaml") {
		t.Fatalf("compose.up without file: %+v", res)
	}
	res = agentExecutor(wireCmd("compose.down", "", nil))
	if res.OK || !strings.Contains(res.Detail, "project") {
		t.Fatalf("compose.down without project: %+v", res)
	}
	res = agentExecutor(wireCmd("vm.commit", "app-01", nil))
	if res.OK || !strings.Contains(res.Detail, "lacks image") {
		t.Fatalf("vm.commit without image: %+v", res)
	}
}

func TestExecutorNodeLogsAndSupervisor(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KOTO_HOME", home)
	wireVM(t, home, "app-01", "created")
	if err := os.WriteFile(filepath.Join(home, "events.log"), []byte("event one\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	res := agentExecutor(wireCmd("node.logs", "node-1", map[string]any{"tail": float64(50)}))
	if !res.OK || !strings.Contains(res.Logs, "[events] event one") || !strings.Contains(res.Logs, "[vm:app-01 supervisor] sup ready") {
		t.Fatalf("node.logs: %+v", res)
	}
	res = agentExecutor(wireCmd("supervisor.status", "app-01", nil))
	if !res.OK {
		t.Fatalf("supervisor.status: %+v", res)
	}
	row, ok := res.Data["vm"].(map[string]any)
	if !ok || row["name"] != "app-01" || row["supervisor_alive"] != false {
		t.Fatalf("supervisor row: %+v", res.Data)
	}
	res = agentExecutor(wireCmd("supervisor.status", "", nil))
	if !res.OK {
		t.Fatalf("supervisor.status all: %+v", res)
	}
	res = agentExecutor(wireCmd("supervisor.action", "app-01", map[string]any{"action": "explode"}))
	if res.OK || !strings.Contains(res.Detail, "unknown verb") {
		t.Fatalf("supervisor.action bad verb: %+v", res)
	}
	res = agentExecutor(wireCmd("bogus.action", "app-01", nil))
	if res.OK || !strings.Contains(res.Detail, "unsupported action") {
		t.Fatalf("unknown action: %+v", res)
	}
}

func TestExecutorImageSaveLoadCommitRoundTrip(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KOTO_HOME", home)
	wireVM(t, home, "app-01", "created")
	// Digest must be the real rootfs sha256: load refuses tampered archives.
	img := &image.Image{Name: "alpine", Tag: "latest", ID: "c1fa187b5668", Digest: "sha256:c1fa187b5668e3b036f667ee87377031a665f5a46ae27a473e9940627616802d", Created: "2026-12-19T00:00:00Z"}
	if err := os.MkdirAll(img.Dir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(img.Rootfs(), []byte("fake-rootfs"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := image.SaveImage(img); err != nil {
		t.Fatal(err)
	}

	res := agentExecutor(wireCmd("vm.commit", "app-01", map[string]any{"image": "committed:latest"}))
	if !res.OK || res.Data["image"] != "committed:latest" {
		t.Fatalf("vm.commit: %+v", res)
	}

	res = agentExecutor(wireCmd("image.save", "alpine:latest", nil))
	if !res.OK || res.ContentBase64 == "" {
		t.Fatalf("image.save: %+v", res)
	}
	saved := res.ContentBase64
	if err := os.RemoveAll(img.Dir()); err != nil {
		t.Fatal(err)
	}
	res = agentExecutor(wireCmd("image.load", "", map[string]any{"content_base64": saved}))
	if !res.OK {
		t.Fatalf("image.load: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(img.Dir(), "image.json")); err != nil {
		t.Fatalf("loaded image record: %v", err)
	}
}

func TestExecutorComposeDownInline(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KOTO_HOME", home)
	yaml := "name: demo\nservices:\n  web:\n    image: alpine:latest\n"
	res := agentExecutor(wireCmd("compose.down", "", map[string]any{"compose_yaml": yaml, "project": "demo"}))
	if !res.OK {
		t.Fatalf("compose.down inline: %+v", res)
	}
	res = agentExecutor(wireCmd("compose.up", "", map[string]any{"compose_yaml": "not: [valid", "project": "demo"}))
	if res.OK || res.Detail == "" {
		t.Fatalf("compose.up bad yaml must fail clear: %+v", res)
	}
}

func TestVMCreateArgsCannotWidenPolicy(t *testing.T) {
	cmd := wireCmd("vm.create", "agent-1", map[string]any{
		"image": "python-pypi:latest", "vcpus": 2,
		"egress": "nat", "allow_out": []any{"crates.io:443"},
		"firewall_widen": true,
	})
	args := vmCreateArgs(cmd, "agent-1", "python-pypi:latest")
	joined := strings.Join(args, " ")
	for _, bad := range []string{"nat", "crates", "widen", "allow"} {
		if strings.Contains(joined, bad) {
			t.Fatalf("vm.create args leak policy widening %q: %v", bad, args)
		}
	}
}
