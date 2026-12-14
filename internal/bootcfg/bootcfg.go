// Package bootcfg builds the boot arguments and the config drive for a microVM.
// The config drive holds koto.json, which the guest init reads at boot.
package bootcfg

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/yourorg/koto/internal/agentproto"
	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/util"
)

// FCDrive is a drive entry for the Firecracker API.
type FCDrive struct {
	ID         string `json:"drive_id"`
	Path       string `json:"path_on_host"`
	IsRoot     bool   `json:"is_root_device"`
	IsReadOnly bool   `json:"is_read_only"`
}

// GuestMount is one mount that the guest init performs at boot (shared type).
type GuestMount = agentproto.GuestMount

// GuestConfig is the koto.json file on the config drive (shared type).
type GuestConfig = agentproto.GuestConfig

// MountInput describes one volume or host folder to attach.
type MountInput struct {
	Volume      string // koto volume name, or ""
	VolumePath  string // ext4 file for Volume
	HostPath    string // host folder, packed into ScratchPath when Volume is ""
	ScratchPath string // where a packed host folder is written
	Dest        string
	RO          bool
}

// TmpfsInput describes one memory-backed folder.
type TmpfsInput struct {
	Path      string
	SizeBytes int64
}

// ConfigInput is everything needed to build the drives and the config drive.
type ConfigInput struct {
	Hostname        string
	Command         []string
	User            string
	WorkingDir      string
	Env             []string
	StopSignal      string
	RootfsPath      string
	ConfigDrivePath string
	SeedDir         string
	Mounts          []MountInput
	Tmpfs           []TmpfsInput
}

// DefaultDNS is written to resolv.conf when the VM has no DNS setting.
var DefaultDNS = []string{"1.1.1.1", "8.8.8.8"}

// BuildConfigDrive writes koto.json into an ext4 image and returns the drives to attach.
// Host folders are packed into fresh ext4 images. Guest writes do not go back to the host.
func BuildConfigDrive(in ConfigInput) ([]FCDrive, error) {
	if _, err := util.LookTool("mkfs.ext4"); err != nil {
		return nil, err
	}
	drives := []FCDrive{
		{ID: "rootfs", Path: in.RootfsPath, IsRoot: true, IsReadOnly: true},
		{ID: "config", Path: in.ConfigDrivePath, IsReadOnly: true},
	}
	gc := GuestConfig{
		Hostname:   in.Hostname,
		Command:    in.Command,
		User:       in.User,
		WorkingDir: in.WorkingDir,
		Env:        in.Env,
		DNS:        DefaultDNS,
		StopSignal: in.StopSignal,
	}
	for i, m := range in.Mounts {
		if i > 23 {
			return nil, errs.Fail(errs.ExitUsage, "too many drives: v1 supports up to 24 volumes per vm")
		}
		dev := fmt.Sprintf("/dev/vd%c", 'c'+i)
		path := m.VolumePath
		if m.Volume == "" {
			path = m.ScratchPath
			mib := (util.DirSize(m.HostPath) >> 20) + 33
			if err := util.RunTool("mkfs.ext4", "-q", "-F", "-d", m.HostPath, path, fmt.Sprintf("%dM", mib)); err != nil {
				return nil, err
			}
		}
		drives = append(drives, FCDrive{ID: fmt.Sprintf("vol%d", i), Path: path, IsReadOnly: m.RO})
		gc.Mounts = append(gc.Mounts, GuestMount{Device: dev, Path: m.Dest, RO: m.RO, FSType: "ext4"})
	}
	for _, t := range in.Tmpfs {
		gc.Mounts = append(gc.Mounts, GuestMount{Device: "tmpfs", Path: t.Path, FSType: "tmpfs", SizeBytes: t.SizeBytes})
	}
	_ = os.RemoveAll(in.SeedDir)
	if err := os.MkdirAll(in.SeedDir, 0o700); err != nil {
		return nil, errs.Fail(errs.ExitFailed, "%v", err)
	}
	if err := util.WriteJSON(filepath.Join(in.SeedDir, "koto.json"), &gc); err != nil {
		return nil, errs.Fail(errs.ExitFailed, "%v", err)
	}
	err := util.RunTool("mkfs.ext4", "-q", "-F", "-O", "^has_journal", "-d", in.SeedDir, in.ConfigDrivePath, "8M")
	_ = os.RemoveAll(in.SeedDir)
	if err != nil {
		return nil, err
	}
	return drives, nil
}

// BaseBootArgs are the kernel arguments that every VM uses.
const BaseBootArgs = "console=ttyS0 reboot=k panic=1 pci=off i8042.noaux i8042.nomux i8042.nopnp i8042.dumbkbd ro root=/dev/vda rootfstype=squashfs init=/koto-init"

// BootArgs joins the base arguments, the per-VM extra arguments and the optional ip= argument.
func BootArgs(extra, ipArg string) string {
	args := BaseBootArgs
	if extra != "" {
		args += " " + strings.ReplaceAll(strings.ReplaceAll(extra, "\n", " "), "\r", " ")
	}
	return args + ipArg
}

// IPArg returns the kernel ip= argument for a static guest address, or "" when none is needed.
func IPArg(ip, gateway, mask, hostname string) string {
	if ip == "" {
		return ""
	}
	return fmt.Sprintf(" ip=%s::%s:%s:%s:eth0:off", ip, gateway, mask, hostname)
}
