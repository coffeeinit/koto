package supervisor

import (
	"testing"

	"github.com/coffeeinit/koto/internal/vm"
)

func TestStopRestartNegativeTimeout(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	if err := CmdStop([]string{"-t", "-1", "x"}); err == nil {
		t.Fatal("stop -t -1 accepted")
	}
	if err := CmdRestart([]string{"-t", "-5", "x"}); err == nil {
		t.Fatal("restart -t -5 accepted")
	}
}

func TestWaitCreatedFailsFast(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	if err := vm.Save(&vm.KotoVM{Name: "fresh", State: "created"}); err != nil {
		t.Fatal(err)
	}
	if err := CmdWait([]string{"fresh"}); err == nil {
		t.Fatal("wait on created VM should fail, not hang")
	}
}

func TestStopContinuesPastMissing(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	if err := vm.Save(&vm.KotoVM{Name: "done", State: "exited"}); err != nil {
		t.Fatal(err)
	}
	// Missing first, exited second: both attempted, first error returned.
	if err := CmdStop([]string{"missing", "done"}); err == nil {
		t.Fatal("expected error for missing VM")
	}
}
