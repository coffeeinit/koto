package vm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/util"
)

// EffectiveCPUs is the vCPU count boot sends: the stored value, or
// koto's create default (1) for a record that never set it.
func EffectiveCPUs(v *KotoVM) int {
	if v == nil || v.CPUs == 0 {
		return 1
	}
	return v.CPUs
}

// EffectiveMemoryMiB is the guest memory boot sends: the stored
// value, or koto's create default (256MiB) when unset.
func EffectiveMemoryMiB(v *KotoVM) int {
	if v == nil || v.MemoryMiB == 0 {
		return 256
	}
	return v.MemoryMiB
}

// reservedDriveIDs are drive_ids koto itself attaches at boot
// (bootcfg.BuildDrives): the rootfs and the
// writable overlay. A user drive with one of these ids would
// collide with koto's own PUT /drives call.
var reservedDriveIDs = map[string]bool{"rootfs": true, "config": true, "overlay": true}

var sbdfRe = regexp.MustCompile(`^([0-9a-fA-F]{4}:)?[0-9a-fA-F]{2}:[0-9a-fA-F]{2}\.[0-7]$`)

// validDMB mirrors the swagger DmbSizeMib: unset (0) or an even
// number in 2..256.
func validDMB(n int) bool { return n == 0 || (n >= 2 && n <= 256 && n%2 == 0) }

// ValidateRecordForBoot is the shared effective-config validator:
// it checks the record exactly as the supervisor will send it to
// Firecracker (defaults applied: 1 vCPU / 256MiB / vsock0 / CID 3 /
// eth0), so a value Firecracker would 400 at InstanceStart fails
// earlier, naming the field. It is pure shape validation — host
// path existence is the supervisor's preflight, not this function's,
// so config apply/import can run it on any machine.
//
// Callers: supervisor bootFresh + Supervise preflight, ApplyYMLRunProfile
// (run -f / apply hydration), vm config apply/validate import, and
// the vm config setters that mutate the record.
func ValidateRecordForBoot(v *KotoVM) error {
	if v == nil {
		return errs.Fail(errs.ExitUsage, "vm record is nil")
	}
	fail := func(format string, args ...any) error {
		if v.Name != "" {
			return errs.Fail(errs.ExitUsage, "vm %s: %s", v.Name, fmt.Sprintf(format, args...))
		}
		return errs.Fail(errs.ExitUsage, "%s", fmt.Sprintf(format, args...))
	}

	// Machine config.
	if v.CPUs < 0 || v.CPUs > 64 {
		return fail("vcpu_count %d must be 1..64", v.CPUs)
	}
	cpus := EffectiveCPUs(v)
	if v.SMT && cpus != 1 && cpus%2 != 0 {
		return fail("smt requires vcpu_count 1 or even, got %d", cpus)
	}
	// Arch memory cap: aarch64 Firecracker tops out at 1022GiB
	// (DRAM_MEM_MAX_SIZE); x86_64 upstream is effectively unbounded,
	// so koto's sane 1TiB cap applies. The record carries no arch,
	// so the host GOARCH is the arch Firecracker will run as.
	memCap := util.MaxMemoryMiBForArch(runtime.GOARCH)
	if v.MemoryMiB < 0 || (v.MemoryMiB > 0 && v.MemoryMiB < 16) || v.MemoryMiB > memCap {
		return fail("mem_size_mib %d must be 16..%d on %s", v.MemoryMiB, memCap, runtime.GOARCH)
	}
	mem := EffectiveMemoryMiB(v)
	if v.HugePages != "" && !fc.IsValidHugePages(v.HugePages) {
		return fail("huge_pages %q must be None|Transparent|2M", v.HugePages)
	}
	if (v.HugePages == "2M" || v.HugePages == "Transparent") && mem%2 != 0 {
		return fail("huge_pages %s requires even mem_size_mib, got %d", v.HugePages, mem)
	}
	if v.CPUTemplate != "" && !fc.IsValidCPUTemplate(v.CPUTemplate) {
		return fail("cpu_template %q is not a Firecracker template (x86_64: None|C3|T2|T2S|T2CL|T2A, aarch64: None|V1N1)", v.CPUTemplate)
	}
	if v.CPUTemplate != "" && v.CPUTemplate != "None" && v.CustomCPUConfig != nil {
		return fail("cpu_template %q and cpu-config (custom CPU template) are both set; Firecracker applies one — remove cpu_template or the cpu-config", v.CPUTemplate)
	}
	if v.PCIeHotplugPorts < 0 || v.PCIeHotplugPorts > 31 {
		return fail("pcie_hotplug_ports %d must be 0..31", v.PCIeHotplugPorts)
	}
	if v.MemBackendType != "" && v.MemBackendType != "SharedMemfd" {
		return fail("mem_backend %q: machine-config accepts SharedMemfd only (File/Uffd are snapshot-load backends)", v.MemBackendType)
	}

	// Balloon / memory hotplug.
	if b := v.Balloon; b != nil {
		if b.TargetMiB < 0 || b.TargetMiB > mem {
			return fail("balloon amount_mib %d must be 0..mem_size_mib (%d)", b.TargetMiB, mem)
		}
		if b.StatsPollingIntervalS < 0 || b.StatsPollingIntervalS > 65535 {
			return fail("balloon stats_polling_interval_s %d must be 0..65535", b.StatsPollingIntervalS)
		}
	}
	if h := v.MemoryHotplug; h != nil {
		if err := validateHotplug(h); err != nil {
			return fail("%v", err)
		}
	}

	// Rate limiters that are not tied to a device below.
	for _, rl := range []struct {
		where string
		rl    *fc.RateLimiter
	}{
		{"root drive rate_limiter", v.RootRateLimiter},
		{"eth0 rx_rate_limiter", v.RxRateLimiter},
		{"eth0 tx_rate_limiter", v.TxRateLimiter},
	} {
		if err := fc.ValidateRateLimiter(rl.where, rl.rl); err != nil {
			return fail("%v", err)
		}
	}
	if v.Entropy != nil && !v.Entropy.Enabled && v.Entropy.RateLimiter != nil {
		return fail("entropy is disabled (enabled: false) but entropy.rate_limiter is set; the limiter would never apply — remove it or enable entropy")
	}
	if v.Entropy != nil && v.Entropy.Enabled {
		if err := fc.ValidateRateLimiter("entropy rate_limiter", v.Entropy.RateLimiter); err != nil {
			return fail("%v", err)
		}
	}
	if v.Serial != nil && v.Serial.RateLimiter != nil {
		// Serial rate_limiter is a single TokenBucket on the wire;
		// an ops bucket would be silently dropped at boot.
		if v.Serial.RateLimiter.Ops != nil {
			return fail("serial rate_limiter is a single token bucket; the ops bucket has no serial equivalent (remove serial.rate_limiter.ops)")
		}
		if err := fc.ValidateRateLimiter("serial rate_limiter", v.Serial.RateLimiter); err != nil {
			return fail("%v", err)
		}
	}

	// Drives (mounts). Koto always attaches its own rootfs drive as
	// the root device, so any extra root is a second root.
	driveIDs := map[string]string{} // effective id -> first raw id
	for i, m := range v.Mounts {
		// A mount with drive_id rootfs + is_root_device is the
		// record's representation of koto's own root drive (older /
		// imported records carry it); it is not a second root and
		// needs no source. Supervisor skips it when building drives.
		isRootDrive := m.DriveID == "rootfs" && m.IsRoot
		where := fmt.Sprintf("drive[%d]", i)
		if m.DriveID != "" {
			where = "drive " + m.DriveID
			// Hyphenated ids (api-data) are sanitized to the
			// Firecracker id (api_data), never rejected.
			if reservedDriveIDs[fc.SanitizeID(m.DriveID)] && !isRootDrive {
				return fail("%s: drive_id %q is reserved for koto's own %s drive; pick another id", where, m.DriveID, fc.SanitizeID(m.DriveID))
			}
		}
		effID := effectiveDriveID(m, i)
		if prev, dup := driveIDs[effID]; dup {
			return fail("drive_id %q duplicates %q after sanitizing to a Firecracker id (%q); rename one", m.DriveID, prev, effID)
		}
		driveIDs[effID] = m.DriveID
		if m.IsRoot && !isRootDrive {
			return fail("%s: is_root_device would be a second root device (koto's rootfs drive is always the root); remove is_root_device", where)
		}
		sources := 0
		for _, s := range []string{m.Volume, m.HostPath, m.PathOnHost, m.Socket} {
			if s != "" {
				sources++
			}
		}
		if sources != 1 && !(isRootDrive && sources == 0) {
			return fail("%s: exactly one drive source is required (volume, host path, path_on_host or socket), got %d", where, sources)
		}
		if m.Socket != "" && !filepath.IsAbs(m.Socket) {
			return fail("%s: vhost-user socket %q must be an absolute path", where, m.Socket)
		}
		if m.Socket != "" {
			// Upstream VhostUserBlockConfig accepts only drive_id,
			// partuuid, is_root_device, cache_type and socket; every
			// virtio-block field below makes Firecracker reject the
			// drive (or would be silently dropped), so name it here.
			for _, bad := range []struct {
				field string
				set   bool
			}{
				{"io_engine", m.IOEngine != ""},
				{"num_queues", m.NumQueues != 0},
				{"blk_size", m.BlkSize != 0},
				{"image_format", m.ImageFormat != ""},
				{"rate_limiter", m.RateLimiter != nil},
				{"dmb_size_mib", m.DmbSizeMiB != 0},
				{"is_read_only", m.RO},
				{"topology", m.Topology != nil},
			} {
				if bad.set {
					return fail("%s: %s is not supported on a vhost-user (socket) drive (allowed: drive_id, partuuid, is_root_device, cache_type, socket); remove %s", where, bad.field, bad.field)
				}
			}
		}
		if m.NumQueues < 0 || m.NumQueues > cpus {
			return fail("%s: num_queues %d must be 1..vcpu_count (%d), or 0 for the default single queue", where, m.NumQueues, cpus)
		}
		if m.BlkSize != 0 && (m.BlkSize < 512 || m.BlkSize > 4096 || m.BlkSize&(m.BlkSize-1) != 0) {
			return fail("%s: blk_size %d must be a power of two in 512..4096 (or 0 for the 512 default)", where, m.BlkSize)
		}
		if !validDMB(m.DmbSizeMiB) {
			return fail("%s: dmb_size_mib %d must be 0 or an even number 2..256", where, m.DmbSizeMiB)
		}
		if m.IOEngine != "" && !fc.InEnum(fc.DriveIOEngines, m.IOEngine) {
			return fail("%s: io_engine %q must be Sync|Async", where, m.IOEngine)
		}
		if m.CacheType != "" && !fc.InEnum(fc.DriveCacheTypes, m.CacheType) {
			return fail("%s: cache_type %q must be Unsafe|Writeback", where, m.CacheType)
		}
		if m.ImageFormat != "" && !fc.InEnum(fc.DriveImageFormats, m.ImageFormat) {
			return fail("%s: image_format %q must be Raw|Vmdk", where, m.ImageFormat)
		}
		if m.ImageFormat == "Vmdk" && (!m.RO || m.IOEngine == "Async") {
			return fail("%s: image_format Vmdk must be read-only with the Sync io_engine", where)
		}
		if m.Discard {
			if m.Socket != "" {
				return fail("%s: discard is not supported on a vhost-user (socket) drive", where)
			}
			if m.RO || strings.EqualFold(m.FSType, "squashfs") {
				return fail("%s: discard requires a writable drive (it is read-only)", where)
			}
			if m.IOEngine == "Async" {
				return fail("%s: discard requires the Sync io_engine", where)
			}
		}
		if t := m.Topology; t != nil &&
			(t.PhysicalBlockExp < 0 || t.AlignmentOffset < 0 || t.MinIOSize < 0 || t.OptIOSize < 0) {
			return fail("%s: topology values must be >= 0", where)
		}
		if err := fc.ValidateRateLimiter(where+" rate_limiter", m.RateLimiter); err != nil {
			return fail("%v", err)
		}
	}

	// Pmem.
	pmemIDs := map[string]bool{}
	for i, p := range v.Pmem {
		where := fmt.Sprintf("pmem[%d]", i)
		if p.ID == "" {
			return fail("%s: id is required", where)
		}
		where = "pmem " + p.ID
		if pmemIDs[fc.SanitizeID(p.ID)] {
			return fail("%s: id %q is duplicated", where, p.ID)
		}
		pmemIDs[fc.SanitizeID(p.ID)] = true
		if p.RootDevice {
			return fail("%s: root_device would be a second root device (koto's rootfs drive is always the root); remove root_device", where)
		}
		if p.PathOnHost == "" {
			return fail("%s: path_on_host is required", where)
		}
		if err := fc.ValidateRateLimiter(where+" rate_limiter", p.RateLimiter); err != nil {
			return fail("%v", err)
		}
	}

	// Device passthrough.
	ptIDs := map[string]bool{}
	for i, d := range v.Passthrough {
		where := fmt.Sprintf("device-passthrough[%d]", i)
		if d.ID == "" {
			return fail("%s: id is required", where)
		}
		where = "device-passthrough " + d.ID
		if ptIDs[fc.SanitizeID(d.ID)] {
			return fail("%s: id %q is duplicated", where, d.ID)
		}
		ptIDs[fc.SanitizeID(d.ID)] = true
		if !sbdfRe.MatchString(d.PCIAddress) {
			return fail("%s: sbdf %q must be a PCI address like 0000:01:00.0 (or short 01:00.0)", where, d.PCIAddress)
		}
		// Swagger DevicePassthrough is id+sbdf only; these koto alias
		// fields have no Firecracker equivalent and would be silently
		// dropped at boot, so they are an error, never a no-op.
		for _, bad := range []struct {
			field string
			set   bool
		}{
			{"type", d.Type != ""},
			{"host_device", d.HostDevice != ""},
			{"iommu_group", d.IOMMUGroup != ""},
			{"msi_vectors", d.MSIVectors != 0},
			{"bar_size_mib", d.BarSizeMiB != 0},
		} {
			if bad.set {
				return fail("%s: %s is not a Firecracker device-passthrough field (swagger is id+sbdf only); remove %s", where, bad.field, bad.field)
			}
		}
	}

	// Network interfaces: eth0 is implicit (unless network none),
	// extras are explicit.
	if err := validateMAC("eth0 guest_mac", v.MAC); err != nil {
		return fail("%v", err)
	}
	if v.Eth0MTU != 0 && (v.Eth0MTU < 68 || v.Eth0MTU > 65535) {
		return fail("eth0 mtu %d must be 0 or 68..65535", v.Eth0MTU)
	}
	if !validDMB(v.Eth0DmbSizeMiB) {
		return fail("eth0 dmb_size_mib %d must be 0 or an even number 2..256", v.Eth0DmbSizeMiB)
	}
	ifaceIDs := map[string]bool{}
	if v.Network != "none" {
		ifaceIDs["eth0"] = true
	}
	for i, e := range v.ExtraInterfaces {
		where := fmt.Sprintf("network-interface[%d]", i)
		if e.ID == "" {
			return fail("%s: iface_id is required", where)
		}
		where = "network-interface " + e.ID
		if fc.SanitizeID(e.ID) == "eth0" {
			return fail("%s: iface_id eth0 is reserved for the primary interface; extra interfaces need another id", where)
		}
		if ifaceIDs[fc.SanitizeID(e.ID)] {
			return fail("%s: iface_id %q is duplicated", where, e.ID)
		}
		ifaceIDs[fc.SanitizeID(e.ID)] = true
		if e.HostDev == "" {
			return fail("%s: host_dev_name is required for an extra interface (user-managed host TAP)", where)
		}
		if err := validateMAC(where+" guest_mac", e.MAC); err != nil {
			return fail("%v", err)
		}
		if e.MTU != 0 && (e.MTU < 68 || e.MTU > 65535) {
			return fail("%s: mtu %d must be 0 or 68..65535", where, e.MTU)
		}
		if !validDMB(e.DmbSizeMiB) {
			return fail("%s: dmb_size_mib %d must be 0 or an even number 2..256", where, e.DmbSizeMiB)
		}
		if e.Queues < 0 {
			return fail("%s: queues %d must be >= 0", where, e.Queues)
		}
		if err := fc.ValidateRateLimiter(where+" rx_rate_limiter", e.RxRateLimiter); err != nil {
			return fail("%v", err)
		}
		if err := fc.ValidateRateLimiter(where+" tx_rate_limiter", e.TxRateLimiter); err != nil {
			return fail("%v", err)
		}
	}

	// Vsock (only when it will be configured).
	if !v.VsockDisabled {
		// vsock_id is sanitized like every device id (api-vsock
		// -> api_vsock); see CanonicalizeIDs.
		if v.VsockCID != 0 && (v.VsockCID < 3 || int64(v.VsockCID) > 4294967295) {
			return fail("vsock guest_cid %d must be 3..4294967295 (or 0 for the default 3)", v.VsockCID)
		}
		if !validDMB(v.VsockDmbMiB) {
			return fail("vsock dmb_size_mib %d must be 0 or an even number 2..256", v.VsockDmbMiB)
		}
	}

	// MMDS (only when enabled; boot PUTs /mmds/config + data).
	if v.MMDS != nil && v.MMDS.Enabled {
		m := v.MMDS
		if m.Version != "" && !fc.InEnum(fc.MmdsVersions, m.Version) {
			return fail("mmds version %q must be V1|V2", m.Version)
		}
		if m.IPv4Address != "" {
			ip := net.ParseIP(m.IPv4Address)
			ip4 := ip.To4()
			if ip4 == nil || ip4[0] != 169 || ip4[1] != 254 ||
				(ip4[2] == 0 && ip4[3] == 0) || (ip4[2] == 255 && ip4[3] == 255) {
				return fail("mmds ipv4_address %q must be a link-local 169.254.0.0/16 address (default 169.254.169.254)", m.IPv4Address)
			}
		}
		ifaces := m.Interfaces
		if len(ifaces) == 0 && v.Network != "none" {
			ifaces = []string{"eth0"}
		}
		// Empty ifaces on a network-none VM stays allowed here:
		// create -f with mmds.data and no network is an existing
		// shape (data seeded, no guest interface). Explicit refs
		// below must still exist.
		seen := map[string]bool{}
		for _, rawID := range ifaces {
			id := fc.SanitizeID(rawID)
			if seen[id] {
				return fail("mmds network_interfaces lists %q twice", rawID)
			}
			seen[id] = true
			if !ifaceIDs[id] {
				return fail("mmds network_interfaces %q does not exist on this vm (have %s)", rawID, ifaceList(ifaceIDs))
			}
		}
		if len(m.Data) > 0 {
			if _, err := json.Marshal(m.Data); err != nil {
				return fail("mmds data is not a JSON object: %v", err)
			}
		}
	}

	// Incompatibility matrix (Firecracker v1.19.0 upstream:
	// resources.rs compatible_with_passthrough_device/enclave and
	// nitro_enclave/enclave_builder.rs validate_supported_*).
	// Catching these here names both fields instead of an opaque
	// InstanceStart fault.
	enc, encErr := parseEnclaveRecord(v)
	if encErr != nil {
		return fail("%v", encErr)
	}
	hasBalloon := v.Balloon != nil
	hasHotplug := v.MemoryHotplug != nil
	hasPmem := len(v.Pmem) > 0
	hasPassthrough := len(v.Passthrough) > 0
	if hasPassthrough {
		switch {
		case strings.Contains(v.BootArgs, "pci=off"):
			return fail("device-passthrough requires PCI, but boot_args contains pci=off (Firecracker: passthrough devices attached, but PCI disabled); remove pci=off or device-passthrough")
		case hasBalloon:
			return fail("device-passthrough is not compatible with balloon (Firecracker: passthrough devices are not compatible with memory balloon device); remove one")
		case hasPmem:
			return fail("device-passthrough is not compatible with pmem (Firecracker: passthrough devices are not compatible with pmem device); remove one")
		case hasHotplug:
			return fail("device-passthrough is not compatible with memory-hotplug (virtio-mem) (Firecracker: passthrough devices are not compatible with memory hot-plugging device); remove one")
		}
	}
	if enc.enabled {
		switch {
		case hasBalloon:
			return fail("enclave is not compatible with balloon (no Nitro Enclave transport for balloon); remove balloon or enclave")
		case hasPmem:
			return fail("enclave is not compatible with pmem (no Nitro Enclave transport for pmem); remove pmem or enclave")
		case hasHotplug:
			return fail("enclave is not compatible with memory-hotplug (virtio-mem) (no Nitro Enclave transport for memory hotplug); remove memory-hotplug or enclave")
		case hasPassthrough:
			return fail("enclave is not compatible with device-passthrough (Firecracker: passthrough devices are not compatible with Enclave mode); remove device-passthrough or enclave")
		case v.HugePages != "" && v.HugePages != "None":
			return fail("enclave is not compatible with huge_pages %q (A Nitro Enclave does not support huge_pages); set huge_pages: None or remove enclave", v.HugePages)
		case v.TrackDirtyPages:
			return fail("enclave is not compatible with track_dirty_pages (A Nitro Enclave does not support track_dirty_pages); remove track_dirty_pages or enclave")
		case v.CPUTemplate != "" && v.CPUTemplate != "None":
			return fail("enclave is not compatible with cpu_template %q (A Nitro Enclave does not support cpu_template); remove cpu_template or enclave", v.CPUTemplate)
		case v.CustomCPUConfig != nil:
			return fail("enclave is not compatible with cpu-config (custom CPU template; A Nitro Enclave does not support cpu_template via PUT /cpu-config); remove cpu-config or enclave")
		case v.SMT:
			return fail("enclave is not compatible with smt (A Nitro Enclave does not support smt); remove smt or enclave")
		case v.PCIeHotplugPorts != 0:
			return fail("enclave is not compatible with pcie_hotplug_ports %d (A Nitro Enclave does not support pcie_hotplug_ports); set pcie_hotplug_ports: 0 or remove enclave", v.PCIeHotplugPorts)
		case v.MemBackendType != "":
			return fail("enclave is not compatible with mem_backend %q (A Nitro Enclave does not support mem_backend); remove mem_backend or enclave", v.MemBackendType)
		case mem%2 != 0:
			return fail("enclave requires even mem_size_mib (enclave RAM is donated in 2MiB regions), got %d", mem)
		}
		for _, m := range v.Mounts {
			if m.Socket != "" {
				return fail("enclave is not compatible with vhost-user (socket) drive %q (no Nitro Enclave transport for vhost-user block); remove the socket drive or enclave", m.DriveID)
			}
		}
		if !enc.direct && v.Entropy != nil && v.Entropy.Enabled {
			return fail("enclave confidential mode is not compatible with entropy (virtio-rng is disallowed in a confidential sandbox); remove entropy or use enclave direct_mode: true")
		}
		if err := validateEnclavePlacement(enc.cfg, cpus, mem); err != nil {
			return fail("%v", err)
		}
	}

	// dmb_size_mib only sizes a Device Memory Buffer for a
	// confidential enclave. On KVM (no enclave) and in direct mode
	// upstream rejects explicit sizes at attachment, so reject here.
	if !(enc.enabled && !enc.direct) {
		mode := "without enclave (KVM)"
		if enc.enabled {
			mode = "in enclave direct_mode (no DMB is used)"
		}
		type dmbField struct {
			where string
			n     int
		}
		fields := []dmbField{{"eth0", v.Eth0DmbSizeMiB}}
		if !v.VsockDisabled {
			fields = append(fields, dmbField{"vsock", v.VsockDmbMiB})
		}
		for _, m := range v.Mounts {
			fields = append(fields, dmbField{"drive " + m.DriveID, m.DmbSizeMiB})
		}
		for _, e := range v.ExtraInterfaces {
			fields = append(fields, dmbField{"network-interface " + e.ID, e.DmbSizeMiB})
		}
		for _, f := range fields {
			if f.n != 0 {
				return fail("%s dmb_size_mib %d cannot be set %s; dmb_size_mib is only for confidential enclaves (remove it, or enable enclave without direct_mode)", f.where, f.n, mode)
			}
		}
	}
	return nil
}

// enclaveRecord is the parsed enclave config of a record.
type enclaveRecord struct {
	enabled bool
	direct  bool
	cfg     fc.EnclaveConfig
}

// parseEnclaveRecord strict-decodes Enclave.Config into the swagger
// EnclaveConfig shape: an unknown key (typo) or wrong type is an
// error naming the field, never silently dropped on PUT /enclave.
func parseEnclaveRecord(v *KotoVM) (enclaveRecord, error) {
	var out enclaveRecord
	if v.Enclave == nil || !v.Enclave.Enabled {
		// A disabled enclave with a config is inert by the user's
		// explicit toggle; unknown keys still must not vanish if
		// it is later enabled, so validate the shape either way.
		if v.Enclave == nil || len(v.Enclave.Config) == 0 {
			return out, nil
		}
	}
	out.enabled = v.Enclave.Enabled
	if len(v.Enclave.Config) == 0 {
		return out, nil
	}
	raw, err := json.Marshal(v.Enclave.Config)
	if err != nil {
		return out, fmt.Errorf("enclave.config is not a JSON object: %v", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out.cfg); err != nil {
		return out, fmt.Errorf("enclave.config: %v (swagger EnclaveConfig fields: cpu_ids, debug_mode, direct_mode, cpu_overcommit, cpu_accounting, hotplug_mode, numa_nodes)", err)
	}
	out.direct = out.cfg.DirectMode
	return out, nil
}

// validateEnclavePlacement checks cpu_ids / numa_nodes against the
// machine config (swagger: cpu_ids count must equal vcpu_count;
// numa vCPU and memory totals must equal the machine config, parent
// NUMA ids unique, every node except the last — sorted by
// parent_numa — a multiple of 128MiB).
func validateEnclavePlacement(cfg fc.EnclaveConfig, cpus, mem int) error {
	if len(cfg.CPUIDs) > 0 {
		if len(cfg.CPUIDs) > 1024 {
			return fmt.Errorf("enclave cpu_ids has %d entries, must be 1..1024", len(cfg.CPUIDs))
		}
		if len(cfg.CPUIDs) != cpus {
			return fmt.Errorf("enclave cpu_ids count %d must equal vcpu_count %d", len(cfg.CPUIDs), cpus)
		}
		seen := map[int]bool{}
		for _, id := range cfg.CPUIDs {
			if id < 0 {
				return fmt.Errorf("enclave cpu_ids entry %d must be >= 0", id)
			}
			if seen[id] {
				return fmt.Errorf("enclave cpu_ids lists %d twice", id)
			}
			seen[id] = true
		}
	}
	if len(cfg.NumaNodes) > 0 {
		if len(cfg.NumaNodes) > 1024 {
			return fmt.Errorf("enclave numa_nodes has %d entries, must be 1..1024", len(cfg.NumaNodes))
		}
		nodes := append([]fc.EnclaveNumaNode(nil), cfg.NumaNodes...)
		sort.Slice(nodes, func(i, j int) bool { return nodes[i].ParentNuma < nodes[j].ParentNuma })
		seen := map[int]bool{}
		vcpuSum, memSum := 0, 0
		for i, n := range nodes {
			if n.ParentNuma < 0 || n.ParentNuma > 4096 {
				return fmt.Errorf("enclave numa_nodes[%d] parent_numa %d must be 0..4096", i, n.ParentNuma)
			}
			if seen[n.ParentNuma] {
				return fmt.Errorf("enclave numa_nodes parent_numa %d is duplicated", n.ParentNuma)
			}
			seen[n.ParentNuma] = true
			if n.VcpuCount < 1 || n.VcpuCount > 1024 {
				return fmt.Errorf("enclave numa_nodes[%d] vcpu_count %d must be 1..1024", i, n.VcpuCount)
			}
			if n.MemSizeMiB < 1 {
				return fmt.Errorf("enclave numa_nodes[%d] mem_size_mib %d must be >= 1", i, n.MemSizeMiB)
			}
			if i < len(nodes)-1 && n.MemSizeMiB%128 != 0 {
				return fmt.Errorf("enclave numa_nodes[%d] mem_size_mib %d must be a multiple of 128 (every node except the last, sorted by parent_numa)", i, n.MemSizeMiB)
			}
			vcpuSum += n.VcpuCount
			memSum += n.MemSizeMiB
		}
		if vcpuSum != cpus {
			return fmt.Errorf("enclave numa_nodes vcpu_count total %d must equal vcpu_count %d", vcpuSum, cpus)
		}
		if memSum != mem {
			return fmt.Errorf("enclave numa_nodes mem_size_mib total %d must equal mem_size_mib %d", memSum, mem)
		}
	}
	return nil
}

func ifaceList(ids map[string]bool) string {
	var out []string
	for id := range ids {
		out = append(out, id)
	}
	if len(out) == 0 {
		return "no interfaces"
	}
	// Deterministic-enough for an error message: eth0 first.
	for i, id := range out {
		if id == "eth0" && i != 0 {
			out[0], out[i] = out[i], out[0]
		}
	}
	return strings.Join(out, ", ")
}

// effectiveDriveID mirrors Save's stable-id assignment for a mount
// without an explicit DriveID, so duplicate detection sees the id
// boot will actually send.
func effectiveDriveID(m VMMount, i int) string {
	if m.DriveID != "" {
		return fc.SanitizeID(m.DriveID)
	}
	base := m.Volume
	if base == "" {
		base = "mount"
	}
	id := fc.SanitizeID(base)
	if id == "mount" {
		id = fmt.Sprintf("mount_%d", i)
	}
	return id
}

// validateHotplug checks virtio-mem bounds: slot >= 128MiB and a
// multiple of the block size, block >= 2MiB, total a multiple of
// the slot, requested block-aligned and within total. Zero slot /
// block mean the Firecracker defaults (128 / 2).
func validateHotplug(h *MemoryHotplugConfig) error {
	if h.TotalSizeMiB <= 0 {
		return fmt.Errorf("memory_hotplug total_size_mib %d must be > 0", h.TotalSizeMiB)
	}
	if h.SlotSizeMiB < 0 || (h.SlotSizeMiB != 0 && h.SlotSizeMiB < 128) {
		return fmt.Errorf("memory_hotplug slot_size_mib %d must be >= 128 (or 0 for the 128 default)", h.SlotSizeMiB)
	}
	if h.BlockSizeMiB < 0 || h.BlockSizeMiB == 1 {
		return fmt.Errorf("memory_hotplug block_size_mib %d must be >= 2 (or 0 for the 2 default)", h.BlockSizeMiB)
	}
	if h.BlockSizeMiB > 0 && h.BlockSizeMiB&(h.BlockSizeMiB-1) != 0 {
		return fmt.Errorf("memory_hotplug block_size_mib %d must be a power of 2 (Firecracker virtio-mem)", h.BlockSizeMiB)
	}
	slot, block := h.SlotSizeMiB, h.BlockSizeMiB
	if slot == 0 {
		slot = 128
	}
	if block == 0 {
		block = 2
	}
	if slot%block != 0 {
		return fmt.Errorf("memory_hotplug slot_size_mib %d must be a multiple of block_size_mib %d", slot, block)
	}
	if h.TotalSizeMiB%slot != 0 {
		return fmt.Errorf("memory_hotplug total_size_mib %d must be a multiple of slot_size_mib %d", h.TotalSizeMiB, slot)
	}
	if h.RequestedSizeMiB < 0 || h.RequestedSizeMiB > h.TotalSizeMiB {
		return fmt.Errorf("memory_hotplug requested_size_mib %d must be 0..total_size_mib (%d)", h.RequestedSizeMiB, h.TotalSizeMiB)
	}
	if h.RequestedSizeMiB%block != 0 {
		return fmt.Errorf("memory_hotplug requested_size_mib %d must be a multiple of block_size_mib %d", h.RequestedSizeMiB, block)
	}
	return nil
}

// validateMAC requires the colon-hex form Firecracker accepts and
// a unicast address: multicast/broadcast/zero guest MACs break
// guest networking in ways that look like a dead NIC.
func validateMAC(where, mac string) error {
	if mac == "" {
		return nil
	}
	parts := strings.Split(mac, ":")
	if len(parts) != 6 {
		return fmt.Errorf("%s %q is not a MAC address (want AA:BB:CC:DD:EE:FF)", where, mac)
	}
	var first byte
	for i, p := range parts {
		if len(p) != 2 {
			return fmt.Errorf("%s %q is not a MAC address (want AA:BB:CC:DD:EE:FF)", where, mac)
		}
		var n int
		if _, err := fmt.Sscanf(p, "%02x", &n); err != nil {
			return fmt.Errorf("%s %q is not a MAC address (want AA:BB:CC:DD:EE:FF)", where, mac)
		}
		// Sscanf accepts signs/spaces; require pure hex digits.
		for _, c := range p {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
				return fmt.Errorf("%s %q is not a MAC address (want AA:BB:CC:DD:EE:FF)", where, mac)
			}
		}
		if i == 0 {
			first = byte(n)
		}
	}
	if strings.EqualFold(mac, "00:00:00:00:00:00") {
		return fmt.Errorf("%s %q is the zero MAC; give a unicast address or omit guest_mac", where, mac)
	}
	if first&1 != 0 {
		return fmt.Errorf("%s %q is a multicast/broadcast MAC; guest_mac must be unicast", where, mac)
	}
	return nil
}
