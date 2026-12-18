package fc

import "net/url"

// TokenBucket maps Firecracker rate-limiter token bucket settings.
type TokenBucket struct {
	Size         int64 `json:"size"`
	OneTimeBurst int64 `json:"one_time_burst,omitempty"`
	RefillTime   int64 `json:"refill_time"`
}

// RateLimiter maps Firecracker bandwidth/ops rate limiting.
type RateLimiter struct {
	Bandwidth *TokenBucket `json:"bandwidth,omitempty"`
	Ops       *TokenBucket `json:"ops,omitempty"`
}

// DriveTopology maps drive geometry/topology hints in Firecracker 1.19.0.
// DriveTopology maps swagger BlockTopology.
type DriveTopology struct {
	PhysicalBlockExp int `json:"physical_block_exp,omitempty"`
	AlignmentOffset  int `json:"alignment_offset,omitempty"`
	MinIOSize        int `json:"min_io_size,omitempty"`
	OptIOSize        int `json:"opt_io_size,omitempty"`
}

// Drive maps Firecracker PUT /drives/{drive_id} (v1.19.0).
type Drive struct {
	DriveID     string         `json:"drive_id"`
	PathOnHost  string         `json:"path_on_host,omitempty"` // omitted for socket (vhost-user) drives
	IsRoot      bool           `json:"is_root_device"`
	IsReadOnly  bool           `json:"is_read_only,omitempty"` // omitted for socket (vhost-user) drives
	PartUUID    string         `json:"partuuid,omitempty"`
	IOEngine    string         `json:"io_engine,omitempty"`    // Sync|Async
	CacheType   string         `json:"cache_type,omitempty"`   // Unsafe|Writeback
	NumQueues   int            `json:"num_queues,omitempty"`   // multi-queue virtio-blk
	BlkSize     int            `json:"blk_size,omitempty"`     // sector size
	Discard     bool           `json:"discard,omitempty"`      // virtio-blk discard/TRIM
	ImageFormat string         `json:"image_format,omitempty"` // Raw|Vmdk
	DmbSizeMiB  int            `json:"dmb_size_mib,omitempty"` // bounce-buffer MiB
	Topology    *DriveTopology `json:"topology,omitempty"`
	Socket      string         `json:"socket,omitempty"` // vhost-user-block socket path
	RateLimiter *RateLimiter   `json:"rate_limiter,omitempty"`
}

// DrivePatch maps PATCH /drives/{drive_id}.
type DrivePatch struct {
	DriveID     string       `json:"drive_id"`
	PathOnHost  string       `json:"path_on_host,omitempty"`
	RateLimiter *RateLimiter `json:"rate_limiter,omitempty"`
}

func (c *Client) PutDrive(d Drive) error {
	return c.Do("PUT", "/drives/"+url.PathEscape(d.DriveID), d)
}

func (c *Client) PatchDrive(p DrivePatch) error {
	return c.Do("PATCH", "/drives/"+url.PathEscape(p.DriveID), p)
}

// DeleteDrive hot-unplugs a drive in Firecracker 1.19.0 (requires PCIe hotplug ports).
func (c *Client) DeleteDrive(driveID string, force bool) error {
	return c.Do("DELETE", "/drives/"+url.PathEscape(driveID), UnplugParams{Force: force})
}
