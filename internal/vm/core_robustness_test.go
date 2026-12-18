package vm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/network"
)

// writeRecord saves a VM record under the current KOTO_HOME.
func writeRecord(t *testing.T, v *KotoVM) {
	t.Helper()
	if err := os.MkdirAll(Dir(v.Name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Save(v); err != nil {
		t.Fatal(err)
	}
}

func TestLoadCorruptVsNotFound(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())

	if _, err := Load("ghost"); errs.CodeOf(err) != errs.ExitNotFound {
		t.Fatalf("missing vm: code=%d err=%v", errs.CodeOf(err), err)
	}
	if err := os.MkdirAll(Dir("broken"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(JSONPath("broken"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load("broken")
	if err == nil || errs.CodeOf(err) == errs.ExitNotFound || !strings.Contains(err.Error(), "corrupt") {
		t.Fatalf("corrupt vm must not read as not-found: %v", err)
	}
	// A record naming a different VM than its folder is corrupt too, and
	// must not show up in List (acting on it would touch the wrong folder).
	writeRecord(t, &KotoVM{Name: "other", State: "exited"})
	if err := os.Rename(Dir("other"), Dir("alias")); err != nil {
		t.Fatal(err)
	}
	if _, err := Load("alias"); err == nil || !strings.Contains(err.Error(), "corrupt") {
		t.Fatalf("name-mismatched record: %v", err)
	}
	for _, v := range List() {
		if v.Name == "other" || v.Name == "alias" || v.Name == "broken" {
			t.Fatalf("List exposed corrupt record %q", v.Name)
		}
	}
}

func TestRmContinuesPastErrorsAndDedupes(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	writeRecord(t, &KotoVM{Name: "a", State: "exited", Network: "none"})
	writeRecord(t, &KotoVM{Name: "b", State: "exited", Network: "none"})
	writeRecord(t, &KotoVM{Name: "keep", State: "exited", Network: "none", Protected: true})

	err := RmCmd([]string{"-f", "a", "missing", "a", "keep", "b"}, Cmds{})
	if err == nil {
		t.Fatal("expected an error for missing/protected")
	}
	for _, gone := range []string{"a", "b"} {
		if _, err := Load(gone); errs.CodeOf(err) != errs.ExitNotFound {
			t.Fatalf("vm %s should be removed despite sibling errors: %v", gone, err)
		}
	}
	if _, err := Load("keep"); err != nil {
		t.Fatalf("protected vm must survive: %v", err)
	}
}

func TestRmForceStillRunningRefuses(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	old := rmKillWait
	rmKillWait = 150 * time.Millisecond
	defer func() { rmKillWait = old }()
	writeRecord(t, &KotoVM{Name: "web", State: "running", Network: "none", PID: fakeSupervisor(t, "web")})

	killed := false
	err := RmCmd([]string{"-f", "web"}, Cmds{ForceKill: func(v *KotoVM) { killed = true }})
	if err == nil || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("expected still-running refusal, got %v", err)
	}
	if !killed {
		t.Fatal("ForceKill was not called")
	}
	if _, err := Load("web"); err != nil {
		t.Fatalf("folder must not be deleted under a live supervisor: %v", err)
	}
}

func TestRmRunningWithoutForce(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	writeRecord(t, &KotoVM{Name: "web", State: "running", Network: "none", PID: fakeSupervisor(t, "web")})
	if err := RmCmd([]string{"web"}, Cmds{}); err == nil {
		t.Fatal("running vm without -f must be refused")
	}
}

func TestRenameGuards(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	writeRecord(t, &KotoVM{Name: "web", State: "exited", Network: "none"})
	if err := RenameCmd([]string{"web", "web"}); err == nil {
		t.Fatal("rename to same name must fail clearly")
	}
	// An orphan folder (no vm.json) still blocks the target name.
	if err := os.MkdirAll(Dir("taken"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := RenameCmd([]string{"web", "taken"}); err == nil {
		t.Fatal("rename onto existing folder must fail")
	}
	if err := RenameCmd([]string{"web", "web2"}); err != nil {
		t.Fatalf("rename: %v", err)
	}
	v, err := Load("web2")
	if err != nil || v.Name != "web2" {
		t.Fatalf("renamed record: %+v err=%v", v, err)
	}
}

func TestPortPublishBindIPConflicts(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	writeRecord(t, &KotoVM{Name: "a", State: "exited", Network: "none",
		Ports: []network.PortMap{{HostIP: "127.0.0.1", Host: 8080, Guest: 80, Proto: "tcp"}}})
	writeRecord(t, &KotoVM{Name: "b", State: "exited", Network: "none"})

	// Same host port on a different bind IP is fine.
	if err := PortGroup([]string{"publish", "b", "127.0.0.2:8080:80"}); err != nil {
		t.Fatalf("publish on other bind IP: %v", err)
	}
	// Wildcard and same-IP publishes conflict.
	if err := PortGroup([]string{"publish", "b", "8080:81"}); err == nil {
		t.Fatal("wildcard publish over bound ports must conflict")
	}
	if err := PortGroup([]string{"publish", "b", "127.0.0.1:8080:81"}); err == nil {
		t.Fatal("same bind IP publish must conflict")
	}
	// Ambiguous ID needs the bind IP form; that form resolves.
	if _, _, _, err := findPort("8080/tcp"); err == nil {
		t.Fatal("8080/tcp should be ambiguous across bind IPs")
	}
	v, p, _, err := findPort("127.0.0.2:8080/tcp")
	if err != nil || v.Name != "b" || p.HostIP != "127.0.0.2" {
		t.Fatalf("findPort bind-IP form: %v %+v err=%v", v, p, err)
	}
	// Update b's port onto a's endpoint conflicts; to a free port works.
	if err := PortGroup([]string{"update", "127.0.0.2:8080/tcp", "127.0.0.1:8080:80"}); err == nil {
		t.Fatal("update onto a published endpoint must conflict")
	}
	if err := PortGroup([]string{"update", "127.0.0.2:8080/tcp", "127.0.0.2:9090:90"}); err != nil {
		t.Fatalf("update to free endpoint: %v", err)
	}
	// rm by bind-IP ID.
	if err := PortGroup([]string{"rm", "127.0.0.2:9090/tcp"}); err != nil {
		t.Fatalf("port rm: %v", err)
	}
	if v, _ := Load("b"); len(v.Ports) != 0 {
		t.Fatalf("b ports after rm: %+v", v.Ports)
	}
	// Spec form: `koto port NAME` / `port ls NAME` list one VM's ports.
	if err := PortGroup([]string{"b"}); err != nil {
		t.Fatalf("bare port NAME: %v", err)
	}
	if err := PortGroup([]string{"ls", "b"}); err != nil {
		t.Fatalf("port ls NAME: %v", err)
	}
	if err := PortGroup([]string{"ls", "a", "b"}); err == nil {
		t.Fatal("port ls with two arguments must be a usage error")
	}
}

func TestLogsTailValidationAndFollowExit(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	writeRecord(t, &KotoVM{Name: "web", State: "exited", Network: "none"})
	if err := os.WriteFile(ConsolePath("web"), []byte("one\ntwo-no-newline"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := LogsCmd([]string{"--tail", "-1", "web"}); err == nil {
		t.Fatal("negative --tail must be a usage error, not 'all'")
	}
	if err := LogsCmd([]string{"--tail", "x", "web"}); err == nil {
		t.Fatal("non-numeric --tail must be a usage error")
	}
	// Follow on an exited VM with a partial final line must return.
	done := make(chan error, 1)
	go func() { done <- LogsCmd([]string{"-f", "web"}) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("logs -f on exited vm: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("logs -f hung on exited vm with partial final line")
	}
}

func TestRunFlagValidationBeforeImage(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	// None of these may reach image resolution/pull for a bogus image.
	for _, rest := range [][]string{
		{"--stop-timeout", "-1", "no-such-image-xyz"},
		{"--jailer-uid", "-5", "no-such-image-xyz"},
		{"--cpus", "65", "no-such-image-xyz"},
		{"--workdir", "relative", "no-such-image-xyz"},
		{"--dns", "not-an-ip", "no-such-image-xyz"},
		{"-e", "NOEQUALS", "no-such-image-xyz"},
		{"-p", "8080:80/bogus", "no-such-image-xyz"},
		{"--entrypoint", "  ", "no-such-image-xyz"},
	} {
		err := RunCmd(rest, true, Cmds{})
		if err == nil || errs.CodeOf(err) != errs.ExitUsage {
			t.Errorf("RunCmd %v: want usage error, got %v", rest, err)
		}
	}
}

func TestParseMountTmpfsEnvFile(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	if _, err := ParseTmpfs("/run:size=1m,mode=999"); err == nil {
		t.Fatal("non-octal tmpfs mode accepted")
	}
	if _, err := ParseTmpfs("/run:size=1m,mode=1777"); err != nil {
		t.Fatalf("valid tmpfs: %v", err)
	}
	dir := t.TempDir()
	if _, err := ParseMount(dir + ":/a/../b"); err == nil {
		t.Fatal("unclean mount destination accepted")
	}
	if _, err := ParseMount(dir + ":/data:ro"); err != nil {
		t.Fatalf("valid mount: %v", err)
	}
	envPath := filepath.Join(dir, "env")
	if err := os.WriteFile(envPath, []byte("# c\nexport A=1\nB=2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env, err := readEnvFile(envPath)
	if err != nil || len(env) != 2 || env[0] != "A=1" {
		t.Fatalf("readEnvFile = %v err=%v", env, err)
	}
	if err := os.WriteFile(envPath, []byte("=novalue\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readEnvFile(envPath); err == nil {
		t.Fatal("env line with empty key accepted")
	}
}

func TestCreateEmptyDistinctIPs(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	if err := createEmpty("one"); err != nil {
		t.Fatalf("createEmpty one: %v", err)
	}
	if err := createEmpty("two"); err != nil {
		t.Fatalf("createEmpty two: %v", err)
	}
	if err := createEmpty("one"); err == nil {
		t.Fatal("duplicate createEmpty must fail")
	}
	a, _ := Load("one")
	b, _ := Load("two")
	if a.IP == "" || a.IP == b.IP {
		t.Fatalf("IPs not distinct: %q %q", a.IP, b.IP)
	}
	n, err := network.Load(a.Network)
	if err != nil {
		t.Fatal(err)
	}
	members := strings.Join(n.Members, ",")
	if !strings.Contains(members, "one") || !strings.Contains(members, "two") {
		t.Fatalf("network members = %v", n.Members)
	}
}

// fakeSupervisor starts a process whose cmdline matches a koto supervisor,
// so PID-reuse guard in Refresh keeps the VM running.
func fakeSupervisor(t *testing.T, name string) int {
	t.Helper()
	cmd := exec.Command("bash", "-c", "exec -a 'koto supervisor "+name+"' sleep 30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	return cmd.Process.Pid
}
