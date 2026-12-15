package fc

// Balloon maps Firecracker PUT /balloon (v1.19.0-dev).
type Balloon struct {
	AmountMiB             int  `json:"amount_mib"`
	DeflateOnOOM          bool `json:"deflate_on_oom"`
	StatsPollingIntervalS int  `json:"stats_polling_interval_s,omitempty"`
	FreePageReporting     bool `json:"free_page_reporting,omitempty"`
	FreePageHinting       bool `json:"free_page_hinting,omitempty"`
}

// BalloonUpdate maps PATCH /balloon.
type BalloonUpdate struct {
	AmountMiB int `json:"amount_mib"`
}

// BalloonStatsUpdate maps PATCH /balloon/statistics.
type BalloonStatsUpdate struct {
	StatsPollingIntervalS int `json:"stats_polling_interval_s"`
}

// BalloonHintingStart maps POST /balloon/hinting/start.
type BalloonHintingStart struct {
	AcknowledgeCount int `json:"acknowledge_count,omitempty"`
}

// HotplugMemory maps PUT /hotplug/memory (v1.19.0-dev).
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

// SerialConfig maps PUT /serial.
type SerialConfig struct {
	SerialOutPath string       `json:"serial_out_path,omitempty"`
	RateLimiter   *RateLimiter `json:"rate_limiter,omitempty"`
}

// MmdsConfig maps PUT /mmds/config (v1.19.0-dev).
type MmdsConfig struct {
	Version           string   `json:"version,omitempty"` // V1|V2
	IPv4Address       string   `json:"ipv4_address,omitempty"`
	NetworkInterfaces []string `json:"network_interfaces"`
	ImdsCompat        bool     `json:"imds_compat,omitempty"`
	DisableHostGet    bool     `json:"disable_host_get,omitempty"` // new in 1.19.0-dev
}

// Logger maps PUT /logger.
type Logger struct {
	LogPath       string `json:"log_path"`
	Level         string `json:"level,omitempty"` // Error|Warning|Info|Debug|Off
	ShowLevel     bool   `json:"show_level,omitempty"`
	ShowLogOrigin bool   `json:"show_log_origin,omitempty"`
	Options       []string `json:"options,omitempty"`
}

// Metrics maps PUT /metrics.
type Metrics struct {
	MetricsPath string `json:"metrics_path"`
}

func (c *Client) GetBalloon() ([]byte, error)                 { return c.Get("/balloon") }
func (c *Client) PutBalloon(b Balloon) error                  { return c.Do("PUT", "/balloon", b) }
func (c *Client) PatchBalloon(u BalloonUpdate) error          { return c.Do("PATCH", "/balloon", u) }
func (c *Client) GetBalloonStats() ([]byte, error)            { return c.Get("/balloon/statistics") }
func (c *Client) PatchBalloonStats(s BalloonStatsUpdate) error { return c.Do("PATCH", "/balloon/statistics", s) }
func (c *Client) GetBalloonHintingStatus() ([]byte, error)    { return c.Get("/balloon/hinting/status") }
func (c *Client) StartBalloonHinting(s *BalloonHintingStart) error {
	if s == nil {
		return c.Do("POST", "/balloon/hinting/start", map[string]any{})
	}
	return c.Do("POST", "/balloon/hinting/start", s)
}
func (c *Client) StopBalloonHinting() error { return c.Do("POST", "/balloon/hinting/stop", map[string]any{}) }

func (c *Client) GetHotplugMemory() ([]byte, error)               { return c.Get("/hotplug/memory") }
func (c *Client) PutHotplugMemory(m HotplugMemory) error          { return c.Do("PUT", "/hotplug/memory", m) }
func (c *Client) PatchHotplugMemory(u HotplugMemoryUpdate) error  { return c.Do("PATCH", "/hotplug/memory", u) }

func (c *Client) GetEntropy() ([]byte, error)            { return c.Get("/entropy") }
func (c *Client) PutEntropy(e EntropyDevice) error       { return c.Do("PUT", "/entropy", e) }
func (c *Client) PutSerial(s SerialConfig) error         { return c.Do("PUT", "/serial", s) }
func (c *Client) PutMMDSConfig(cfg MmdsConfig) error     { return c.Do("PUT", "/mmds/config", cfg) }
func (c *Client) PutMMDS(data any) error                 { return c.Do("PUT", "/mmds", data) }
func (c *Client) PatchMMDS(data any) error               { return c.Do("PATCH", "/mmds", data) }
func (c *Client) GetMMDS() ([]byte, error)               { return c.Get("/mmds") }
func (c *Client) PutLogger(l Logger) error               { return c.Do("PUT", "/logger", l) }
func (c *Client) PutMetrics(m Metrics) error             { return c.Do("PUT", "/metrics", m) }
