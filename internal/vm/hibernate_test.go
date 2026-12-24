package vm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Fake FC layer: Snapshot/Stop hooks record calls and emulate the
// real snapshot files, so hibernate/wake state transitions are
// tested without KVM.
func TestHibernateWake(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	// Fake supervisor process so Refresh() keeps the VM running.
	sup := exec.Command("bash", "-c", "sleep 30 & wait", "koto", "supervisor", "agent1")
	if err := sup.Start(); err != nil {
		t.Skipf("no bash/sleep for fake supervisor: %v", err)
	}
	defer sup.Process.Kill()
	v := &KotoVM{Name: "agent1", Image: "app:latest", State: "running", CPUs: 1, MemoryMiB: 512, PID: sup.Process.Pid}
	if err := os.MkdirAll(Dir(v.Name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Save(v); err != nil {
		t.Fatal(err)
	}
	var calls []string
	c := Cmds{
		Snapshot: func(rest []string) error {
			calls = append(calls, strings.Join(rest, " "))
			if rest[0] == "create" {
				dir := SnapDir(rest[1], HibernateLabel)
				if err := os.MkdirAll(dir, 0o700); err != nil {
					return err
				}
				return os.WriteFile(filepath.Join(dir, "snapshot.json"), []byte("{}"), 0o600)
			}
			// restore: supervisor would mark running
			got, err := Load(rest[1])
			if err != nil {
				return err
			}
			got.State = "running"
			got.PID = sup.Process.Pid
			return Save(got)
		},
		Stop: func(rest []string) error {
			calls = append(calls, "stop "+strings.Join(rest, " "))
			got, err := Load(rest[0])
			if err != nil {
				return err
			}
			got.State = "exited"
			return Save(got)
		},
	}
	if err := HibernateCmd([]string{"agent1"}, c); err != nil {
		t.Fatal(err)
	}
	got, err := Load("agent1")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "hibernated" {
		t.Fatalf("state = %q, want hibernated (calls %v)", got.State, calls)
	}
	// Idempotent.
	if err := HibernateCmd([]string{"agent1"}, c); err != nil {
		t.Fatal(err)
	}
	if err := WakeCmd([]string{"agent1"}, c); err != nil {
		t.Fatal(err)
	}
	got, _ = Load("agent1")
	if got.State != "running" {
		t.Fatalf("after wake state = %q (calls %v)", got.State, calls)
	}
	want := "create agent1 --label hibernate|stop agent1|restore agent1 --label hibernate"
	if strings.Join(calls, "|") != want {
		t.Fatalf("calls = %v, want %s", calls, want)
	}
	// Wake a non-hibernated VM errors plainly.
	if err := WakeCmd([]string{"agent1"}, c); err != nil {
		t.Fatalf("wake running should be no-op ok: %v", err)
	}
	got.State = "exited"
	_ = Save(got)
	if err := WakeCmd([]string{"agent1"}, c); err == nil {
		t.Fatal("wake exited accepted")
	}
	if err := HibernateCmd([]string{"agent1"}, c); err == nil {
		t.Fatal("hibernate exited accepted")
	}
}
