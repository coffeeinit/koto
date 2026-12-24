package main

import (
	"os"
	"path/filepath"
	"strings"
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
	// Group subcommands (the 45 swagger CLI forms) answer --help too,
	// instead of treating it as a VM name.
	for _, argv := range [][]string{
		{"help", "--help"},
		{"vm", "instance-info", "--help"},
		{"vm", "balloon", "show", "--help"},
		{"vm", "balloon", "hinting", "start", "--help"},
		{"vm", "drive", "attach", "--help"},
		{"vm", "drive", "detach", "--help"},
		{"vm", "machine-config", "show", "--help"},
		{"vm", "mmds", "config", "--help"},
		{"vm", "network-interface", "rate-limit", "set", "--help"},
		{"vm", "config", "full", "--help"},
		{"vm", "api", "raw", "--help"},
		{"metrics", "firecracker", "--help"},
		{"snapshot", "create", "--help"},
		{"firecracker", "version", "--help"},
	} {
		if err := dispatch(argv); err != nil {
			t.Errorf("dispatch %v: %v", argv, err)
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

// Every leaf command in the v1 registry answers --help with exit 0
// (console/completion/snapshot-editor once treated it as a VM name,
// a shell name, or checked for a companion binary first).
func TestEveryRegistryCommandHelp(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	for _, c := range cli.V1Commands {
		argv := append(strings.Fields(c.Name), "--help")
		if err := dispatch(argv); err != nil {
			t.Errorf("dispatch %v: %v", argv, err)
		}
	}
}
