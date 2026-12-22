package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
)

func captureDispatch(t *testing.T, argv ...string) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	derr := dispatch(argv)
	_ = w.Close()
	os.Stdout = old
	b, _ := io.ReadAll(r)
	return string(b), derr
}

// Every group answers `<group> help` with its usage and exit 0
// (network/jailer/os/system/security used to be silent).
func TestGroupHelpPrintsUsage(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	for _, g := range []string{
		"vm", "image", "network", "volume", "kernel", "metrics", "build",
		"firecracker", "system", "jailer", "os", "security", "snapshot",
		"checkpoint", "registry", "compose", "agent", "port",
		"cpu-template", "manifest", "node", "preset", "profile", "console",
		"supervisor", "status",
	} {
		for _, argv := range [][]string{{g, "help"}, {g, "--help"}, {g, "-h"}} {
			out, err := captureDispatch(t, argv...)
			if err != nil {
				t.Errorf("dispatch %v: %v", argv, err)
				continue
			}
			if !strings.HasPrefix(out, "usage: koto "+g) {
				t.Errorf("dispatch %v: output %.80q, want usage for %s", argv, out, g)
			}
		}
	}
	// Expanded group help lists the routed subverbs.
	for g, verbs := range map[string][]string{
		"vm":          {"instance-info", "balloon", "device-passthrough", "wait-healthy"},
		"image":       {"ls-files", "export-rootfs", "cache clear", "instances"},
		"network":     {"firewall", "policy", "bridge", "rate-limit"},
		"volume":      {"snapshot", "usage", "prune", "cp"},
		"kernel":      {"install", "verify", "use", "remove"},
		"metrics":     {"prometheus", "firecracker"},
		"build":       {"cache ls", "cache prune"},
		"firecracker": {"seccomp inspect", "describe-snapshot"},
		"system":      {"status", "df", "prune"},
	} {
		for _, v := range verbs {
			if !strings.Contains(cli.UsageByCmd[g], v) {
				t.Errorf("help %s missing subverb %q", g, v)
			}
		}
	}
	for _, w := range []string{"info", "status", "events", "os", "profile", "preset"} {
		if !strings.Contains(cli.RootHelp, w) {
			t.Errorf("root help missing %q", w)
		}
	}
}

// supervisor with no args is a usage error, never supervise-empty.
func TestSupervisorNoArgsUsageError(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	_, err := captureDispatch(t, "supervisor")
	if errs.CodeOf(err) != errs.ExitUsage {
		t.Fatalf("supervisor no args: code=%d err=%v, want usage", errs.CodeOf(err), err)
	}
	if !strings.Contains(err.Error(), "supervisor NAME [restore LABEL]") {
		t.Errorf("supervisor usage missing real form: %v", err)
	}
}

// UI-ready --json: status, firecracker version/info, cpu-template
// list/show, build cache ls (empty list renders []).
func TestJSONGaps(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))

	out, err := captureDispatch(t, "status", "--json")
	if err != nil {
		t.Fatalf("status --json: %v", err)
	}
	var status map[string]any
	if err := json.Unmarshal([]byte(out), &status); err != nil || status["KotoVersion"] == nil {
		t.Errorf("status --json = %q err=%v", out, err)
	}

	for _, argv := range [][]string{
		{"firecracker", "version", "--json"},
		{"firecracker", "info", "--json"},
		{"firecracker", "--json"},
	} {
		out, err := captureDispatch(t, argv...)
		if err != nil {
			t.Fatalf("%v: %v", argv, err)
		}
		var v map[string]any
		if err := json.Unmarshal([]byte(out), &v); err != nil {
			t.Fatalf("%v: %v (%q)", argv, err, out)
		}
		for _, k := range []string{"name", "version", "target_version", "installed", "binary"} {
			if _, ok := v[k]; !ok {
				t.Errorf("%v missing field %q in %q", argv, k, out)
			}
		}
		if v["target_version"] != "1.19.0" {
			t.Errorf("%v target_version=%v", argv, v["target_version"])
		}
	}
	if _, err := captureDispatch(t, "firecracker", "version", "--bogus"); errs.CodeOf(err) != errs.ExitUsage {
		t.Errorf("firecracker version --bogus: err=%v, want usage", err)
	}

	out, err = captureDispatch(t, "cpu-template", "list", "--json")
	if err != nil {
		t.Fatalf("cpu-template list --json: %v", err)
	}
	var tmpls []map[string]any
	if err := json.Unmarshal([]byte(out), &tmpls); err != nil || len(tmpls) != 7 {
		t.Fatalf("cpu-template list --json = %q err=%v", out, err)
	}
	if tmpls[0]["name"] != "None" || tmpls[0]["builtin"] != true || tmpls[0]["description"] == "" {
		t.Errorf("cpu-template list[0] = %v", tmpls[0])
	}
	out, err = captureDispatch(t, "cpu-template", "show", "--json", "C3")
	if err != nil {
		t.Fatalf("cpu-template show --json C3: %v", err)
	}
	var one map[string]any
	if err := json.Unmarshal([]byte(out), &one); err != nil || one["name"] != "C3" || one["builtin"] != true {
		t.Errorf("cpu-template show --json C3 = %q err=%v", out, err)
	}

	out, err = captureDispatch(t, "build", "cache", "ls", "--json")
	if err != nil {
		t.Fatalf("build cache ls --json: %v", err)
	}
	if strings.TrimSpace(out) != "[]" {
		t.Errorf("build cache ls --json empty = %q, want []", out)
	}
}
