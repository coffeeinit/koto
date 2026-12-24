package main

import "testing"

// Full Docker-v1 surface smoke: system/volume/network groups work
// host-side; only guest-agent verbs fail (clear error).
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
	for _, a := range [][]string{{"exec", "web", "true"}, {"cp", "a", "web:/b"}, {"stats", "web"}, {"top", "web"}, {"agent", "status"}, {"debug", "web"}} {
		if e := dispatch(a); e == nil {
			t.Fatalf("%v should fail with guest-agent error", a)
		}
	}
}
