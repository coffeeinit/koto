package fc

// SnapshotCreateParams maps PUT /snapshot/create (v1.19.0).
type SnapshotCreateParams struct {
	SnapshotType      string `json:"snapshot_type,omitempty"` // Full|Diff
	SnapshotPath      string `json:"snapshot_path"`
	MemFilePath       string `json:"mem_file_path"`
	SyncSnapshotFiles *bool  `json:"sync_snapshot_files,omitempty"` // new in 1.19.0; pointer so explicit false is sent
}

// MemBackend maps the memory backend in /snapshot/load.
type MemBackend struct {
	BackendType string `json:"backend_type"` // File|Uffd|SharedMemfd
	BackendPath string `json:"backend_path"`
}

// NetworkOverride remaps a network interface host device on snapshot restore.
type NetworkOverride struct {
	IfaceID     string `json:"iface_id"`
	HostDevName string `json:"host_dev_name"`
}

// DriveOverride remaps a drive backing file on snapshot restore.
type DriveOverride struct {
	DriveID    string `json:"drive_id"`
	PathOnHost string `json:"path_on_host"`
}

// PmemOverride remaps a pmem backing file on snapshot restore (v1.19.0).
type PmemOverride struct {
	ID         string `json:"id"`
	PathOnHost string `json:"path_on_host"`
}

// VsockOverride remaps the vsock UDS socket on snapshot restore (v1.19.0).
type VsockOverride struct {
	UDSPath string `json:"uds_path"`
}

// SnapshotLoadParams maps PUT /snapshot/load (v1.19.0).
type SnapshotLoadParams struct {
	SnapshotPath        string            `json:"snapshot_path"`
	MemBackend          *MemBackend       `json:"mem_backend,omitempty"`
	MemFilePath         string            `json:"mem_file_path,omitempty"`
	EnableDiffSnapshots bool              `json:"enable_diff_snapshots"`
	TrackDirtyPages     bool              `json:"track_dirty_pages"`
	ResumeVM            bool              `json:"resume_vm"`
	ClockRealtime       bool              `json:"clock_realtime"`
	HugePages           string            `json:"huge_pages,omitempty"` // Snapshot|None|Transparent|2M
	NetworkOverrides    []NetworkOverride `json:"network_overrides,omitempty"`
	DriveOverrides      []DriveOverride   `json:"drive_overrides,omitempty"`
	PmemOverrides       []PmemOverride    `json:"pmem_overrides,omitempty"`
	VsockOverride       *VsockOverride    `json:"vsock_override,omitempty"`
}

func (c *Client) CreateSnapshot(params SnapshotCreateParams) error {
	// sync_snapshot_files defaults true: a snapshot that only exists
	// in the host page cache is not a snapshot. Explicit false (the
	// caller opted out) is sent as-is.
	if params.SyncSnapshotFiles == nil {
		syncFiles := true
		params.SyncSnapshotFiles = &syncFiles
	}
	return c.Do("PUT", "/snapshot/create", params)
}

func (c *Client) LoadSnapshot(params SnapshotLoadParams) error {
	for i := range params.DriveOverrides {
		params.DriveOverrides[i].DriveID = SanitizeID(params.DriveOverrides[i].DriveID)
	}
	for i := range params.PmemOverrides {
		params.PmemOverrides[i].ID = SanitizeID(params.PmemOverrides[i].ID)
	}
	for i := range params.NetworkOverrides {
		params.NetworkOverrides[i].IfaceID = SanitizeID(params.NetworkOverrides[i].IfaceID)
	}
	return c.Do("PUT", "/snapshot/load", params)
}
