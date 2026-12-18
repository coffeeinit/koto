package guestagent

import (
	"archive/tar"
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/agentproto"
	"github.com/coffeeinit/koto/internal/vm"
)

// fakeAgent serves one vsock-style connection: it reads the CONNECT line,
// answers OK, then hands the JSON stream to handler.
func fakeAgent(t *testing.T, handler func(req agentproto.Msg, send func(agentproto.Msg))) *vm.KotoVM {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "vsock.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		br := bufio.NewReader(conn)
		if _, err := br.ReadString('\n'); err != nil {
			return
		}
		if _, err := conn.Write([]byte("OK 5000\n")); err != nil {
			return
		}
		var req agentproto.Msg
		if err := json.NewDecoder(br).Decode(&req); err != nil {
			return
		}
		enc := json.NewEncoder(conn)
		handler(req, func(m agentproto.Msg) { _ = enc.Encode(m) })
	}()
	return &vm.KotoVM{Name: "web", State: "running", VsockPath: sock}
}

func TestExecCapture(t *testing.T) {
	v := fakeAgent(t, func(req agentproto.Msg, send func(agentproto.Msg)) {
		if req.Op != "exec" || len(req.Argv) == 0 {
			send(agentproto.Msg{Type: "error", Message: "bad request"})
			return
		}
		send(agentproto.Msg{Type: "stdout", Data: base64.StdEncoding.EncodeToString([]byte("hi\n"))})
		send(agentproto.Msg{Type: "exit", Code: 3})
	})
	code, out, err := ExecCapture(v, []string{"true"}, nil, "")
	if err != nil || code != 3 || out != "hi\n" {
		t.Fatalf("ExecCapture = %d %q err=%v", code, out, err)
	}
}

func TestExecRejectsBadAgentMessages(t *testing.T) {
	v := fakeAgent(t, func(req agentproto.Msg, send func(agentproto.Msg)) {
		send(agentproto.Msg{Type: "stdout", Data: "!!!not-base64!!!"})
		send(agentproto.Msg{Type: "exit", Code: 0})
	})
	if _, _, err := ExecCapture(v, []string{"true"}, nil, ""); err == nil {
		t.Fatal("invalid base64 output must be an error, not silently dropped")
	}

	v = fakeAgent(t, func(req agentproto.Msg, send func(agentproto.Msg)) {
		send(agentproto.Msg{Type: "mystery"})
	})
	if _, err := Exec(v, []string{"true"}, nil, ""); err == nil {
		t.Fatal("unknown agent message type must be an error, not a hang")
	}
}

func TestCmdExecValidation(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	for _, rest := range [][]string{
		{"-e", "NOEQUALS", "web", "true"},
		{"-e", "=v", "web", "true"},
		{"-w", "relative", "web", "true"},
		{"web", "--"},
	} {
		if err := CmdExec(rest); err == nil {
			t.Errorf("CmdExec %v accepted", rest)
		}
	}
}

func TestAgentGroupUnknownVerb(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	err := AgentGroup([]string{"bogus", "missing-vm"})
	if err == nil || !strings.Contains(err.Error(), "unknown agent command") {
		t.Fatalf("unknown verb should be a usage error before VM lookup: %v", err)
	}
}

func tarOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExtractToRenameSemantics(t *testing.T) {
	dir := t.TempDir()
	// Single file to a non-directory destination gets that name.
	dst := filepath.Join(dir, "myhosts")
	if err := extractTo(bytes.NewReader(tarOf(t, map[string]string{"hosts": "127.0.0.1\n"})), dst); err != nil {
		t.Fatalf("extractTo rename: %v", err)
	}
	data, err := os.ReadFile(dst)
	if err != nil || string(data) != "127.0.0.1\n" {
		t.Fatalf("renamed file = %q err=%v", data, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "hosts")); !os.IsNotExist(err) {
		t.Fatal("guest basename must not also appear next to the renamed file")
	}
	// Trailing-slash destination is created and keeps guest names.
	sub := filepath.Join(dir, "newdir") + "/"
	if err := extractTo(bytes.NewReader(tarOf(t, map[string]string{"a.txt": "a", "b.txt": "b"})), sub); err != nil {
		t.Fatalf("extractTo dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "newdir", "a.txt")); err != nil {
		t.Fatalf("dir destination contents: %v", err)
	}
	// Multi-entry archive to a file destination is a clear error.
	if err := extractTo(bytes.NewReader(tarOf(t, map[string]string{"a.txt": "a", "b.txt": "b"})), filepath.Join(dir, "one")); err == nil {
		t.Fatal("multi-entry archive to file destination must fail")
	}
}

func TestSplitSide(t *testing.T) {
	if name, path, guest := splitSide("web:/etc/hosts"); !guest || name != "web" || path != "/etc/hosts" {
		t.Fatalf("guest side = %q %q %v", name, path, guest)
	}
	for _, s := range []string{"/etc/hosts", "./rel", "C:\\win", "web:relative"} {
		if _, _, guest := splitSide(s); guest {
			t.Errorf("splitSide(%q) treated as guest path", s)
		}
	}
}

func TestStatsPartialFailure(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KOTO_HOME", home)
	v := fakeAgent(t, func(req agentproto.Msg, send func(agentproto.Msg)) {
		send(agentproto.Msg{Type: "result", Stats: &agentproto.Stats{CPUPercent: 1.5, MemUsed: 1024, MemTotal: 2048}})
	})
	if err := os.MkdirAll(vm.Dir("web"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := vm.Save(v); err != nil {
		t.Fatal(err)
	}
	// One good VM (listed twice: deduped) and one missing: stats for the
	// good one are rendered and the failure is still reported.
	err := CmdStats([]string{"web", "web", "missing"})
	if err == nil {
		t.Fatal("expected error for missing vm")
	}
}
