package supervisor

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConsoleExitCodeIgnoresStaleMarker(t *testing.T) {
	p := filepath.Join(t.TempDir(), "console.log")
	old := "koto-init: workload exited code=0\n"
	if err := os.WriteFile(p, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := consoleExitCodeFrom(p, int64(len(old))); got != 137 {
		t.Fatalf("stale marker leaked: got %d want 137", got)
	}
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString("koto-init: workload exited code=3\n")
	_ = f.Close()
	if got := consoleExitCodeFrom(p, int64(len(old))); got != 3 {
		t.Fatalf("got %d want 3", got)
	}
}
