package supervisor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coffeeinit/koto/internal/jailer"
	"github.com/coffeeinit/koto/internal/packer"
)

func TestBuilderVMRecordIsolation(t *testing.T) {
	v := builderVMRecord("koto-builder-abcd1234", "koto-builder-abcd1234:latest", "172.20.0.9", 2, 2048)
	if v.Labels["koto.builder"] != "packer" || v.Labels["koto.ephemeral"] != "true" {
		t.Fatalf("labels = %v", v.Labels)
	}
	if len(v.Ports) != 0 {
		t.Fatalf("builder VM must publish no ports, got %v", v.Ports)
	}
	if v.IsolateLocalhost == nil || !*v.IsolateLocalhost {
		t.Fatal("builder VM must isolate host localhost")
	}
	if v.Egress != "nat" || v.Network != "default" || v.IP != "172.20.0.9" {
		t.Fatalf("network = %q egress=%q ip=%q", v.Network, v.Egress, v.IP)
	}
	if v.SeccompMode != "advanced" || v.Restart != "no" || v.AutoRemove {
		t.Fatalf("seccomp=%q restart=%q autoRemove=%v", v.SeccompMode, v.Restart, v.AutoRemove)
	}
	if len(v.Command) != 0 || len(v.Entrypoint) != 0 {
		t.Fatalf("builder VM must be agent-only, cmd=%v entry=%v", v.Command, v.Entrypoint)
	}
	if v.WorkingDir != "/app" || v.RootfsFormat != "ext4" || v.CPUs != 2 || v.MemoryMiB != 2048 {
		t.Fatalf("record = %+v", v)
	}
}

func TestParseBuilderResources(t *testing.T) {
	none := func(string) string { return "" }
	cpus, mem, timeout, err := parseBuilderResources(none)
	if err != nil || cpus != 2 || mem != 2048 || timeout != 30*time.Minute {
		t.Fatalf("defaults = %d %d %s %v", cpus, mem, timeout, err)
	}
	env := map[string]string{"KOTO_BUILDER_CPUS": "4", "KOTO_BUILDER_MEMORY_MIB": "4096", "KOTO_BUILDER_TIMEOUT": "0"}
	cpus, mem, timeout, err = parseBuilderResources(func(k string) string { return env[k] })
	if err != nil || cpus != 4 || mem != 4096 || timeout != 0 {
		t.Fatalf("custom = %d %d %s %v", cpus, mem, timeout, err)
	}
	for k, bad := range map[string]string{
		"KOTO_BUILDER_CPUS": "0", "KOTO_BUILDER_MEMORY_MIB": "128", "KOTO_BUILDER_TIMEOUT": "-5m",
	} {
		if _, _, _, err := parseBuilderResources(func(key string) string {
			if key == k {
				return bad
			}
			return ""
		}); err == nil || !strings.Contains(err.Error(), k) {
			t.Fatalf("%s=%q err = %v", k, bad, err)
		}
	}
	if _, _, _, err := parseBuilderResources(func(k string) string {
		if k == "KOTO_BUILDER_TIMEOUT" {
			return "soon"
		}
		return ""
	}); err == nil {
		t.Fatal("non-duration timeout accepted")
	}
}

func TestGuestShellCommand(t *testing.T) {
	script, run, err := guestShellCommand(packer.Command{Kind: "exec", Cmd: "npm install"})
	if err != nil || !run || script != "npm install" {
		t.Fatalf("exec = %q %v %v", script, run, err)
	}
	if _, run, err = guestShellCommand(packer.Command{Kind: "path", Path: "/usr/local/bin"}); err != nil || run {
		t.Fatalf("path run=%v err=%v, want no-op", run, err)
	}
	script, run, err = guestShellCommand(packer.Command{
		Kind: "file", Path: "/usr/local/bin/serve", Body: "#!/bin/sh\necho 'hi'\n", Mode: 0o755,
	})
	if err != nil || !run || !strings.Contains(script, "base64 -d > '/usr/local/bin/serve'") || !strings.Contains(script, "chmod 755") {
		t.Fatalf("file = %q %v %v", script, run, err)
	}
	// Default mode 0644.
	script, _, _ = guestShellCommand(packer.Command{Kind: "file", Path: "etc/app.conf", Body: "x"})
	if !strings.Contains(script, "'/etc/app.conf'") || !strings.Contains(script, "chmod 644") {
		t.Fatalf("file default = %q", script)
	}
	script, run, err = guestShellCommand(packer.Command{Kind: "copy", Src: "dist", Dest: "/srv/www"})
	if err != nil || !run || !strings.Contains(script, "'/app/dist'") || !strings.Contains(script, "'/srv/www'") || !strings.Contains(script, "cp -a") {
		t.Fatalf("copy = %q %v %v", script, run, err)
	}
	if _, _, err = guestShellCommand(packer.Command{Kind: "bogus"}); err == nil {
		t.Fatal("bogus command kind accepted")
	}
	// Shell quoting must neutralise embedded single quotes.
	if got := shellQuote("a'b; rm -rf /"); got != `'a'\''b; rm -rf /'` {
		t.Fatalf("shellQuote = %q", got)
	}
}

func TestBuilderStepEnv(t *testing.T) {
	env := builderStepEnv(packer.Step{Env: map[string]string{"CI": "false", "NODE_ENV": "production"}})
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "CI=false") || strings.Contains(joined, "CI=true") {
		t.Fatalf("step env must override base: %v", env)
	}
	if !strings.Contains(joined, "NODE_ENV=production") || !strings.Contains(joined, "HOME=/root") {
		t.Fatalf("env = %v", env)
	}
}

func TestCleanBuilderRootfs(t *testing.T) {
	root := t.TempDir()
	for _, p := range []string{
		"lost+found/x", "proc/1/status", "sys/kernel/x", "dev/null", "run/app.pid",
		"etc/resolv.conf", "app/index.js", "usr/bin/node",
	} {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cleanBuilderRootfs(root)
	for _, gone := range []string{"lost+found", "proc/1", "sys/kernel", "dev/null", "run/app.pid", "etc/resolv.conf"} {
		if _, err := os.Stat(filepath.Join(root, gone)); !os.IsNotExist(err) {
			t.Fatalf("%s should be stripped, stat err = %v", gone, err)
		}
	}
	for _, kept := range []string{"app/index.js", "usr/bin/node", "proc", "sys", "dev", "run", "tmp"} {
		if _, err := os.Stat(filepath.Join(root, kept)); err != nil {
			t.Fatalf("%s should be kept: %v", kept, err)
		}
	}
}

func TestBuilderRootDrive(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	v := builderVMRecord("koto-builder-abcd1234", "img:latest", "172.20.0.9", 2, 2048)
	if got := builderRootDrive(v); !strings.HasSuffix(got, filepath.Join("vms", v.Name, "rootfs.ext4")) {
		t.Fatalf("unjailed root drive = %q", got)
	}
	// Jailed: staged chroot copy wins when it exists (copy fallback
	// across devices means the vmDir file may be stale).
	base := t.TempDir()
	spec := jailerSpecForTest(base)
	v.Jailer = spec
	staged := filepath.Join(base, "firecracker", v.Name, "root", "rootfs.ext4")
	if err := os.MkdirAll(filepath.Dir(staged), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staged, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := builderRootDrive(v); got != staged {
		t.Fatalf("jailed root drive = %q, want staged %q", got, staged)
	}
}

func jailerSpecForTest(base string) *jailer.Spec {
	spec := jailer.DefaultSpec()
	spec.ChrootBaseDir = base
	return &spec
}

func TestLogTail(t *testing.T) {
	p := filepath.Join(t.TempDir(), "console.log")
	if err := os.WriteFile(p, []byte("a\nb\nc\nd\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := logTail(p, 2); got != "c\nd" {
		t.Fatalf("logTail %q", got)
	}
	if got := logTail(p+".missing", 2); got != "" {
		t.Fatalf("logTail missing %q", got)
	}
}
