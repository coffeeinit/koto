package jailer

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSpecValidate(t *testing.T) {
	good := DefaultSpec()
	if err := good.Validate("web"); err != nil {
		t.Fatalf("default spec: %v", err)
	}
	bad := []struct {
		name   string
		mutate func(*Spec)
		want   string
	}{
		{"id underscore", func(s *Spec) { s.ID = "my_vm" }, "alphanumeric"},
		{"id slash", func(s *Spec) { s.ID = "a/b" }, "alphanumeric"},
		{"id too long", func(s *Spec) { s.ID = strings.Repeat("a", 65) }, "at most 64"},
		{"negative uid", func(s *Spec) { s.UID = -1 }, "uid/gid"},
		{"relative chroot", func(s *Spec) { s.ChrootBaseDir = "rel/path" }, "absolute"},
		{"relative netns", func(s *Spec) { s.NetNS = "mynetns" }, "absolute"},
		{"parent cgroup abs", func(s *Spec) { s.ParentCgroup = "/sys/fs/cgroup" }, "relative"},
		{"parent cgroup escape", func(s *Spec) { s.ParentCgroup = "../escape" }, ".."},
		{"cgroup version", func(s *Spec) { s.CgroupVersion = "3" }, "cgroup_version"},
		{"cpu weight range", func(s *Spec) { s.CPUWeight = 10001 }, "cpu_weight"},
		{"negative pids", func(s *Spec) { s.PidsMax = -5 }, "pids_max"},
		{"cpuset bad", func(s *Spec) { s.CPUSet = "0-x" }, "cpuset"},
		{"cpuset reversed", func(s *Spec) { s.CPUSet = "3-1" }, "cpuset"},
		{"cgroup slash", func(s *Spec) { s.Cgroups = map[string]string{"../cpu.max": "1"} }, "cgroup file"},
		{"cgroup empty value", func(s *Spec) { s.Cgroups = map[string]string{"cpu.max": ""} }, "needs a value"},
	}
	for _, tc := range bad {
		s := DefaultSpec()
		tc.mutate(&s)
		if err := s.Validate("web"); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err=%v want containing %q", tc.name, err, tc.want)
		}
	}
}

func TestValidateExtraArgsValues(t *testing.T) {
	good := [][]string{
		{"--cgroup", "cpu.max=50000 100000"},
		{"--cgroup=cpu.max=50000 100000", "--resource-limit", "no-file=4096"},
		{"--resource-limit=fsize=1073741824"},
		{"--parent-cgroup", "koto/vms", "--cgroup-version", "2", "--new-pid-ns"},
	}
	for _, a := range good {
		if err := ValidateExtraArgs(a); err != nil {
			t.Errorf("good %v: %v", a, err)
		}
	}
	bad := [][]string{
		{"--cgroup", "cpu.max"},             // no =value
		{"--cgroup", "../cpu.max=1"},        // escape
		{"--resource-limit", "core=1024"},   // unsupported resource
		{"--resource-limit", "no-file=abc"}, // not a number
		{"--resource-limit", "fsize=-1"},    // not positive
		{"--cgroup-version", "3"},           // invalid version
		{"--parent-cgroup", "/abs"},         // must be relative
		{"--netns", "relative"},             // must be absolute
		{"--netns", "/a", "--netns", "/b"},  // duplicate singleton
		{"--daemonize=true"},                // bool takes no value
		{"--id", "x"},                       // not allowlisted
		{"--", "--api-sock", "/x"},          // argv injection
	}
	for _, a := range bad {
		if err := ValidateExtraArgs(a); err == nil {
			t.Errorf("bad %v accepted", a)
		}
	}
}

func TestChrootRootUsesSpecID(t *testing.T) {
	s := DefaultSpec()
	s.ChrootBaseDir = "/srv/jailer"
	s.ID = "custom-id"
	if got := ChrootRoot(s, "web"); got != "/srv/jailer/firecracker/custom-id/root" {
		t.Fatalf("ChrootRoot with custom id = %s", got)
	}
	s.ID = ""
	if got := ChrootRoot(s, "web"); got != "/srv/jailer/firecracker/web/root" {
		t.Fatalf("ChrootRoot default = %s", got)
	}
}

func TestBuildJailerArgsCgroupV1Weight(t *testing.T) {
	s := DefaultSpec()
	s.CgroupVersion = "1"
	s.CPUWeight = 200
	args := strings.Join(BuildJailerArgs("/usr/bin/firecracker", "web", "/run/api.sock", s, nil), " ")
	if !strings.Contains(args, "--cgroup cpu.shares=2048") {
		t.Fatalf("v1 cpu weight must map to cpu.shares: %s", args)
	}
	if strings.Contains(args, "cpu.weight") {
		t.Fatalf("v1 must not emit cpu.weight (v2-only file): %s", args)
	}
}

func TestStageIntoChrootCollision(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a", "disk.img")
	b := filepath.Join(dir, "b", "disk.img")
	for _, p := range []string{a, b} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	root := filepath.Join(dir, "root")
	if _, err := StageIntoChrootFor(root, []string{a, b}, 1000, 1000); err == nil ||
		!strings.Contains(err.Error(), "same file name") {
		t.Fatalf("collision err = %v", err)
	}
	// Same path twice is fine (dedupe).
	m, err := StageIntoChrootFor(root, []string{a, a}, 1000, 1000)
	if err != nil || m[a] != "/disk.img" {
		t.Fatalf("dedupe: %v %v", m, err)
	}
}

func TestReadExecPID(t *testing.T) {
	root := t.TempDir()
	if _, err := ReadExecPID(root); err == nil {
		t.Fatal("missing pid file must error")
	}
	if err := os.WriteFile(filepath.Join(root, "firecracker.pid"), []byte("4242\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pid, err := ReadExecPID(root)
	if err != nil || pid != 4242 {
		t.Fatalf("pid=%d err=%v", pid, err)
	}
	if err := os.WriteFile(filepath.Join(root, "firecracker.pid"), []byte("junk"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadExecPID(root); err == nil {
		t.Fatal("junk pid file must error")
	}
}

func TestStageSocketIntoChroot(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "root")
	// Socket already inside the chroot: path translation only.
	inside := filepath.Join(root, "run", "vu.sock")
	if got, err := StageSocketIntoChroot(root, inside); err != nil || got != "/run/vu.sock" {
		t.Fatalf("inside socket: %q %v", got, err)
	}
	// Non-socket host path: clear error.
	plain := filepath.Join(dir, "plain")
	if err := os.WriteFile(plain, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := StageSocketIntoChroot(root, plain); err == nil ||
		!strings.Contains(err.Error(), "not a Unix socket") {
		t.Fatalf("plain file err = %v", err)
	}
	// Real backend socket outside the chroot: bind-mount staging.
	// Needs mount privileges; where unavailable the error must be
	// the actionable bind-mount message, not a silent host path.
	backend := filepath.Join(dir, "backend.sock")
	ln, err := net.Listen("unix", backend)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	inChroot, err := StageSocketIntoChroot(root, backend)
	if err != nil {
		if !strings.Contains(err.Error(), "bind-mount") {
			t.Fatalf("staging error not actionable: %v", err)
		}
		t.Skipf("bind mount unavailable in this environment: %v", err)
	}
	if inChroot != "/run/backend.sock" {
		t.Fatalf("inChroot = %q", inChroot)
	}
	defer UnstageSocket(filepath.Join(root, "run", "backend.sock"))
	conn, err := net.DialTimeout("unix", filepath.Join(root, "run", "backend.sock"), 2*time.Second)
	if err != nil {
		t.Fatalf("connect via staged socket: %v", err)
	}
	conn.Close()
}
