package security

import (
	"path/filepath"
	"testing"
)

func TestSeccompProfilesAndBuildArgs(t *testing.T) {
	vmDir := filepath.Join(t.TempDir(), "vm")
	args, cfgPath, err := BuildSeccompArgs(vmDir, "advanced", "")
	if err != nil {
		t.Fatalf("BuildSeccompArgs advanced: %v", err)
	}
	if len(args) != 2 || args[0] != "--level" || args[1] != "2" || cfgPath == "" {
		t.Fatalf("unexpected args=%v cfgPath=%s", args, cfgPath)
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
