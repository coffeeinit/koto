package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/coffeeinit/koto/internal/cli"
)

// Every one of the 72 help commands must answer --help/-h and
// `help <cmd>` successfully, and reject an unknown flag without
// panicking (logout-style silent acceptance is a bug).
func TestAllCommandsHelp(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if len(cli.UsageByCmd) < 72 {
		t.Fatalf("help commands = %d, want >=72", len(cli.UsageByCmd))
	}
	for cmd := range cli.UsageByCmd {
		for _, argv := range [][]string{{cmd, "--help"}, {cmd, "-h"}, {"help", cmd}} {
			if err := dispatch(argv); err != nil {
				t.Errorf("dispatch %v: %v", argv, err)
			}
		}
	}
	// Unknown flags must not be silently accepted as positionals by
	// the commands that take at most one plain argument.
	for _, cmd := range []string{"logout", "doctor", "version", "ps", "images"} {
		if err := dispatch([]string{cmd, "--koto-invalid-flag-xyz"}); err == nil {
			t.Errorf("%s accepted unknown flag", cmd)
		}
	}
	_ = os.Stdout
}
