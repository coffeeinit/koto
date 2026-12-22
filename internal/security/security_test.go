package security

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSeccompProfilesAndBuildArgs(t *testing.T) {
	vmDir := filepath.Join(t.TempDir(), "vm")
	args, cfgPath, err := BuildSeccompArgs(vmDir, "advanced", "")
	if err != nil {
		t.Fatalf("BuildSeccompArgs advanced: %v", err)
	}
	if len(args) != 0 || cfgPath != "" {
		t.Fatalf("expected Firecracker built-in advanced seccomp, got args=%v cfgPath=%s", args, cfgPath)
	}

	offArgs, _, err := BuildSeccompArgs(vmDir, "off", "")
	if err != nil || len(offArgs) != 1 || offArgs[0] != "--no-seccomp" {
		t.Fatalf("expected --no-seccomp, got %v err=%v", offArgs, err)
	}

	if _, err := NormalizeMode("invalid-mode"); err == nil {
		t.Fatalf("expected error on invalid seccomp mode")
	}

	if err := Group([]string{"profile", "export", "basic", "-o", filepath.Join(vmDir, "basic.json")}, Hooks{}); err != nil {
		t.Fatalf("profile export: %v", err)
	}
	if err := Group([]string{"profile", "validate", filepath.Join(vmDir, "basic.json")}, Hooks{}); err != nil {
		t.Fatalf("profile validate: %v", err)
	}
}

// Firecracker's --level is its logger level, never a seccomp level: JSON
// filters (basic profile, custom .json) compile via seccompiler-bin when
// present and otherwise fail with guidance instead of emitting an invalid
// --level 1/2 or silently running a different filter.
func TestBuildSeccompArgsJSONFilterRejected(t *testing.T) {
	stubSeccompiler(t, false)
	vmDir := t.TempDir()
	if _, _, err := BuildSeccompArgs(vmDir, "basic", ""); err == nil {
		t.Fatal("basic JSON profile must not produce Firecracker args")
	}
	jsonFilter := filepath.Join(vmDir, "custom.json")
	if err := os.WriteFile(jsonFilter, []byte(
		`{"vmm":{"default_action":"Trap","filter_action":"Allow","filter":[]},`+
			`"api":{"default_action":"Trap","filter_action":"Allow","filter":[]},`+
			`"vcpu":{"default_action":"Trap","filter_action":"Allow","filter":[]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := BuildSeccompArgs(vmDir, "", jsonFilter); err == nil {
		t.Fatal("custom JSON filter must not produce Firecracker args")
	}
	// A compiled BPF filter is passed through verbatim.
	bpf := filepath.Join(vmDir, "custom.bpf")
	if err := os.WriteFile(bpf, []byte{0x1, 0x2}, 0o600); err != nil {
		t.Fatal(err)
	}
	args, _, err := BuildSeccompArgs(vmDir, "", bpf)
	if err != nil || len(args) != 2 || args[0] != "--seccomp-filter" || args[1] != bpf {
		t.Fatalf("bpf args: %v err=%v", args, err)
	}
	for _, mode := range []string{"advanced", "off", "basic"} {
		args, _, _ := BuildSeccompArgs(vmDir, mode, "")
		for _, a := range args {
			if a == "--level" {
				t.Fatalf("mode %s emitted --level (logger flag): %v", mode, args)
			}
		}
	}
}
