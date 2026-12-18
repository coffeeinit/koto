package bootcfg

import (
	"strings"
	"testing"
)

func TestBuildBootArgsPCIAndInitOptions(t *testing.T) {
	noPCI := BuildBootArgs(BootArgsOptions{
		PCIEnabled: false,
	})
	if !strings.Contains(noPCI, "pci=off") {
		t.Fatalf("expected pci=off when PCIEnabled=false, got %q", noPCI)
	}
	if !strings.Contains(noPCI, "rootfstype=squashfs") || !strings.Contains(noPCI, "init=/koto-init") {
		t.Fatalf("expected default squashfs and /koto-init, got %q", noPCI)
	}

	withPCI := BuildBootArgs(BootArgsOptions{
		PCIEnabled: true,
		InitPath:   "/init",
		RootFSType: "ext4",
		ReadWrite:  true,
		Extra:      "quiet",
		IPArg:      IPArg("172.16.0.2", "172.16.0.1", "255.255.255.0", "py-sandbox"),
	})
	if strings.Contains(withPCI, "pci=off") {
		t.Fatalf("did not expect pci=off when PCIEnabled=true, got %q", withPCI)
	}
	if !strings.Contains(withPCI, "init=/init") {
		t.Fatalf("expected custom init=/init, got %q", withPCI)
	}
	if !strings.Contains(withPCI, "rootfstype=ext4") || !strings.Contains(withPCI, " rw ") {
		t.Fatalf("expected rw rootfstype=ext4, got %q", withPCI)
	}
	if !strings.Contains(withPCI, "quiet") || !strings.Contains(withPCI, "ip=172.16.0.2::172.16.0.1:255.255.255.0:py-sandbox:eth0:off") {
		t.Fatalf("expected extra args and ip arg, got %q", withPCI)
	}
}

func TestSquashfsWritableTmpfsDefaults(t *testing.T) {
	got := DefaultWritableTmpfs([]GuestMount{{Path: "/var/log", FSType: "tmpfs", SizeBytes: 123}})
	if len(got) != 3 {
		t.Fatalf("want 3 defaults (user /var/log kept), got %+v", got)
	}
	for _, m := range got {
		if m.Path == "/var/log" || m.SizeBytes == 0 || m.Mode == "" {
			t.Fatalf("bad default %+v", m)
		}
	}
}
