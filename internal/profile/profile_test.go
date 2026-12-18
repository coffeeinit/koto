package profile

import (
	"path/filepath"
	"strings"
	"testing"
)

// Preset create stores every spec field; defaults fill cpus/memory;
// duplicates and bad values are refused.
func TestPresetCreateAllFields(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	err := PresetGroup([]string{"create", "big",
		"--cpus", "4", "--memory", "2GiB",
		"--kernel", "fc-6.1", "--rootfs", "py-sandbox:latest",
		"--rootfs-format", "ext4", "--boot-args", "console=ttyS0 quiet",
		"--network", "sandbox-net",
		"--drive", "data=/tmp/data.ext4@/data:ro",
		"--drive", "scratch=/tmp/scratch.raw",
	})
	if err != nil {
		t.Fatalf("preset create: %v", err)
	}
	p, err := Load("big")
	if err != nil {
		t.Fatal(err)
	}
	if p.CPUs != 4 || p.MemoryMiB != 2048 || p.Kernel != "fc-6.1" ||
		p.Rootfs != "py-sandbox:latest" || p.RootfsFormat != "ext4" ||
		p.BootArgs != "console=ttyS0 quiet" || p.Network != "sandbox-net" {
		t.Fatalf("preset fields not stored: %+v", p)
	}
	if len(p.Drives) != 2 || p.Drives[0].ID != "data" || p.Drives[0].Mount != "/data" ||
		!p.Drives[0].ReadOnly || p.Drives[1].Path != "/tmp/scratch.raw" {
		t.Fatalf("preset drives not stored: %+v", p.Drives)
	}
	// Duplicate without --force is refused; with --force it overwrites.
	if err := PresetGroup([]string{"create", "big"}); err == nil {
		t.Fatal("duplicate preset accepted without --force")
	}
	if err := PresetGroup([]string{"create", "big", "--force", "--cpus", "2"}); err != nil {
		t.Fatalf("preset overwrite: %v", err)
	}
	if p, _ := Load("big"); p.CPUs != 2 || p.MemoryMiB != 256 {
		t.Fatalf("overwrite defaults wrong: %+v", p)
	}
	// A preset may carry only non-size fields.
	if err := PresetGroup([]string{"create", "netonly", "--network", "none"}); err != nil {
		t.Fatalf("network-only preset: %v", err)
	}
	if p, _ := Load("netonly"); p.CPUs != 1 || p.MemoryMiB != 256 || p.Network != "none" {
		t.Fatalf("network-only preset: %+v", p)
	}
}

func TestPresetCreateValidation(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	bad := [][]string{
		{"create", "x", "--rootfs-format", "btrfs"},
		{"create", "x", "--cpus", "65"},
		{"create", "x", "--cpus", "0", "--memory", "256MiB"}, // 0 means default; see below
		{"create", "x", "--drive", "noequals"},
		{"create", "x", "--drive", "a=/tmp/a", "--drive", "a=/tmp/b"},
		{"create", "x", "--drive", "a=/tmp/a@relative"},
		{"create", "x", "--network", "Bad Name"},
	}
	for _, args := range bad[:2] {
		if err := PresetGroup(args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	for _, args := range bad[3:] {
		if err := PresetGroup(args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	// --cpus 0 is the unset sentinel and defaults to 1.
	if err := PresetGroup(bad[2]); err != nil {
		t.Fatalf("--cpus 0 should default: %v", err)
	}
	// profile create still requires an explicit size.
	if err := Group([]string{"create", "p1"}); err == nil ||
		!strings.Contains(err.Error(), "profile create") {
		t.Fatalf("profile create without size: err=%v", err)
	}
	if err := Group([]string{"create", "p1", "--cpus", "2", "--memory", "512MiB"}); err != nil {
		t.Fatalf("profile create: %v", err)
	}
}

func TestParseDrive(t *testing.T) {
	d, err := ParseDrive("data=/var/lib/data.ext4@/data:ro")
	if err != nil || d.ID != "data" || d.Path != "/var/lib/data.ext4" || d.Mount != "/data" || !d.ReadOnly {
		t.Fatalf("ParseDrive = %+v err=%v", d, err)
	}
	if _, err := ParseDrive("=path"); err == nil {
		t.Fatal("empty drive id accepted")
	}
}
