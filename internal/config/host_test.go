package config

import (
	"path/filepath"
	"testing"

	"github.com/coffeeinit/koto/internal/state"
)

func TestHostConfigAndLookups(t *testing.T) {
	home := filepath.Join(t.TempDir(), "koto")
	t.Setenv("KOTO_HOME", home)
	t.Setenv("KOTO_KERNEL", "")
	t.Setenv("KOTO_REGISTRY", "")
	if err := state.EnsureHome(); err != nil {
		t.Fatalf("EnsureHome: %v", err)
	}

	cfg := HostConfig{Kernel: "/opt/vmlinux-6.1", Registry: "127.0.0.1:5000", Profile: "small"}
	if err := SaveHostConfig(cfg); err != nil {
		t.Fatalf("SaveHostConfig: %v", err)
	}
	if got := KernelPath(); got != "/opt/vmlinux-6.1" {
		t.Fatalf("KernelPath = %q", got)
	}
	if got := DefaultRegistry(); got != "127.0.0.1:5000" {
		t.Fatalf("DefaultRegistry = %q", got)
	}

	t.Setenv("KOTO_KERNEL", "/env/vmlinux")
	t.Setenv("KOTO_REGISTRY", "ghcr.io")
	if KernelPath() != "/env/vmlinux" || DefaultRegistry() != "ghcr.io" {
		t.Fatalf("env overrides failed")
	}
}
