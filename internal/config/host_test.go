package config

import (
	"os"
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

func TestLogLevelAppliedAndValidated(t *testing.T) {
	home := filepath.Join(t.TempDir(), "koto")
	t.Setenv("KOTO_HOME", home)
	t.Setenv("KOTO_LOG_LEVEL", "")
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	if got := LogLevel(); got != "Info" {
		t.Fatalf("default LogLevel = %q", got)
	}
	// LogLevel was stored in config.json but never read before.
	if err := SaveHostConfig(HostConfig{LogLevel: "debug"}); err != nil {
		t.Fatal(err)
	}
	if got := LogLevel(); got != "Debug" {
		t.Fatalf("config LogLevel = %q, want Debug (canonicalised)", got)
	}
	t.Setenv("KOTO_LOG_LEVEL", "Trace")
	if got := LogLevel(); got != "Trace" {
		t.Fatalf("env LogLevel = %q, want Trace", got)
	}
	if err := SaveHostConfig(HostConfig{LogLevel: "loud"}); err == nil {
		t.Fatal("invalid LogLevel must be rejected at save")
	}
}

func TestLoadHostConfigECorrupt(t *testing.T) {
	home := filepath.Join(t.TempDir(), "koto")
	t.Setenv("KOTO_HOME", home)
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadHostConfigE(); err != nil {
		t.Fatalf("missing config must not error: %v", err)
	}
	if err := SaveHostConfig(HostConfig{Registry: "ghcr.io"}); err != nil {
		t.Fatal(err)
	}
	// Corrupt it: must surface, not silently drop every field.
	p := filepath.Join(home, "config.json")
	if err := writeCorrupt(p); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadHostConfigE(); err == nil {
		t.Fatal("corrupt config.json must error")
	}
}

func writeCorrupt(p string) error { return os.WriteFile(p, []byte("{nope"), 0o600) }
