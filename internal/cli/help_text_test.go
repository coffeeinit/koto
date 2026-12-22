package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every top-level command/group dispatched in dispatch.go must have help.
var topLevelCommands = []string{
	"version", "info", "status", "doctor", "host",
	"run", "create", "ps", "start", "stop", "restart", "kill", "pause",
	"unpause", "wait", "rm", "rename", "logs", "attach", "console", "exec",
	"cp", "stats", "top", "inspect", "update", "vm", "port", "port-forward",
	"agent", "events", "supervisor",
	"build", "images", "image", "tag", "rmi", "save", "load", "push",
	"pull", "convert", "registry", "login", "logout", "os", "kernel",
	"volume", "network", "snapshot", "checkpoint", "jailer", "firecracker",
	"cpu-template", "metrics", "snapshot-editor",
	"apply", "delete", "get", "preset", "profile", "compose", "up", "down",
	"diff", "system", "security", "init", "completion",
	"install", "uninstall", "upgrade", "debug",
}

func TestEveryTopLevelCommandHasHelp(t *testing.T) {
	for _, cmd := range topLevelCommands {
		u, ok := UsageByCmd[cmd]
		if !ok {
			t.Errorf("no help entry for top-level command %q (add to help_text.go)", cmd)
			continue
		}
		if !strings.HasPrefix(u, "usage: koto "+cmd) {
			t.Errorf("help for %q must start with usage line, got %.60q", cmd, u)
		}
	}
	if !strings.Contains(RootHelp, "usage: koto <command>") {
		t.Error("RootHelp missing usage line")
	}
}

// Help text lives in help_text.go only: no scattered usage literals.
func TestNoScatteredUsageLiterals(t *testing.T) {
	root := filepath.Join("..", "..")
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if info.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		if filepath.Base(path) == "help_text.go" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), `"usage: koto`) ||
			strings.Contains(string(data), "`usage: koto") {
			t.Errorf("%s contains a scattered usage literal; move it to internal/cli/help_text.go", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
