package main

import "testing"

// Full Docker-v1 surface smoke: system/volume/network groups work
// host-side; exec/cp removed (bare VM, ssh root@vm-ip yourself),
// stats/top/health/debug host-side; agent clear-errors.
func TestMinimalGroups(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	for _, a := range [][]string{
		{"system", "df"}, {"system", "prune", "-f"}, {"system", "info"},
		{"volume", "create", "--size", "16m", "--format", "raw", "data-test"},
		{"volume", "ls"}, {"volume", "inspect", "data-test"},
		{"volume", "rm", "-f", "data-test"}, {"volume", "prune"},
		{"network", "ls"}, {"network", "prune"}, // create needs root bridge; proven on KVM host
		{"preset", "ls"}, {"profile", "ls"}, {"get", "vm"}, {"events"},
		{"checkpoint", "ls"}, {"metrics", "prometheus"},
	} {
		if e := dispatch(a); e != nil {
			t.Fatalf("%v: %v", a, e)
		}
	}
	// No VM "web": exec/cp removed-error, stats/top/debug not-found, agent clear-errors.
	for _, a := range [][]string{{"exec", "web", "true"}, {"cp", "a", "web:/b"}, {"stats", "web"}, {"top", "web"}, {"agent", "status"}, {"debug", "web"}, {"health", "web"}} {
		if e := dispatch(a); e == nil {
			t.Fatalf("%v should fail (removed/not-found)", a)
		}
	}
	for _, a := range [][]string{{"container", "ls"}, {"container", "--help"}, {"builder", "--help"}} {
		if e := dispatch(a); e != nil {
			t.Fatalf("%v: %v", a, e)
		}
	}
	for _, a := range [][]string{{"swarm", "init"}, {"service", "ls"}, {"container", "bogus"}} {
		if e := dispatch(a); e == nil {
			t.Fatalf("%v should clear-error (daemonless/no swarm)", a)
		}
	}
	if e := dispatch([]string{"stats"}); e != nil {
		t.Fatalf("stats all (empty) should pass host-side: %v", e)
	}
}
