// Package bootcfg builds boot arguments and Firecracker drives for a microVM.
// Official boot: kernel + rootfs /sbin/init default, boot_args init= can change it. No config drive, no guest agent.
package bootcfg

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/util"
)

// FCDrive is a drive entry for the Firecracker v1.19.0 API.
type FCDrive struct {
	ID          string            `json:"drive_id"`
	Path        string            `json:"path_on_host,omitempty"` // omitted for socket (vhost-user) drives
	IsRoot      bool              `json:"is_root_device"`
	IsReadOnly  bool              `json:"is_read_only,omitempty"` // omitted for socket drives / writable (FC default false)
	PartUUID    string            `json:"partuuid,omitempty"`
	IOEngine    string            `json:"io_engine,omitempty"`
	CacheType   string            `json:"cache_type,omitempty"`
	NumQueues   int               `json:"num_queues,omitempty"`
	BlkSize     int               `json:"blk_size,omitempty"`
	Discard     bool              `json:"discard,omitempty"`
	ImageFormat string            `json:"image_format,omitempty"`
	DmbSizeMiB  int               `json:"dmb_size_mib,omitempty"`
	Topology    *fc.DriveTopology `json:"topology,omitempty"`
	Socket      string            `json:"socket,omitempty"`
	RateLimiter *fc.RateLimiter   `json:"rate_limiter,omitempty"`
}

// MountInput describes one volume or host folder to attach.
type MountInput struct {
	DriveID     string // optional explicit Firecracker drive_id (default volN)
	Volume      string // koto volume name, or ""
	VolumePath  string // ext4 or squashfs file for Volume
	HostPath    string // host folder, packed into ScratchPath when Volume is ""
	ScratchPath string // where a packed host folder is written
	Dest        string
	FSType      string // ext4 | squashfs | raw (default ext4)
	RO          bool
	IOEngine    string
	CacheType   string
	NumQueues   int
	BlkSize     int
	Discard     bool
	ImageFormat string
	DmbSizeMiB  int
	PartUUID    string
	RateLimiter *fc.RateLimiter
	Topology    *fc.DriveTopology
	IsRoot      bool
	Socket      string // vhost-user-block socket; no backing file
}

// DriveInput is everything needed to build the Firecracker drive
// list: rootfs, volume/host-folder drives, writable overlay. No
// config drive, no guest agent: env/command/user/tmpfs are guest
// /sbin/init + fstab territory, never host-injected.
type DriveInput struct {
	RootfsPath          string
	RootReadWrite       bool
	WritableOverlayPath string // ext4 volume file for persistent overlay upper
	Mounts              []MountInput
	RootRateLimiter     *fc.RateLimiter
}

// BootArgsOptions configures kernel command-line assembly for Firecracker v1.19.0.
type BootArgsOptions struct {
	Extra      string
	IPArg      string
	PCIEnabled bool   // omit pci=off when pcie_hotplug_ports > 0 or passthrough is configured
	InitPath   string // default "/sbin/init"; boot_args init= in Extra overrides
	RootFSType string // default "squashfs" (or "ext4")
	ReadWrite  bool   // use rw instead of ro when rootfs is writable ext4
}

// BuildDrives returns Firecracker drives to attach (root + volumes + overlay).
// Host folders are packed into fresh ext4 images.
func BuildDrives(in DriveInput) ([]FCDrive, error) {
	if err := validateDriveInput(in); err != nil {
		return nil, err
	}
	if _, err := util.LookTool("mkfs.ext4"); err != nil {
		return nil, err
	}
	drives := []FCDrive{
		{ID: "rootfs", Path: in.RootfsPath, IsRoot: true, IsReadOnly: !in.RootReadWrite, RateLimiter: in.RootRateLimiter},
	}
	for i, m := range in.Mounts {
		if i > 23 {
			return nil, errs.Fail(errs.ExitUsage, "too many drives: v1 supports up to 24 volumes per vm")
		}
		path := m.VolumePath
		if m.Socket != "" {
			path = ""
		} else if m.Volume == "" && path == "" {
			path = m.ScratchPath
			mib := (util.DirSize(m.HostPath) >> 20) + 33
			if err := util.RunTool("mkfs.ext4", "-q", "-F", "-d", m.HostPath, path, fmt.Sprintf("%dM", mib)); err != nil {
				return nil, err
			}
		}
		fsType := strings.ToLower(m.FSType)
		if fsType == "" {
			if strings.HasSuffix(path, ".squashfs") {
				fsType = "squashfs"
			} else {
				fsType = "ext4"
			}
		}
		ro := m.Socket == "" && (m.RO || fsType == "squashfs")
		id := m.DriveID
		if id == "" {
			id = fmt.Sprintf("vol%d", i)
		}
		drives = append(drives, FCDrive{
			ID:          id,
			Path:        path,
			IsRoot:      m.IsRoot,
			IsReadOnly:  ro,
			PartUUID:    m.PartUUID,
			IOEngine:    m.IOEngine,
			CacheType:   m.CacheType,
			NumQueues:   m.NumQueues,
			BlkSize:     m.BlkSize,
			Discard:     m.Discard,
			ImageFormat: m.ImageFormat,
			DmbSizeMiB:  m.DmbSizeMiB,
			RateLimiter: m.RateLimiter,
			Topology:    m.Topology,
			Socket:      m.Socket,
		})
	}
	if in.WritableOverlayPath != "" {
		drives = append(drives, FCDrive{ID: "overlay", Path: in.WritableOverlayPath, IsReadOnly: false})
	}
	return drives, nil
}

// BaseBootArgs are the default kernel arguments when PCI is disabled and rootfs is squashfs.
const BaseBootArgs = "console=ttyS0 reboot=k panic=1 pci=off i8042.noaux i8042.nomux i8042.nopnp i8042.dumbkbd ro root=/dev/vda rootfstype=squashfs init=/sbin/init"

// BootArgs joins the base arguments, the per-VM extra arguments and the optional ip= argument.
func BootArgs(extra, ipArg string) string {
	return BuildBootArgs(BootArgsOptions{Extra: extra, IPArg: ipArg})
}

// BuildBootArgs constructs kernel boot args respecting Firecracker 1.19.0 PCIe hotplug and init options.
func BuildBootArgs(opts BootArgsOptions) string {
	parts := []string{"console=ttyS0", "reboot=k", "panic=1"}
	if !opts.PCIEnabled {
		parts = append(parts, "pci=off")
	}
	parts = append(parts, "i8042.noaux", "i8042.nomux", "i8042.nopnp", "i8042.dumbkbd")
	if opts.ReadWrite {
		parts = append(parts, "rw")
	} else {
		parts = append(parts, "ro")
	}
	fstype := opts.RootFSType
	if fstype == "" {
		fstype = "squashfs"
	}
	initPath := opts.InitPath
	if initPath == "" {
		initPath = "/sbin/init"
	}
	parts = append(parts, "root=/dev/vda", "rootfstype="+fstype)
	if !strings.Contains(" "+opts.Extra+" ", " init=") {
		parts = append(parts, "init="+initPath)
	}
	args := strings.Join(parts, " ")
	if opts.Extra != "" {
		args += " " + strings.ReplaceAll(strings.ReplaceAll(opts.Extra, "\n", " "), "\r", " ")
	}
	return args + opts.IPArg
}

// IPArg returns the kernel ip= argument for a static guest address, or "" when none is needed.
func IPArg(ip, gateway, mask, hostname string) string {
	if ip == "" {
		return ""
	}
	return fmt.Sprintf(" ip=%s::%s:%s:%s:eth0:off", ip, gateway, mask, hostname)
}

// validateDriveInput rejects drive config that would otherwise be
// silently dropped or fail as an opaque Firecracker/mkfs error:
// vhost-user socket drives with a backing file also set, relative
// socket paths, duplicate drive ids / guest mount points, and more
// drives than guest device letters (overlay included).
func validateDriveInput(in DriveInput) error {
	if in.RootfsPath == "" {
		return errs.Fail(errs.ExitUsage, "rootfs path is empty")
	}
	// /dev/vdc../dev/vdz = 24 slots; the writable overlay takes one.
	slots := len(in.Mounts)
	if in.WritableOverlayPath != "" {
		slots++
	}
	if slots > 24 {
		return errs.Fail(errs.ExitUsage, "too many drives: %d mounts + overlay exceed 24 guest device slots", len(in.Mounts))
	}
	if err := fc.ValidateRateLimiter("root drive rate_limiter", in.RootRateLimiter); err != nil {
		return err
	}
	ids := map[string]bool{"rootfs": true, "overlay": true}
	dests := map[string]bool{}
	for i, m := range in.Mounts {
		if m.Socket != "" {
			if !filepath.IsAbs(m.Socket) {
				return errs.Fail(errs.ExitUsage, "drive %d: vhost-user socket %q must be an absolute path", i, m.Socket)
			}
			if m.Volume != "" || m.VolumePath != "" || m.HostPath != "" {
				return errs.Fail(errs.ExitUsage, "drive %d: socket (vhost-user) and volume/host path are mutually exclusive", i)
			}
		}
		// Exactly one backing source: a socket, a volume/host file
		// (VolumePath), or a host folder packed at start (HostPath).
		sources := 0
		for _, s := range []string{m.Socket, m.VolumePath, m.HostPath} {
			if s != "" {
				sources++
			}
		}
		if sources != 1 {
			return errs.Fail(errs.ExitUsage, "drive %d: exactly one drive source is required (socket, volume/host file or host folder), got %d", i, sources)
		}
		if m.IsRoot {
			return errs.Fail(errs.ExitUsage, "drive %d: is_root_device would be a second root device (the rootfs drive is always the root); remove is_root_device", i)
		}
		// drive_id is sanitized to the Firecracker id below
		// (api-data -> api_data), never rejected for hyphens.
		id := m.DriveID
		if id == "" {
			id = fmt.Sprintf("vol%d", i)
		}
		if ids[fc.SanitizeID(id)] {
			return errs.Fail(errs.ExitUsage, "duplicate drive_id %q (reserved ids rootfs/overlay belong to koto's own drives)", id)
		}
		ids[fc.SanitizeID(id)] = true
		if m.NumQueues < 0 {
			return errs.Fail(errs.ExitUsage, "drive %s: num_queues %d must be >= 1 (or 0 for the default single queue)", id, m.NumQueues)
		}
		if m.BlkSize != 0 && (m.BlkSize < 512 || m.BlkSize > 4096 || m.BlkSize&(m.BlkSize-1) != 0) {
			return errs.Fail(errs.ExitUsage, "drive %s: blk_size %d must be a power of two in 512..4096 (or 0 for the 512 default)", id, m.BlkSize)
		}
		if m.DmbSizeMiB != 0 && (m.DmbSizeMiB < 2 || m.DmbSizeMiB > 256 || m.DmbSizeMiB%2 != 0) {
			return errs.Fail(errs.ExitUsage, "drive %s: dmb_size_mib %d must be 0 or an even number 2..256", id, m.DmbSizeMiB)
		}
		if m.Discard {
			if m.Socket != "" {
				return errs.Fail(errs.ExitUsage, "drive %s: discard is not supported on a vhost-user (socket) drive", id)
			}
			if m.RO || strings.EqualFold(m.FSType, "squashfs") {
				return errs.Fail(errs.ExitUsage, "drive %s: discard requires a writable drive (it is read-only)", id)
			}
			if m.IOEngine == "Async" {
				return errs.Fail(errs.ExitUsage, "drive %s: discard requires the Sync io_engine", id)
			}
		}
		if err := fc.ValidateRateLimiter("drive "+id+" rate_limiter", m.RateLimiter); err != nil {
			return err
		}
		if m.Dest != "" {
			if !filepath.IsAbs(m.Dest) {
				return errs.Fail(errs.ExitUsage, "drive %s: mount dest %q must be an absolute guest path", id, m.Dest)
			}
			if dests[m.Dest] {
				return errs.Fail(errs.ExitUsage, "duplicate guest mount point %q", m.Dest)
			}
			dests[m.Dest] = true
		}
	}
	return nil
}
