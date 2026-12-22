package snapshot

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/util"
)

// restoreOptions is the parsed flag set of `koto snapshot restore`.
type restoreOptions struct {
	memBackend    string
	memPath       string
	hugePages     string
	vsockOverride string
	resume        bool
	clockRealtime bool
	trackDirty    bool
	enableDiff    bool
	driveSpecs    []string
	pmemSpecs     []string
	netSpecs      []string
}

// validateRestore is the pre-validation gate for snapshot restore: it checks
// the flags, the snapshot files and metadata, and every override, and
// returns the Firecracker load parameters to persist. restore() runs it
// before RequireRoot, PrepareRestore (host network setup), writing
// restore-opts.json, or starting the supervisor, so a bad restore request
// fails with no side effects instead of half-configuring the host and then
// dying inside Firecracker.
func validateRestore(v *VMInfo, label string, o restoreOptions) (fc.SnapshotLoadParams, error) {
	var params fc.SnapshotLoadParams
	if err := util.ValidName("snapshot", label); err != nil {
		return params, err
	}
	memBackend := o.memBackend
	if memBackend == "" {
		memBackend = "File"
	}
	if memBackend != "File" && memBackend != "Uffd" && memBackend != "SharedMemfd" {
		return params, errs.Fail(errs.ExitUsage, "invalid --mem-backend %q (File, Uffd or SharedMemfd)", memBackend)
	}
	if o.hugePages != "" && o.hugePages != "Snapshot" && !fc.IsValidHugePages(o.hugePages) {
		return params, errs.Fail(errs.ExitUsage, "invalid --huge-pages %q (Snapshot, None, Transparent or 2M)", o.hugePages)
	}
	// Swagger SnapshotLoadParams.huge_pages: explicit hugetlbfs
	// (2M) pages require the Uffd or SharedMemfd memory backend.
	if o.hugePages == "2M" && memBackend == "File" {
		return params, errs.Fail(errs.ExitUsage,
			"--huge-pages 2M requires --mem-backend Uffd or SharedMemfd (explicit hugetlbfs pages cannot use the File backend)")
	}
	if o.enableDiff && !o.trackDirty {
		return params, errs.Fail(errs.ExitUsage,
			"--diff (enable_diff_snapshots) requires --track-dirty-pages; diff snapshots need dirty-page tracking")
	}
	if o.memPath != "" && (!filepath.IsAbs(o.memPath) || filepath.Clean(o.memPath) != o.memPath) {
		return params, errs.Fail(errs.ExitUsage, "invalid --mem-path %q (want a canonical absolute path)", o.memPath)
	}

	driveOverrides, err := parsePathOverrides("--drive-override", o.driveSpecs)
	if err != nil {
		return params, err
	}
	pmemOverrides, err := parsePathOverrides("--pmem-override", o.pmemSpecs)
	if err != nil {
		return params, err
	}
	netOverrides, err := parseNetOverrides(o.netSpecs)
	if err != nil {
		return params, err
	}
	if o.vsockOverride != "" {
		if err := validateVsockOverride(o.vsockOverride); err != nil {
			return params, err
		}
	}

	snap := snapDir(v.Name, label)
	if err := checkSnapshotFile(v.Name, label, filepath.Join(snap, "vmstate"), "vmstate"); err != nil {
		return params, err
	}
	if err := checkSnapshotMeta(v, label, filepath.Join(snap, "snapshot.json")); err != nil {
		return params, err
	}

	backendPath := o.memPath
	if backendPath == "" {
		if memBackend == "Uffd" || memBackend == "SharedMemfd" {
			// No external handler named: koto's own handler serves
			// the faults from the snapshot mem file (supervisor
			// binds this socket before snapshot/load).
			backendPath = ManagedUFFDSocket(v.Name)
		} else {
			backendPath = filepath.Join(snap, "mem")
		}
	}
	if err := checkMemBackend(v.Name, label, memBackend, backendPath, o.memPath != ""); err != nil {
		return params, err
	}

	params = fc.SnapshotLoadParams{
		SnapshotPath: filepath.Join(snap, "vmstate"),
		MemBackend: &fc.MemBackend{
			BackendType: memBackend,
			BackendPath: backendPath,
		},
		EnableDiffSnapshots: o.enableDiff,
		TrackDirtyPages:     o.trackDirty,
		ResumeVM:            o.resume,
		ClockRealtime:       o.clockRealtime,
		HugePages:           o.hugePages,
		NetworkOverrides:    netOverrides,
	}
	for _, ov := range driveOverrides {
		params.DriveOverrides = append(params.DriveOverrides, fc.DriveOverride{DriveID: ov.id, PathOnHost: ov.path})
	}
	for _, ov := range pmemOverrides {
		params.PmemOverrides = append(params.PmemOverrides, fc.PmemOverride{ID: ov.id, PathOnHost: ov.path})
	}
	if o.vsockOverride != "" {
		params.VsockOverride = &fc.VsockOverride{UDSPath: o.vsockOverride}
	}
	return params, nil
}

// checkSnapshotFile requires one snapshot payload file to be present,
// readable, regular and non-empty. A missing vmstate keeps the historical
// NotFound for the whole snapshot.
func checkSnapshotFile(vmName, label, path, kind string) error {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			if kind == "vmstate" {
				return errs.NotFound("snapshot", vmName+"/"+label)
			}
			return errs.Fail(errs.ExitFailed, "snapshot %s/%s is incomplete: %s file %s is missing", vmName, label, kind, path)
		}
		if errors.Is(err, fs.ErrPermission) {
			return errs.Fail(errs.ExitFailed, "snapshot %s/%s %s file %s is not readable; try sudo", vmName, label, kind, path)
		}
		return errs.Fail(errs.ExitFailed, "snapshot %s/%s %s file %s: %v", vmName, label, kind, path, err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return errs.Fail(errs.ExitFailed, "snapshot %s/%s is incomplete: %s file %s is not a non-empty regular file", vmName, label, kind, path)
	}
	return nil
}

// checkSnapshotMeta requires snapshot.json to be present and parseable and
// to describe this VM at its current shape. The image/CPU/memory rule
// mirrors snapshot import: the vmstate embeds the machine shape, so
// restoring into a resized or re-imaged record would leave the record
// describing a different VM than the one that resumes. Legacy metadata
// without the version fields is still accepted; a corrupt or mismatched
// record is not silently ignored.
func checkSnapshotMeta(v *VMInfo, label, path string) error {
	var meta Meta
	if err := readMeta(path, &meta); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return errs.Fail(errs.ExitFailed, "snapshot %s/%s has no snapshot.json; compatibility cannot be verified (re-create or re-import it)", v.Name, label)
		}
		if errors.Is(err, fs.ErrPermission) {
			return errs.Fail(errs.ExitFailed, "snapshot %s/%s metadata %s is not readable; try sudo", v.Name, label, path)
		}
		return errs.Fail(errs.ExitFailed, "snapshot %s/%s metadata %s is corrupt: %v", v.Name, label, path, err)
	}
	if meta.VM != "" && meta.VM != v.Name {
		return errs.Fail(errs.ExitFailed, "snapshot %s/%s belongs to vm %s, not %s", v.Name, label, meta.VM, v.Name)
	}
	if meta.Label != "" && meta.Label != label {
		return errs.Fail(errs.ExitFailed, "snapshot %s/%s metadata names label %q", v.Name, label, meta.Label)
	}
	if meta.Type != "" && meta.Type != "Full" && meta.Type != "Diff" {
		return errs.Fail(errs.ExitFailed, "snapshot %s/%s has unknown type %q (Full or Diff)", v.Name, label, meta.Type)
	}
	if meta.SnapshotVersion != "" && meta.SnapshotVersion != SnapshotFormatVersion {
		return errs.Fail(errs.ExitFailed, "snapshot %s/%s format %s is incompatible with Firecracker %s (snapshot format %s)", v.Name, label, meta.SnapshotVersion, fc.TargetVersion, SnapshotFormatVersion)
	}
	if meta.CPUs > 0 && v.CPUs > 0 && meta.CPUs != v.CPUs {
		return errs.Fail(errs.ExitFailed, "snapshot %s/%s was taken with %d CPUs but vm %s now has %d; resize the vm back or take a new snapshot", v.Name, label, meta.CPUs, v.Name, v.CPUs)
	}
	if meta.MemoryMiB > 0 && v.MemoryMiB > 0 && meta.MemoryMiB != v.MemoryMiB {
		return errs.Fail(errs.ExitFailed, "snapshot %s/%s was taken with %d MiB but vm %s now has %d MiB; resize the vm back or take a new snapshot", v.Name, label, meta.MemoryMiB, v.Name, v.MemoryMiB)
	}
	if meta.Image != "" && v.Image != "" && meta.Image != v.Image {
		return errs.Fail(errs.ExitFailed, "snapshot %s/%s was taken from image %q but vm %s now uses %q", v.Name, label, meta.Image, v.Name, v.Image)
	}
	return nil
}

// checkMemBackend validates the memory backend path for its type.
// File backs guest memory with a regular file. Uffd and SharedMemfd
// both name a page-fault handler Unix socket — SharedMemfd is Uffd
// plus the guest-memory memfd, not a file (docs/snapshotting/
// shared-memfd.md) — so the snapshot's mem file can never serve as
// their backend path. With no --mem-path, koto's managed handler
// socket is used and the snapshot mem file must exist for it to serve
// from.
func checkMemBackend(vmName, label, memBackend, backendPath string, userSupplied bool) error {
	if memBackend == "Uffd" || memBackend == "SharedMemfd" {
		if !userSupplied || backendPath == ManagedUFFDSocket(vmName) {
			return checkSnapshotFile(vmName, label, filepath.Join(snapDir(vmName, label), "mem"), "mem")
		}
		if !filepath.IsAbs(backendPath) || len(backendPath) > 107 {
			return errs.Fail(errs.ExitUsage,
				"invalid --mem-path %q for %s: want an absolute Unix socket path of at most 107 bytes (or omit --mem-path to use koto's built-in page-fault handler)",
				backendPath, memBackend)
		}
		info, err := os.Stat(backendPath)
		if err != nil {
			return errs.Fail(errs.ExitUsage,
				"invalid --mem-path %q for %s: %v (the external page-fault handler must already be listening; omit --mem-path to use koto's built-in handler)",
				backendPath, memBackend, err)
		}
		if info.Mode()&os.ModeSocket == 0 {
			return errs.Fail(errs.ExitUsage,
				"invalid --mem-path %q for %s: not a Unix socket (the backend path names the page-fault handler socket, not the mem file)",
				backendPath, memBackend)
		}
		if info.Mode().Perm()&0o600 == 0 {
			return errs.Fail(errs.ExitUsage,
				"invalid --mem-path %q for %s: socket has no read/write permission bits; Firecracker could not connect",
				backendPath, memBackend)
		}
		return nil
	}
	if userSupplied {
		info, err := os.Stat(backendPath)
		if err != nil {
			return errs.Fail(errs.ExitUsage, "invalid --mem-path %q: %v", backendPath, err)
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return errs.Fail(errs.ExitUsage, "invalid --mem-path %q: not a non-empty regular file", backendPath)
		}
		return nil
	}
	return checkSnapshotFile(vmName, label, backendPath, "mem")
}

type pathOverride struct{ id, path string }

// parsePathOverrides parses ID=PATH drive/pmem override specs, rejecting
// malformed specs, duplicate IDs, and paths that cannot back a device.
func parsePathOverrides(flag string, specs []string) ([]pathOverride, error) {
	var out []pathOverride
	seen := map[string]bool{}
	for _, spec := range specs {
		id, p, ok := strings.Cut(spec, "=")
		if !ok || id == "" || p == "" {
			return nil, errs.Fail(errs.ExitUsage, "invalid %s %q (want ID=PATH)", flag, spec)
		}
		// The override id must be the canonical Firecracker device
		// id ([A-Za-z0-9_]+): a hyphenated spelling never matches
		// the device in the snapshot and Firecracker rejects it.
		if !fc.ValidID(id) {
			return nil, errs.Fail(errs.ExitUsage, "invalid %s %q: id %q must match [A-Za-z0-9_]+ (the canonical Firecracker id, e.g. %q)", flag, spec, id, fc.SanitizeID(id))
		}
		if !filepath.IsAbs(p) || filepath.Clean(p) != p {
			return nil, errs.Fail(errs.ExitUsage, "invalid %s %q: path %q must be a canonical absolute path", flag, spec, p)
		}
		if seen[id] {
			return nil, errs.Fail(errs.ExitUsage, "duplicate %s for id %q", flag, id)
		}
		seen[id] = true
		info, err := os.Stat(p)
		if err != nil {
			return nil, errs.Fail(errs.ExitUsage, "invalid %s %q: %v", flag, spec, err)
		}
		if !info.Mode().IsRegular() && info.Mode()&os.ModeDevice == 0 {
			return nil, errs.Fail(errs.ExitUsage, "invalid %s %q: %s is not a regular file or device", flag, spec, p)
		}
		out = append(out, pathOverride{id: id, path: p})
	}
	return out, nil
}

// parseNetOverrides parses ID=HOSTDEV network override specs. The host
// device itself is not required to exist yet: PrepareRestore creates the
// VM's tap after pre-validation, and an override may legitimately name it.
func parseNetOverrides(specs []string) ([]fc.NetworkOverride, error) {
	var out []fc.NetworkOverride
	seen := map[string]bool{}
	for _, spec := range specs {
		id, dev, ok := strings.Cut(spec, "=")
		if !ok || id == "" || !validHostDev(dev) {
			return nil, errs.Fail(errs.ExitUsage, "invalid --network-override %q (want ID=HOSTDEV)", spec)
		}
		if !fc.ValidID(id) {
			return nil, errs.Fail(errs.ExitUsage, "invalid --network-override %q: iface_id %q must match [A-Za-z0-9_]+ (the canonical Firecracker id, e.g. %q)", spec, id, fc.SanitizeID(id))
		}
		if seen[id] {
			return nil, errs.Fail(errs.ExitUsage, "duplicate --network-override for id %q", id)
		}
		seen[id] = true
		out = append(out, fc.NetworkOverride{IfaceID: id, HostDevName: dev})
	}
	return out, nil
}

// validHostDev checks the Linux interface-name shape (IFNAMSIZ-1 = 15).
func validHostDev(dev string) bool {
	if dev == "" || len(dev) > 15 {
		return false
	}
	for _, r := range dev {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.' || r == '_' || r == '-':
		default:
			return false
		}
	}
	return true
}

// validateVsockOverride checks the vsock UDS path Firecracker will bind:
// absolute, short enough for sun_path, in an existing directory, and not
// already occupied by a non-socket file.
func validateVsockOverride(uds string) error {
	if !filepath.IsAbs(uds) || filepath.Clean(uds) != uds || len(uds) > 100 {
		return errs.Fail(errs.ExitUsage, "invalid --vsock-override %q (want an absolute path of at most 100 bytes)", uds)
	}
	if info, err := os.Stat(filepath.Dir(uds)); err != nil || !info.IsDir() {
		return errs.Fail(errs.ExitUsage, "invalid --vsock-override %q: parent directory %s does not exist", uds, filepath.Dir(uds))
	}
	if info, err := os.Stat(uds); err == nil && info.Mode()&os.ModeSocket == 0 {
		return errs.Fail(errs.ExitUsage, "invalid --vsock-override %q: path exists and is not a socket", uds)
	}
	return nil
}
