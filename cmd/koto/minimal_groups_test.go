package main

import (
	"strings"
	"testing"
)

// Core surface works host-side; cut surface clear-errors (never a
// silent no-op); exec/cp/port/agent removed (bare VM, ssh yourself).
func TestMinimalGroups(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	for _, a := range [][]string{
		{"system", "df"}, {"system", "prune", "-f"}, {"system", "info"},
		{"volume", "create", "--size", "16m", "--format", "raw", "data-test"},
		{"volume", "ls"}, {"volume", "inspect", "data-test"},
		{"volume", "rm", "-f", "data-test"}, {"volume", "prune"},
		{"network", "ls"}, {"network", "prune"},
		{"metrics", "host"},
	} {
		if e := dispatch(a); e != nil {
			t.Fatalf("%v: %v", a, e)
		}
	}
	// Cut surface: clear error naming the core alternative.
	for _, a := range [][]string{
		{"compose", "up"}, {"up"}, {"down"}, {"apply", "-f", "firecracker.yml"},
		{"delete", "-f", "firecracker.yml"}, {"get", "vm"}, {"diff", "web"},
		{"commit", "web"}, {"checkpoint", "ls"}, {"container", "ls"},
		{"events"}, {"diagnose"}, {"node"}, {"host"}, {"host", "top"},
		{"install"}, {"uninstall"}, {"upgrade"}, {"preset", "ls"},
		{"profile", "ls"}, {"os", "ls"}, {"metrics", "prometheus"},
		{"metrics", "node"}, {"port", "ls"}, {"port", "publish", "web", "8080:80"},
		{"port-forward", "web", "8080:80"}, {"security", "profile", "list"},
		{"kernel", "install", "x", "--file", "/tmp/vmlinux"},
		{"kernel", "rm", "x"}, {"network", "create", "--subnet", "10.50.0.0/24", "n1"},
		{"network", "connect", "default", "web"}, {"system", "status"},
		{"system", "start"}, {"vm", "commit", "web"}, {"vm", "diff", "web"},
		{"vm", "events"}, {"exec", "web", "true"}, {"cp", "a", "web:/b"},
		{"agent", "status"}, {"swarm", "init"}, {"service", "ls"},
	} {
		e := dispatch(a)
		if e == nil || !strings.Contains(e.Error(), "removed") && !strings.Contains(e.Error(), "not shipped") {
			t.Fatalf("%v should clear-error as removed, got %v", a, e)
		}
	}
	// No VM "web": stats/top/debug/health not-found (host-side).
	for _, a := range [][]string{{"stats", "web"}, {"top", "web"}, {"debug", "web"}, {"health", "web"}} {
		if e := dispatch(a); e == nil {
			t.Fatalf("%v should fail (not-found)", a)
		}
	}
	if e := dispatch([]string{"stats"}); e != nil {
		t.Fatalf("stats all (empty) should pass host-side: %v", e)
	}
	// Removed commands still answer --help with exit 0.
	for _, a := range [][]string{{"compose", "--help"}, {"port", "--help"}, {"checkpoint", "--help"}, {"container", "--help"}} {
		if e := dispatch(a); e != nil {
			t.Fatalf("%v: %v", a, e)
		}
	}
}
