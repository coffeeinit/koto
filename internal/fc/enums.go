package fc

// Canonical swagger enum value lists (Firecracker API definitions).
// These are the single source for YAML/CLI validation; the swagger
// drift test (swagger_drift_test.go) asserts each list still equals
// the vendored swagger enum, so an upstream change fails loudly
// instead of silently narrowing or widening validation.

// CpuidRegisters is CpuidRegisterModifier.register.
var CpuidRegisters = []string{"eax", "ebx", "ecx", "edx"}

// IsValidCpuidRegister reports whether s is a swagger register enum.
func IsValidCpuidRegister(s string) bool {
	for _, r := range CpuidRegisters {
		if r == s {
			return true
		}
	}
	return false
}

// DriveCacheTypes is Drive.cache_type.
var DriveCacheTypes = []string{"Unsafe", "Writeback"}

// DriveIOEngines is Drive.io_engine.
var DriveIOEngines = []string{"Sync", "Async"}

// DriveImageFormats is Drive.image_format.
var DriveImageFormats = []string{"Raw", "Vmdk"}

// InstanceActionTypes is InstanceActionInfo.action_type.
var InstanceActionTypes = []string{"FlushMetrics", "InstanceStart", "SendCtrlAltDel"}

// InstanceStates is InstanceInfo.state.
var InstanceStates = []string{"Not started", "Running", "Paused"}

// HugePagesValues is MachineConfiguration.huge_pages.
var HugePagesValues = []string{"None", "Transparent", "2M"}

// MemBackendTypes is MemoryBackend.backend_type. Note the contexts
// differ: machine-config accepts SharedMemfd only, snapshot load
// accepts File|Uffd|SharedMemfd (see docs/FIRECRACKER-YML.md).
var MemBackendTypes = []string{"File", "Uffd", "SharedMemfd"}

// MachineMemBackendTypes is the machine-config subset of
// MemBackendTypes (File/Uffd are snapshot-load only).
var MachineMemBackendTypes = []string{"SharedMemfd"}

// MmdsVersions is MmdsConfig.version.
var MmdsVersions = []string{"V1", "V2"}

// SnapshotTypes is SnapshotCreateParams.snapshot_type.
var SnapshotTypes = []string{"Full", "Diff"}

// SnapshotHugePagesValues is SnapshotLoadParams.huge_pages.
var SnapshotHugePagesValues = []string{"Snapshot", "None", "Transparent", "2M"}

// VmStates is Vm.state (PATCH /vm).
var VmStates = []string{"Paused", "Resumed"}

// InEnum reports whether s is in list (exact match).
func InEnum(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
