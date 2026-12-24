package fc

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stubSeccompiler installs a fake seccompiler-bin for one test.
func stubSeccompiler(t *testing.T, present bool) {
	t.Helper()
	oldLook, oldRun := seccompilerLookPath, seccompilerRun
	t.Cleanup(func() { seccompilerLookPath, seccompilerRun = oldLook, oldRun })
	if !present {
		seccompilerLookPath = func(string) (string, error) { return "", fmt.Errorf("not found") }
		return
	}
	seccompilerLookPath = func(name string) (string, error) {
		if name == "seccompiler-bin" {
			return "/fake/seccompiler-bin", nil
		}
		return "", fmt.Errorf("not found")
	}
	seccompilerRun = func(path string, args ...string) (string, error) {
		for i, a := range args {
			if a == "--version" {
				return "seccompiler-bin 1.19.0\n", nil
			}
			if a == "--output-file" && i+1 < len(args) {
				if err := os.WriteFile(args[i+1], []byte{0xde, 0xad}, 0o600); err != nil {
					return "", err
				}
			}
			if a == "--target-arch" && (i+1 >= len(args) || (args[i+1] != "x86_64" && args[i+1] != "aarch64")) {
				return "", fmt.Errorf("bad arch")
			}
		}
		return "", nil
	}
}

func TestProbeSeccompilerAbsent(t *testing.T) {
	stubSeccompiler(t, false)
	a := ProbeSeccompiler()
	if a.Usable || a.Path != "" || !strings.Contains(a.Reason, "not found") {
		t.Fatalf("probe absent = %+v", a)
	}
}

func TestCompileJSONProfileWithSeccompiler(t *testing.T) {
	stubSeccompiler(t, true)
	vmDir := t.TempDir()
	args, bpf, err := BuildSeccompArgs(vmDir, "basic", "")
	if err != nil {
		t.Fatalf("basic with seccompiler: %v", err)
	}
	if len(args) != 2 || args[0] != "--seccomp-filter" || args[1] != bpf ||
		filepath.Base(bpf) != "seccomp.bpf" {
		t.Fatalf("args=%v bpf=%s", args, bpf)
	}
	// Staged JSON must be a bare filter (compilable), not the profile wrapper.
	data, err := os.ReadFile(filepath.Join(vmDir, "seccomp.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateSeccompFilterFile(filepath.Join(vmDir, "seccomp.json")); err != nil {
		t.Fatalf("staged basic JSON invalid: %v\n%s", err, data)
	}
	// Custom JSON compiles too.
	custom := filepath.Join(vmDir, "custom.json")
	if err := os.WriteFile(custom, []byte(
		`{"vmm":{"default_action":{"errno":-1},"filter_action":"allow","filter":[{"syscall":"read"}]},`+
			`"api":{"default_action":"trap","filter_action":"allow","filter":[]},`+
			`"vcpu":{"default_action":"kill","filter_action":"allow","filter":[]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	args, _, err = BuildSeccompArgs(vmDir, "", custom)
	if err != nil || len(args) != 2 || args[0] != "--seccomp-filter" {
		t.Fatalf("custom JSON: args=%v err=%v", args, err)
	}
}

func TestJSONProfileAbsentSeccompilerActionable(t *testing.T) {
	stubSeccompiler(t, false)
	vmDir := t.TempDir()
	_, _, err := BuildSeccompArgs(vmDir, "basic", "")
	if err == nil {
		t.Fatal("basic without seccompiler-bin must fail, not silently run another filter")
	}
	for _, want := range []string{"seccompiler-bin", "release archive", "advanced|off"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error missing %q: %v", want, err)
		}
	}
	// advanced/off never need the compiler.
	if args, _, err := BuildSeccompArgs(vmDir, "advanced", ""); err != nil || len(args) != 0 {
		t.Fatalf("advanced: %v %v", args, err)
	}
}

func TestValidateFilterFileStrict(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"missing vcpu":       `{"vmm":{"default_action":"trap","filter_action":"allow","filter":[]},"api":{"default_action":"trap","filter_action":"allow","filter":[]}}`,
		"unknown category":   `{"vmm":{"default_action":"trap","filter_action":"allow","filter":[]},"api":{"default_action":"trap","filter_action":"allow","filter":[]},"vcpu":{"default_action":"trap","filter_action":"allow","filter":[]},"io":{"default_action":"trap","filter_action":"allow","filter":[]}}`,
		"bad action":         `{"vmm":{"default_action":"explode","filter_action":"allow","filter":[]},"api":{"default_action":"trap","filter_action":"allow","filter":[]},"vcpu":{"default_action":"trap","filter_action":"allow","filter":[]}}`,
		"no filter array":    `{"vmm":{"default_action":"trap","filter_action":"allow"},"api":{"default_action":"trap","filter_action":"allow","filter":[]},"vcpu":{"default_action":"trap","filter_action":"allow","filter":[]}}`,
		"dword gt":           `{"vmm":{"default_action":"trap","filter_action":"allow","filter":[{"syscall":"ioctl","args":[{"index":1,"type":"dword","op":"gt","val":3}]}]},"api":{"default_action":"trap","filter_action":"allow","filter":[]},"vcpu":{"default_action":"trap","filter_action":"allow","filter":[]}}`,
		"index out of range": `{"vmm":{"default_action":"trap","filter_action":"allow","filter":[{"syscall":"ioctl","args":[{"index":9,"type":"qword","op":"eq","val":3}]}]},"api":{"default_action":"trap","filter_action":"allow","filter":[]},"vcpu":{"default_action":"trap","filter_action":"allow","filter":[]}}`,
	}
	for name, body := range cases {
		p := filepath.Join(dir, strings.ReplaceAll(name, " ", "-")+".json")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := ValidateSeccompFilterFile(p); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// blk_worker is allowed; errno object action is allowed.
	p := filepath.Join(dir, "ok.json")
	if err := os.WriteFile(p, []byte(
		`{"vmm":{"default_action":{"errno":-1},"filter_action":"allow","filter":[{"syscall":"accept4","args":[{"index":3,"type":"dword","op":"eq","val":1}]}]},`+
			`"api":{"default_action":"trap","filter_action":"allow","filter":[]},`+
			`"vcpu":{"default_action":"kill","filter_action":"allow","filter":[]},`+
			`"blk_worker":{"default_action":"trap","filter_action":"allow","filter":[]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSeccompFilterFile(p); err != nil {
		t.Fatalf("valid filter rejected: %v", err)
	}
}
