package fc

import "encoding/json"

// Balloon maps Firecracker PUT /balloon (v1.19.0).
type Balloon struct {
	AmountMiB             int  `json:"amount_mib"`
	DeflateOnOOM          bool `json:"deflate_on_oom"`
	StatsPollingIntervalS int  `json:"stats_polling_interval_s"`
	FreePageReporting     bool `json:"free_page_reporting"`
	FreePageHinting       bool `json:"free_page_hinting"`
}

// BalloonUpdate maps PATCH /balloon.
type BalloonUpdate struct {
	AmountMiB int `json:"amount_mib"`
}

// BalloonStatsUpdate maps PATCH /balloon/statistics.
type BalloonStatsUpdate struct {
	StatsPollingIntervalS int `json:"stats_polling_interval_s"`
}

// BalloonHintingStart maps PATCH /balloon/hinting/start (swagger BalloonStartCmd).
type BalloonHintingStart struct {
	AcknowledgeOnStop bool `json:"acknowledge_on_stop"` // explicit false must be sent
}

// BalloonStats maps GET /balloon/statistics.
type BalloonStats struct {
	TargetPages        int64 `json:"target_pages"`
	ActualPages        int64 `json:"actual_pages"`
	TargetMiB          int64 `json:"target_mib"`
	ActualMiB          int64 `json:"actual_mib"`
	SwapIn             int64 `json:"swap_in,omitempty"`
	SwapOut            int64 `json:"swap_out,omitempty"`
	MajorFaults        int64 `json:"major_faults,omitempty"`
	MinorFaults        int64 `json:"minor_faults,omitempty"`
	FreeMemory         int64 `json:"free_memory,omitempty"`
	TotalMemory        int64 `json:"total_memory,omitempty"`
	AvailableMemory    int64 `json:"available_memory,omitempty"`
	DiskCaches         int64 `json:"disk_caches,omitempty"`
	HugetlbAllocations int64 `json:"hugetlb_allocations,omitempty"`
	HugetlbFailures    int64 `json:"hugetlb_failures,omitempty"`
	OOMKill            int64 `json:"oom_kill,omitempty"`
	AllocStall         int64 `json:"alloc_stall,omitempty"`
	AsyncScan          int64 `json:"async_scan,omitempty"`
	DirectScan         int64 `json:"direct_scan,omitempty"`
	AsyncReclaim       int64 `json:"async_reclaim,omitempty"`
	DirectReclaim      int64 `json:"direct_reclaim,omitempty"`
}

// BalloonHintingStatus maps GET /balloon/hinting/status.
type BalloonHintingStatus struct {
	HostCmd  int `json:"host_cmd"`
	GuestCmd int `json:"guest_cmd"`
}

// MemoryHotplugStatus maps GET /hotplug/memory.
type MemoryHotplugStatus struct {
	TotalSizeMiB     int `json:"total_size_mib"`
	SlotSizeMiB      int `json:"slot_size_mib"`
	BlockSizeMiB     int `json:"block_size_mib"`
	PluggedSizeMiB   int `json:"plugged_size_mib"`
	RequestedSizeMiB int `json:"requested_size_mib"`
}

// HotplugMemory maps PUT /hotplug/memory (v1.19.0).
type HotplugMemory struct {
	TotalSizeMiB int `json:"total_size_mib"`
	SlotSizeMiB  int `json:"slot_size_mib,omitempty"`
	BlockSizeMiB int `json:"block_size_mib,omitempty"`
}

// HotplugMemoryUpdate maps PATCH /hotplug/memory.
type HotplugMemoryUpdate struct {
	RequestedSizeMiB int `json:"requested_size_mib"`
}

// EntropyDevice maps PUT /entropy.
type EntropyDevice struct {
	RateLimiter *RateLimiter `json:"rate_limiter,omitempty"`
}

// SerialConfig maps PUT /serial. Its rate_limiter is a single
// TokenBucket in the swagger, not a bandwidth/ops RateLimiter.
type SerialConfig struct {
	SerialOutPath string       `json:"serial_out_path,omitempty"`
	RateLimiter   *TokenBucket `json:"rate_limiter,omitempty"`
}

// MmdsConfig maps PUT /mmds/config (v1.19.0).
type MmdsConfig struct {
	Version           string   `json:"version,omitempty"` // V1|V2
	IPv4Address       string   `json:"ipv4_address,omitempty"`
	NetworkInterfaces []string `json:"network_interfaces"`
	ImdsCompat        bool     `json:"imds_compat"`
	DisableHostGet    bool     `json:"disable_host_get"` // new in 1.19.0
}

// Logger maps PUT /logger.
type Logger struct {
	LogPath       string `json:"log_path"`
	Level         string `json:"level,omitempty"` // Error|Warning|Info|Debug|Trace|Off
	ShowLevel     bool   `json:"show_level"`
	ShowLogOrigin bool   `json:"show_log_origin"`
	Module        string `json:"module,omitempty"`
}

// Metrics maps PUT /metrics.
type Metrics struct {
	MetricsPath string            `json:"metrics_path"`
	EmitID      bool              `json:"emit_id"`
	Properties  map[string]string `json:"properties,omitempty"`
}

func (c *Client) GetBalloon() ([]byte, error)        { return c.Get("/balloon") }
func (c *Client) PutBalloon(b Balloon) error         { return c.Do("PUT", "/balloon", b) }
func (c *Client) PatchBalloon(u BalloonUpdate) error { return c.Do("PATCH", "/balloon", u) }
func (c *Client) GetBalloonStats() ([]byte, error)   { return c.Get("/balloon/statistics") }
func (c *Client) PatchBalloonStats(s BalloonStatsUpdate) error {
	return c.Do("PATCH", "/balloon/statistics", s)
}
func (c *Client) GetBalloonHintingStatus() ([]byte, error) { return c.Get("/balloon/hinting/status") }
func (c *Client) StartBalloonHinting(s *BalloonHintingStart) error {
	if s == nil {
		return c.Do("PATCH", "/balloon/hinting/start", map[string]any{})
	}
	return c.Do("PATCH", "/balloon/hinting/start", s)
}
func (c *Client) StopBalloonHinting() error {
	return c.Do("PATCH", "/balloon/hinting/stop", map[string]any{})
}

func (c *Client) GetHotplugMemory() ([]byte, error)      { return c.Get("/hotplug/memory") }
func (c *Client) PutHotplugMemory(m HotplugMemory) error { return c.Do("PUT", "/hotplug/memory", m) }
func (c *Client) PatchHotplugMemory(u HotplugMemoryUpdate) error {
	return c.Do("PATCH", "/hotplug/memory", u)
}

// GetEntropy: official /entropy is PUT-only; read via GET /vm/config.
func (c *Client) GetEntropy() ([]byte, error) {
	cfg, err := c.GetVmConfig()
	if err != nil {
		return nil, err
	}
	if cfg.Entropy == nil {
		return []byte("null"), nil
	}
	return json.Marshal(cfg.Entropy)
}
func (c *Client) PutEntropy(e EntropyDevice) error { return c.Do("PUT", "/entropy", e) }

// DefaultSerialRateLimiter bounds serial output when the user
// configured a serial device without a rate limiter: 256KiB/s with a
// 256KiB burst. A chatty/broken guest must not fill the host disk via
// serial_out_path (the console log itself is separately bounded by
// rotation in the supervisor). Explicit buckets are never replaced;
// --bw-bytes sets a different bound.
func DefaultSerialRateLimiter() *TokenBucket {
	return &TokenBucket{Size: 256 * 1024, OneTimeBurst: 256 * 1024, RefillTime: 1000}
}

func (c *Client) PutSerial(s SerialConfig) error {
	if s.RateLimiter == nil {
		s.RateLimiter = DefaultSerialRateLimiter()
	}
	return c.Do("PUT", "/serial", s)
}
func (c *Client) PutMMDSConfig(cfg MmdsConfig) error { return c.Do("PUT", "/mmds/config", cfg) }
func (c *Client) PutMMDS(data any) error             { return c.Do("PUT", "/mmds", data) }
func (c *Client) PatchMMDS(data any) error           { return c.Do("PATCH", "/mmds", data) }
func (c *Client) GetMMDS() ([]byte, error)           { return c.Get("/mmds") }
func (c *Client) PutLogger(l Logger) error           { return c.Do("PUT", "/logger", l) }
func (c *Client) PutMetrics(m Metrics) error         { return c.Do("PUT", "/metrics", m) }
