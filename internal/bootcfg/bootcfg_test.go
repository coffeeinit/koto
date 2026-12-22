package bootcfg

import (
	"encoding/json"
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
	if len(got) != 4 {
		t.Fatalf("want 4 defaults (user /var/log kept), got %+v", got)
	}
	for _, m := range got {
		if m.Path == "/var/log" || m.SizeBytes == 0 || m.Mode == "" {
			t.Fatalf("bad default %+v", m)
		}
	}
}

func TestValidateConfigInputVhostAndDuplicates(t *testing.T) {
	base := ConfigInput{RootfsPath: "/r.img", ConfigDrivePath: "/c.img"}
	cases := []struct {
		name string
		in   ConfigInput
	}{
		{"empty rootfs", ConfigInput{ConfigDrivePath: "/c.img"}},
		{"socket relative", func() ConfigInput {
			in := base
			in.Mounts = []MountInput{{Socket: "rel.sock", Dest: "/data"}}
			return in
		}()},
		{"socket+volume", func() ConfigInput {
			in := base
			in.Mounts = []MountInput{{Socket: "/run/v.sock", Volume: "data", Dest: "/data"}}
			return in
		}()},
		{"dup drive id", func() ConfigInput {
			in := base
			in.Mounts = []MountInput{{DriveID: "rootfs", VolumePath: "/d.img", Dest: "/data"}}
			return in
		}()},
		{"dup dest", func() ConfigInput {
			in := base
			in.Mounts = []MountInput{{VolumePath: "/a.img", Dest: "/data"}, {VolumePath: "/b.img", Dest: "/data"}}
			return in
		}()},
		{"tmpfs collides", func() ConfigInput {
			in := base
			in.Mounts = []MountInput{{VolumePath: "/a.img", Dest: "/tmp"}}
			in.Tmpfs = []TmpfsInput{{Path: "/tmp"}}
			return in
		}()},
		{"overlay overflow", func() ConfigInput {
			in := base
			in.WritableOverlayPath = "/o.img"
			for i := 0; i < 24; i++ {
				in.Mounts = append(in.Mounts, MountInput{VolumePath: "/a.img"})
			}
			return in
		}()},
	}
	for _, tc := range cases {
		if err := validateConfigInput(tc.in); err == nil {
			t.Errorf("%s: must error, not silently drop", tc.name)
		}
	}
	ok := base
	ok.Mounts = []MountInput{{Socket: "/run/vhost.sock", Dest: "/data"}}
	if err := validateConfigInput(ok); err != nil {
		t.Errorf("valid vhost socket drive rejected: %v", err)
	}
}

func TestFCDriveSocketJSONOmitsPathAndReadOnly(t *testing.T) {
	b, err := json.Marshal(FCDrive{ID: "data", Socket: "/run/v.sock"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "path_on_host") || strings.Contains(string(b), "is_read_only") {
		t.Fatalf("socket drive JSON must omit path_on_host/is_read_only: %s", b)
	}
}
