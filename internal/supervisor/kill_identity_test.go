package supervisor

import (
	"os/exec"
	"testing"
	"time"

	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
)

// A recycled PID in a stale record must never be SIGKILLed.
func TestKillProcessRefusesRecycledPID(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Skipf("sleep unavailable: %v", err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()

	v := &vm.KotoVM{Name: "web", State: "exited", FCPID: cmd.Process.Pid, PID: cmd.Process.Pid}
	KillProcess(v)
	time.Sleep(100 * time.Millisecond)
	if !util.PidAlive(cmd.Process.Pid) {
		t.Fatal("KillProcess killed an unrelated process (recycled PID)")
	}
	if pidIdentityOK(cmd.Process.Pid, "web", true) || pidIdentityOK(cmd.Process.Pid, "web", false) {
		t.Fatal("identity check matched sleep")
	}
}
