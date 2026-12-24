// Package vm holds the microVM records, their paths, and the VM commands.
package vm

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/coffeeinit/koto/internal/config"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/jailer"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// VMMount is one volume or host folder attached to a VM.
type VMMount struct {
	DriveID     string            `json:"DriveID,omitempty"`
	Volume      string            `json:"Volume,omitempty"`   // koto volume name
	HostPath    string            `json:"HostPath,omitempty"` // host folder, packed at start
	PathOnHost  string            `json:"PathOnHost,omitempty"`
	Dest        string            `json:"Dest"`
	FSType      string            `json:"FSType,omitempty"` // ext4 | squashfs | raw
	RO          bool              `json:"RO,omitempty"`
	IOEngine    string            `json:"IOEngine,omitempty"`
	CacheType   string            `json:"CacheType,omitempty"`
	NumQueues   int               `json:"NumQueues,omitempty"`
	BlkSize     int               `json:"BlkSize,omitempty"`
	Discard     bool              `json:"Discard,omitempty"`
	ImageFormat string            `json:"ImageFormat,omitempty"`
	DmbSizeMiB  int               `json:"DmbSizeMiB,omitempty"`
	PartUUID    string            `json:"PartUUID,omitempty"`
	RateLimiter *fc.RateLimiter   `json:"RateLimiter,omitempty"`
	Topology    *fc.DriveTopology `json:"Topology,omitempty"`
	IsRoot      bool              `json:"IsRoot,omitempty"`
	Socket      string            `json:"Socket,omitempty"` // vhost-user-block socket (instead of PathOnHost)
}

// TmpfsMount is a memory-backed folder inside the guest.
type TmpfsMount struct {
	Path      string `json:"Path"`
	SizeBytes int64  `json:"SizeBytes,omitempty"`
	Mode      string `json:"Mode,omitempty"`
}

// VMPmemConfig stores a virtio-pmem backing device (Firecracker 1.19.0).
type VMPmemConfig struct {
	ID          string          `json:"ID"`
	PathOnHost  string          `json:"PathOnHost"`
	Volume      string          `json:"Volume,omitempty"` // koto volume backing PathOnHost
	RootDevice  bool            `json:"RootDevice,omitempty"`
	ReadOnly    bool            `json:"ReadOnly,omitempty"`
	RateLimiter *fc.RateLimiter `json:"RateLimiter,omitempty"`
}

// VMPassthroughConfig stores a PCIe/VFIO device-passthrough device (Firecracker 1.19.0).
type VMPassthroughConfig struct {
	ID         string `json:"ID"`
	Type       string `json:"Type,omitempty"`
	HostDevice string `json:"HostDevice,omitempty"`
	PCIAddress string `json:"PCIAddress,omitempty"`
	IOMMUGroup string `json:"IOMMUGroup,omitempty"`
	MSIVectors int    `json:"MSIVectors,omitempty"`
	BarSizeMiB int    `json:"BarSizeMiB,omitempty"`
}

// BalloonConfig stores balloon settings persisted on the VM record.
type BalloonConfig struct {
	TargetMiB             int  `json:"TargetMiB"`
	DeflateOnOOM          bool `json:"DeflateOnOOM"`
	StatsPollingIntervalS int  `json:"StatsPollingIntervalS,omitempty"`
	FreePageReporting     bool `json:"FreePageReporting,omitempty"`
	FreePageHinting       bool `json:"FreePageHinting,omitempty"`
}

// MemoryHotplugConfig stores virtio-mem hotplug bounds persisted on the VM record.
type MemoryHotplugConfig struct {
	TotalSizeMiB     int `json:"TotalSizeMiB"`
	SlotSizeMiB      int `json:"SlotSizeMiB,omitempty"`
	BlockSizeMiB     int `json:"BlockSizeMiB,omitempty"`
	RequestedSizeMiB int `json:"RequestedSizeMiB,omitempty"`
}

// LoggerConfig stores Firecracker PUT /logger settings persisted on the VM record.
type LoggerConfig struct {
	LogPath       string `json:"LogPath,omitempty"`
	Level         string `json:"Level,omitempty"` // Error|Warning|Info|Debug|Trace|Off
	ShowLevel     bool   `json:"ShowLevel,omitempty"`
	ShowLogOrigin bool   `json:"ShowLogOrigin,omitempty"`
	Module        string `json:"Module,omitempty"`
}

// MetricsConfig stores Firecracker PUT /metrics settings persisted on the VM record.
type MetricsConfig struct {
	MetricsPath string            `json:"MetricsPath,omitempty"`
	EmitID      bool              `json:"EmitID,omitempty"`
	Properties  map[string]string `json:"Properties,omitempty"`
}

// EntropyConfig stores virtio-rng settings persisted on the VM record.
type EntropyConfig struct {
	Enabled     bool            `json:"Enabled"`
	RateLimiter *fc.RateLimiter `json:"RateLimiter,omitempty"`
}

// SerialConfig stores serial console settings persisted on the VM record.
type SerialConfig struct {
	OutPath     string          `json:"OutPath,omitempty"`
	RateLimiter *fc.RateLimiter `json:"RateLimiter,omitempty"`
}

// MMDSConfig stores MMDS settings persisted on the VM record.
type MMDSConfig struct {
	Enabled        bool           `json:"Enabled,omitempty"`
	Version        string         `json:"Version,omitempty"` // V1|V2
	IPv4Address    string         `json:"IPv4Address,omitempty"`
	Interfaces     []string       `json:"Interfaces,omitempty"`
	ImdsCompat     bool           `json:"ImdsCompat,omitempty"`
	DisableHostGet bool           `json:"DisableHostGet,omitempty"`
	Data           map[string]any `json:"Data,omitempty"` // seeded via PUT /mmds at boot
}

// EnclaveConfig stores Firecracker enclave configuration (v1.19.0).
type EnclaveConfig struct {
	Enabled bool           `json:"Enabled"`
	Config  map[string]any `json:"Config,omitempty"`
}

// KotoVM is the record of one microVM. The JSON names are part of the v1 contract.
// RecordSchemaVersion is the vm.json schema version. Records without
// it (pre-freeze) are version 0 and read as-is; a record newer than
// this build understands is refused, never silently mangled. See
// docs/COMPATIBILITY.md.
const RecordSchemaVersion = 1

type KotoVM struct {
	SchemaVersion    int                   `json:"schema_version,omitempty"`
	ID               string                `json:"ID,omitempty"` // stable object ID; short form in ps, prefix accepted
	Name             string                `json:"Name"`
	Hostname         string                `json:"Hostname"`
	Image            string                `json:"Image"`
	State            string                `json:"State"` // created|starting|running|paused|hibernated|exited
	CPUs             int                   `json:"CPUs"`
	MemoryMiB        int                   `json:"MemoryMiB"`
	SMT              bool                  `json:"SMT,omitempty"`
	CPUTemplate      string                `json:"CPUTemplate,omitempty"`
	CustomCPUConfig  *fc.CpuConfig         `json:"CustomCPUConfig,omitempty"`
	HugePages        string                `json:"HugePages,omitempty"`
	TrackDirtyPages  bool                  `json:"TrackDirtyPages,omitempty"`
	PCIeHotplugPorts int                   `json:"PCIeHotplugPorts,omitempty"`
	MemBackendType   string                `json:"MemBackendType,omitempty"` // SharedMemfd only (machine-config)
	MemBackendPath   string                `json:"MemBackendPath,omitempty"`
	Env              []string              `json:"Env,omitempty"`
	Command          []string              `json:"Command,omitempty"`
	Entrypoint       []string              `json:"Entrypoint,omitempty"`
	User             string                `json:"User,omitempty"`
	WorkingDir       string                `json:"WorkingDir,omitempty"`
	StopSignal       string                `json:"StopSignal,omitempty"`
	StopTimeout      int                   `json:"StopTimeout,omitempty"`
	Labels           map[string]string     `json:"Labels,omitempty"`
	Annotations      map[string]string     `json:"Annotations,omitempty"`
	Kernel           string                `json:"Kernel,omitempty"`
	Initrd           string                `json:"Initrd,omitempty"`
	BootArgs         string                `json:"BootArgs,omitempty"`
	InitPath         string                `json:"InitPath,omitempty"`
	VsockID          string                `json:"VsockID,omitempty"`
	VsockPath        string                `json:"VsockPath,omitempty"`
	VsockCID         int                   `json:"VsockCID,omitempty"`
	VsockDisabled    bool                  `json:"VsockDisabled,omitempty"`
	ExtraInterfaces  []VMInterface         `json:"ExtraInterfaces,omitempty"`
	VsockDmbMiB      int                   `json:"VsockDmbMiB,omitempty"`
	HealthCheck      string                `json:"HealthCheck,omitempty"`
	Liveness         string                `json:"Liveness,omitempty"`
	Readiness        string                `json:"Readiness,omitempty"`
	StartupProbe     string                `json:"StartupProbe,omitempty"`
	Autostart        bool                  `json:"Autostart,omitempty"`
	CPUSet           string                `json:"CPUSet,omitempty"`
	CPUShares        int                   `json:"CPUShares,omitempty"`
	DiskSize         string                `json:"DiskSize,omitempty"`
	LogMaxSize       string                `json:"LogMaxSize,omitempty"`
	LogKeep          int                   `json:"LogKeep,omitempty"`
	Protected        bool                  `json:"Protected,omitempty"`
	Locked           bool                  `json:"Locked,omitempty"`
	Preset           string                `json:"Preset,omitempty"`
	RootfsFormat     string                `json:"RootfsFormat,omitempty"` // expected rootfs format from a preset: squashfs|ext4
	Ports            []network.PortMap     `json:"Ports,omitempty"`
	Mounts           []VMMount             `json:"Mounts,omitempty"`
	Tmpfs            []TmpfsMount          `json:"Tmpfs,omitempty"`
	WritableOverlay  string                `json:"WritableOverlay,omitempty"` // ext4 volume name for persistent overlay upper
	Pmem             []VMPmemConfig        `json:"Pmem,omitempty"`
	Passthrough      []VMPassthroughConfig `json:"Passthrough,omitempty"`
	Balloon          *BalloonConfig        `json:"Balloon,omitempty"`
	MemoryHotplug    *MemoryHotplugConfig  `json:"MemoryHotplug,omitempty"`
	Entropy          *EntropyConfig        `json:"Entropy,omitempty"`
	Serial           *SerialConfig         `json:"Serial,omitempty"`
	MMDS             *MMDSConfig           `json:"MMDS,omitempty"`
	Enclave          *EnclaveConfig        `json:"Enclave,omitempty"`
	Jailer           *jailer.Spec          `json:"Jailer,omitempty"`
	SeccompMode      string                `json:"SeccompMode,omitempty"`     // advanced | basic | off
	SeccompFilter    string                `json:"SeccompFilter,omitempty"`   // path to custom filter JSON/BPF
	Firecracker      *fc.StartOptions      `json:"Firecracker,omitempty"`     // koto firecracker start process flags
	RootRateLimiter  *fc.RateLimiter       `json:"RootRateLimiter,omitempty"` // root drive rate_limiter
	RxRateLimiter    *fc.RateLimiter       `json:"RxRateLimiter,omitempty"`   // eth0 rx_rate_limiter
	TxRateLimiter    *fc.RateLimiter       `json:"TxRateLimiter,omitempty"`   // eth0 tx_rate_limiter
	Eth0MTU          int                   `json:"Eth0MTU,omitempty"`         // eth0 mtu
	Eth0DmbSizeMiB   int                   `json:"Eth0DmbSizeMiB,omitempty"`  // eth0 dmb_size_mib
	Eth0HostDev      string                `json:"Eth0HostDev,omitempty"`     // eth0 host_dev_name override (default: generated TAP name)
	Logger           *LoggerConfig         `json:"Logger,omitempty"`
	Metrics          *MetricsConfig        `json:"Metrics,omitempty"`
	Network          string                `json:"Network"`
	IP               string                `json:"IP,omitempty"`
	MAC              string                `json:"MAC,omitempty"`
	DNS              []string              `json:"DNS,omitempty"`
	Egress           string                `json:"Egress,omitempty"` // nat | none | restricted
	EgressAllow      []string              `json:"EgressAllow,omitempty"`
	EgressDeny       []string              `json:"EgressDeny,omitempty"`
	InboundAllow     []string              `json:"InboundAllow,omitempty"`
	// BakedFirewall* is the image networking.firewall baseline
	// captured at create (from Egress/EgressAllow/InboundAllow).
	// FirewallOverride is the host-operator live override; nil means
	// the baked baseline is effective. See vm/firewall_override.go.
	BakedFirewallMode     string                    `json:"BakedFirewallMode,omitempty"`
	BakedFirewallAllowOut []string                  `json:"BakedFirewallAllowOut,omitempty"`
	BakedFirewallAllowIn  []string                  `json:"BakedFirewallAllowIn,omitempty"`
	FirewallOverride      *network.FirewallOverride `json:"FirewallOverride,omitempty"`
	Profile               string                    `json:"Profile,omitempty"` // e.g. ai-agent
	TTLSeconds            int                       `json:"TTLSeconds,omitempty"`
	IsolateLocalhost      *bool                     `json:"IsolateLocalhost,omitempty"`
	Restart               string                    `json:"Restart"`
	AutoRemove            bool                      `json:"AutoRemove,omitempty"`
	PID                   int                       `json:"PID,omitempty"`   // supervisor pid
	FCPID                 int                       `json:"FCPID,omitempty"` // firecracker pid
	ExitCode              *int                      `json:"ExitCode,omitempty"`
	ExitReason            string                    `json:"ExitReason,omitempty"` // why exited (boot error / guest exit code / stopped)
	StopRequested         bool                      `json:"StopRequested,omitempty"`
	CreatedAt             string                    `json:"CreatedAt"`
	StartedAt             string                    `json:"StartedAt,omitempty"`
	FinishedAt            string                    `json:"FinishedAt,omitempty"`
}

// Dir returns the folder of one VM.
func Dir(name string) string { return state.StatePath("vms", name) }

// JSONPath returns the path of vm.json.
func JSONPath(name string) string { return filepath.Join(Dir(name), "vm.json") }

// ConsolePath returns the path of console.log.
func ConsolePath(name string) string { return filepath.Join(Dir(name), "console.log") }

// APIPath returns the Firecracker API socket path.
func APIPath(name string) string { return filepath.Join(Dir(name), "api.sock") }

// VMInterface is an extra network interface persisted on the VM record.
type VMInterface struct {
	ID            string          `json:"ID"`
	HostDev       string          `json:"HostDev"`
	Network       string          `json:"Network,omitempty"`
	IP            string          `json:"IP,omitempty"`
	Prefix        int             `json:"Prefix,omitempty"`
	MAC           string          `json:"MAC,omitempty"`
	MTU           int             `json:"MTU,omitempty"`
	Queues        int             `json:"Queues,omitempty"`
	DmbSizeMiB    int             `json:"DmbSizeMiB,omitempty"`
	RxRateLimiter *fc.RateLimiter `json:"RxRateLimiter,omitempty"`
	TxRateLimiter *fc.RateLimiter `json:"TxRateLimiter,omitempty"`
}

// VsockIDOf returns the vsock device id (default vsock0), sanitized
// to the Firecracker id (api-vsock -> api_vsock).
func VsockIDOf(v *KotoVM) string {
	if v.VsockID != "" {
		return fc.SanitizeID(v.VsockID)
	}
	return "vsock0"
}

// CanonicalizeIDs rewrites every Firecracker device id on the record
// to its sanitized form (api-data -> api_data, api-vsock ->
// api_vsock, net-1 -> net_1): drives, pmem, device-passthrough,
// extra interfaces, vsock and MMDS interface refs. User YAML and
// pre-sanitize records may carry hyphenated ids; Firecracker only
// accepts [A-Za-z0-9_]+, so koto canonicalizes instead of
// rejecting. Called on read (existing records heal in memory, next
// Save persists) and on Save (new records store canonical ids).
func (v *KotoVM) CanonicalizeIDs() {
	if v.VsockID != "" {
		v.VsockID = fc.SanitizeID(v.VsockID)
	}
	for i := range v.Mounts {
		if v.Mounts[i].DriveID != "" {
			v.Mounts[i].DriveID = fc.SanitizeID(v.Mounts[i].DriveID)
		}
	}
	for i := range v.Pmem {
		if v.Pmem[i].ID != "" {
			v.Pmem[i].ID = fc.SanitizeID(v.Pmem[i].ID)
		}
	}
	for i := range v.Passthrough {
		if v.Passthrough[i].ID != "" {
			v.Passthrough[i].ID = fc.SanitizeID(v.Passthrough[i].ID)
		}
	}
	for i := range v.ExtraInterfaces {
		if v.ExtraInterfaces[i].ID != "" {
			v.ExtraInterfaces[i].ID = fc.SanitizeID(v.ExtraInterfaces[i].ID)
		}
	}
	if v.MMDS != nil {
		for i, id := range v.MMDS.Interfaces {
			v.MMDS.Interfaces[i] = fc.SanitizeID(id)
		}
	}
}

// VsockCIDOf returns the guest vsock CID (default 3).
func VsockCIDOf(v *KotoVM) int {
	if v.VsockCID >= 3 {
		return v.VsockCID
	}
	return 3
}

// VsockPathOf returns the vsock socket path of a VM.
func VsockPathOf(v *KotoVM) string {
	if v.VsockPath != "" {
		return v.VsockPath
	}
	return filepath.Join(Dir(v.Name), "vsock.sock")
}

// ConfigDrive returns the path of the config drive image.
func ConfigDrive(name string) string { return filepath.Join(Dir(name), "config.ext4") }

// LogPath returns the default Firecracker logger file of a VM.
func LogPath(name string) string { return filepath.Join(Dir(name), "firecracker.log") }

// LoggerOf returns the effective logger config: the stored config with
// defaults filled in (log path in the VM dir, level Info).
func LoggerOf(v *KotoVM) LoggerConfig {
	out := LoggerConfig{LogPath: LogPath(v.Name), Level: "Info"}
	if v.Logger != nil {
		out = *v.Logger
		if out.LogPath == "" {
			out.LogPath = LogPath(v.Name)
		}
		if out.Level == "" {
			out.Level = "Info"
		}
	}
	return out
}

// MetricsOf returns the effective metrics config: the stored config with
// the metrics path defaulted to the file the VM actually uses.
func MetricsOf(v *KotoVM) MetricsConfig {
	out := MetricsConfig{MetricsPath: MetricsPathOf(v)}
	if v.Metrics != nil {
		out.EmitID = v.Metrics.EmitID
		out.Properties = v.Metrics.Properties
		if v.Metrics.MetricsPath != "" {
			out.MetricsPath = v.Metrics.MetricsPath
		}
	}
	return out
}

// MetricsPath returns the Firecracker metrics file of a VM. The
// supervisor configures it via PUT /metrics before InstanceStart;
// Firecracker appends one JSON record per flush. It is the file
// `koto vm metrics` and `koto metrics firecracker` read.
func MetricsPath(name string) string { return filepath.Join(Dir(name), "metrics.json") }

// MetricsPathOf returns the metrics file a VM actually uses: a custom
// --metrics-path stored by `koto firecracker start` wins over the
// koto-managed default.
func MetricsPathOf(v *KotoVM) string {
	if v.Metrics != nil && v.Metrics.MetricsPath != "" {
		return v.Metrics.MetricsPath
	}
	if v.Firecracker != nil && v.Firecracker.MetricsPath != "" {
		return v.Firecracker.MetricsPath
	}
	return MetricsPath(v.Name)
}

// SupLogPath returns the path of the supervisor log.
func SupLogPath(name string) string { return filepath.Join(Dir(name), "supervisor.log") }

// SnapDir returns the folder of one snapshot.
func SnapDir(name, label string) string {
	return filepath.Join(Dir(name), "snapshots", label)
}

// ReadRecord reads vm.json without the state refresh. The supervisor uses it.
// A missing record is NotFound; a present but unreadable/corrupt record is a
// distinct failure, so `ps`/`rm` never silently pretend a broken VM is gone.
func ReadRecord(name string) (*KotoVM, error) {
	var v KotoVM
	if err := util.ReadJSON(JSONPath(name), &v); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, errs.NotFound("vm", name)
		}
		return nil, errs.Fail(errs.ExitFailed, "vm %q record is unreadable or corrupt (%s): %v", name, JSONPath(name), err)
	}
	if v.Name != name {
		return nil, errs.Fail(errs.ExitFailed, "vm %q record is corrupt: it names vm %q (%s)", name, v.Name, JSONPath(name))
	}
	if v.SchemaVersion > RecordSchemaVersion {
		return nil, errs.Fail(errs.ExitFailed, "vm %q record schema_version %d is newer than this koto understands (%d); upgrade koto", name, v.SchemaVersion, RecordSchemaVersion)
	}
	v.CanonicalizeIDs() // heal hyphenated device ids from older records
	return &v, nil
}

// Load reads a VM record by canonical name or unique ID prefix and
// fixes the state when its supervisor has died. Exact name wins; an
// ambiguous prefix errors naming every candidate. A present but
// corrupt record is reported as corrupt, never masked by resolving
// the name as some other VM's ID prefix. Callers must use the
// returned Name (canonical) for paths, locks and messages.
func Load(name string) (*KotoVM, error) {
	if err := util.ValidName("vm", name); err != nil {
		return nil, err
	}
	if _, err := ReadRecord(name); err != nil {
		if errs.CodeOf(err) != errs.ExitNotFound {
			return nil, err
		}
		var refs []util.IDRef
		for _, cand := range List() {
			refs = append(refs, util.IDRef{Name: cand.Name, ID: cand.ID})
		}
		match, found, rerr := util.ResolveID("vm", name, refs)
		if rerr != nil {
			return nil, rerr
		}
		if !found {
			return nil, err
		}
		name = match.Name
	}
	v, err := ReadRecord(name)
	if err != nil {
		return nil, err
	}
	v.Refresh()
	return v, nil
}

// Refresh sets the state to exited when the supervisor process is gone.
func (v *KotoVM) Refresh() {
	if v.State == "starting" && v.PID > 0 && !util.PidAlive(v.PID) {
		// Supervisor died during boot: never leave a VM stuck in
		// starting (invisible-or-lying ps). PID 0 is the spawn
		// window before the supervisor records itself; leave it.
		v.State = "exited"
		v.FCPID = 0
		// ExitCode stays nil: supervisor death has no guest code;
		// never fabricate one.
		if v.ExitReason == "" {
			v.ExitReason = "supervisor died during start (koto logs " + v.Name + ")"
		}
		if v.FinishedAt == "" {
			v.FinishedAt = util.NowStamp()
		}
		_ = Save(v)
		return
	}
	if (v.State == "running" || v.State == "paused") && !util.PidMatches(v.PID, "supervisor", v.Name) {
		v.State = "exited"
		v.FCPID = 0
		// ExitCode stays nil: supervisor death has no guest code;
		// never fabricate one.
		if v.FinishedAt == "" {
			v.FinishedAt = util.NowStamp()
		}
		_ = Save(v)
	}
}

// Save writes vm.json (0600 via WriteJSON), stamping the current
// schema version. The baked firewall baseline is captured here, on
// first save, so every creation path (run/create/clone/apply/
// compose) records it and a later host override can always reset to
// the original. Egress/EgressAllow/InboundAllow are never mutated
// by an override, so capture can never absorb override state.
func Save(v *KotoVM) error {
	v.CanonicalizeIDs()
	if v.ID == "" {
		v.ID = util.NewID() // backfill existing records on first save
	}
	for i := range v.Mounts {
		if v.Mounts[i].DriveID == "" {
			// Every drive gets a stable FC-legal ID.
			base := v.Mounts[i].Volume
			if base == "" {
				base = "mount"
			}
			v.Mounts[i].DriveID = fc.SanitizeID(base)
			if v.Mounts[i].DriveID == "mount" {
				v.Mounts[i].DriveID = fmt.Sprintf("mount_%d", i)
			}
		} else {
			v.Mounts[i].DriveID = fc.SanitizeID(v.Mounts[i].DriveID)
		}
	}
	v.SchemaVersion = RecordSchemaVersion
	v.CaptureBakedFirewall()
	return util.WriteJSON(JSONPath(v.Name), v)
}

// List returns every VM record, sorted by name.
func List() []*KotoVM {
	var out []*KotoVM
	entries, _ := os.ReadDir(state.StatePath("vms"))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		var v KotoVM
		// Skip corrupt records and records whose name does not match their
		// folder: acting on them would touch another VM's folder. Load(name)
		// surfaces the corruption for a named VM.
		if util.ReadJSON(JSONPath(e.Name()), &v) == nil && v.Name == e.Name() {
			v.CanonicalizeIDs()
			if v.ID == "" {
				_ = Save(&v) // backfill ID for pre-ID records
			}
			v.Refresh()
			out = append(out, &v)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

// TapName returns the host tap device name for a VM: the explicit
// eth0 host_dev_name when set, else a deterministic generated name
// (15 characters max).
func (v *KotoVM) TapName() string {
	if v.Eth0HostDev != "" {
		return v.Eth0HostDev
	}
	return TapNameFor(v.Name, 0)
}

// TapNameFor returns the tap for eth<idx> (0 = primary).
func TapNameFor(name string, idx int) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s#%d", name, idx)))
	if idx == 0 {
		sum = sha256.Sum256([]byte(name))
	}
	return "kt-" + hex.EncodeToString(sum[:])[:12]
}

// PortsString lists the published ports for display.
func (v *KotoVM) PortsString() string {
	var ps []string
	for _, p := range v.Ports {
		ps = append(ps, p.String())
	}
	return strings.Join(ps, ", ")
}

// KernelPathFor returns the kernel that a VM boots: its own setting, or the host default.
func KernelPathFor(v *KotoVM) string {
	if v.Kernel != "" {
		return v.Kernel
	}
	return config.KernelPath()
}

// MacFor returns a stable MAC address for a VM name.
func MacFor(name string) string {
	h := sha256.Sum256([]byte("koto-mac:" + name))
	return fmt.Sprintf("AA:FC:00:%02X:%02X:%02X", h[0], h[1], h[2])
}

// VolumeAttachments returns the VMs that mount a volume.
func VolumeAttachments(name string) []*KotoVM {
	var out []*KotoVM
	for _, v := range List() {
		for _, m := range v.Mounts {
			if m.Volume == name {
				out = append(out, v)
				break
			}
		}
	}
	return out
}

// RestartableNames returns VMs whose restart policy should start them at host boot.
func RestartableNames() []string {
	var names []string
	for _, v := range List() {
		if v.Restart != "" && v.Restart != "no" && !v.StopRequested &&
			v.State != "starting" && v.State != "running" && v.State != "paused" {
			names = append(names, v.Name)
		}
	}
	return names
}

// CleanupVM removes the host resources and the folder of a stopped VM.
func CleanupVM(v *KotoVM) {
	if v == nil {
		return
	}
	v.Ports = network.PortsDown(v.Ports)
	network.RemoveVMFirewall(v.Name, v.IP)
	for _, e := range v.ExtraInterfaces {
		if e.HostDev != "" {
			network.VMNetDown(e.HostDev)
		}
		if e.Network != "" {
			if n, err := network.Load(e.Network); err == nil {
				n.Members = util.RemoveString(n.Members, v.Name)
				delete(n.Aliases, v.Name)
				_ = network.Save(n)
			}
		}
	}
	if v.Network != "" && v.Network != "none" {
		network.VMNetDown(v.TapName())
		if n, err := network.Load(v.Network); err == nil {
			n.Members = util.RemoveString(n.Members, v.Name)
			_ = network.Save(n)
		}
	}
	_ = os.RemoveAll(Dir(v.Name))
	// Drop jail state too: stale chroot dev nodes and the old
	// firecracker binary break the next VM with the same name.
	_ = os.RemoveAll(state.StatePath("jailer", v.Name))
	_ = os.RemoveAll(filepath.Dir(jailer.ChrootRoot(jailer.DefaultSpec(), v.Name)))
	state.EmitEvent("vm", v.Name, "rm", "")
}
