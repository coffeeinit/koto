// Package nodeagent is the outbound Central agent. The node dials
// Central; Central never dials the node. No inbound port opens here.
package nodeagent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
)

// Config is the persisted join result. NodeToken is a secret.
type Config struct {
	CentralURL string            `json:"central_url"`
	NodeID     string            `json:"node_id"`
	NodeToken  string            `json:"node_token"`
	Name       string            `json:"name"`
	Region     string            `json:"region,omitempty"`
	Labels     map[string]string `json:"labels,omitempty"`
	JoinedAt   string            `json:"joined_at"`
}

// SyncPolicy comes from Central join/heartbeat/sync responses.
type SyncPolicy struct {
	HeartbeatIntervalSeconds  int  `json:"heartbeat_interval_seconds"`
	HeartbeatLeaseSeconds     int  `json:"heartbeat_lease_seconds"`
	VMSyncOnChange            bool `json:"vm_sync_on_change"`
	VMSyncFullIntervalSeconds int  `json:"vm_sync_full_interval_seconds"`
	CommandPollWaitSeconds    int  `json:"command_poll_wait_seconds"`
}

func (p SyncPolicy) withDefaults() SyncPolicy {
	if p.HeartbeatIntervalSeconds <= 0 {
		p.HeartbeatIntervalSeconds = 10
	}
	if p.VMSyncFullIntervalSeconds <= 0 {
		p.VMSyncFullIntervalSeconds = 60
	}
	if p.CommandPollWaitSeconds <= 0 {
		p.CommandPollWaitSeconds = 25
	}
	return p
}

// Capacity mirrors the Central node status shape. The allocatable/
// allocated fields are additive: Central's scheduler places VMs from
// VM-record allocation, not host-used noise (docs/SCALE.md).
type Capacity struct {
	CPUCores       int `json:"cpu_cores"`
	MemoryTotalMiB int `json:"memory_total_mib"`
	MemoryUsedMiB  int `json:"memory_used_mib"`
	DiskTotalGiB   int `json:"disk_total_gib"`
	DiskUsedGiB    int `json:"disk_used_gib"`
	// Allocatable = budget under overcommit limits; Allocated =
	// sum of non-exited VM records; Free = headroom.
	AllocatableVCPUs     int   `json:"allocatable_vcpus,omitempty"`
	AllocatedVCPUs       int   `json:"allocated_vcpus,omitempty"`
	AllocatableMemoryMiB int64 `json:"allocatable_memory_mib,omitempty"`
	AllocatedMemoryMiB   int64 `json:"allocated_memory_mib,omitempty"`
	FreeMemoryMiB        int64 `json:"free_memory_mib,omitempty"`
	VMsAllocated         int   `json:"vms_allocated,omitempty"`
	VMsRunning           int   `json:"vms_running,omitempty"`
	MaxVMs               int   `json:"max_vms,omitempty"`
	Images               int   `json:"images,omitempty"`
}

// Status is the heartbeat body. Metrics, VMMetrics and LogLines are
// additive fields; an older Central ignores them.
type Status struct {
	Arch               string            `json:"arch"`
	KVMavailable       bool              `json:"kvm_available"`
	FirecrackerVersion string            `json:"firecracker_version,omitempty"`
	KernelVersion      string            `json:"kernel_version,omitempty"`
	Region             string            `json:"region,omitempty"`
	Labels             map[string]string `json:"labels,omitempty"`
	Capacity           Capacity          `json:"capacity"`
	Metrics            *NodeMetrics      `json:"metrics,omitempty"`
	VMMetrics          []VMMetric        `json:"vm_metrics,omitempty"`
	LogLines           []string          `json:"log_lines,omitempty"`
}

// Command is one queued Central command.
type Command struct {
	ID         string         `json:"id"`
	CommandID  string         `json:"command_id"`
	Action     string         `json:"action"`
	TargetType string         `json:"target_type"`
	TargetID   string         `json:"target_id"`
	Status     string         `json:"status"`
	Payload    map[string]any `json:"payload"`
}

// Result is the ack body for one command. Data and ContentBase64
// are additive fields; an older Central ignores them.
type Result struct {
	OK            bool           `json:"ok"`
	Detail        string         `json:"detail"`
	ConsoleURL    string         `json:"console_url,omitempty"`
	Logs          string         `json:"logs,omitempty"`
	Data          map[string]any `json:"data,omitempty"`
	ContentBase64 string         `json:"content_base64,omitempty"`
}

// Executor runs one command on local VM operations. Main wires it.
type Executor func(cmd Command) Result

// Client talks to Central. HTTP is injectable for tests.
type Client struct {
	Base  string
	Token string
	HTTP  *http.Client
}

// ValidateCentralURL requires https for Central (join token and
// bearer travel on this link; commands execute as root). Plain http
// is allowed only to loopback, for local development.
func ValidateCentralURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid central URL %q", raw)
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" {
		host := u.Hostname()
		if host == "localhost" {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
	}
	return fmt.Errorf("central URL %q must be https (http allowed only to loopback): join token and root commands travel on this link", raw)
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 40 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 0 && via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
			return fmt.Errorf("central redirect downgrades https to %s; refusing", req.URL.Scheme)
		}
		if len(via) >= 5 {
			return fmt.Errorf("central: too many redirects")
		}
		return nil
	}}
}

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.Base, "/")+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(data))
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			msg = e.Error
		}
		return fmt.Errorf("central %s %s: %s (%s)", method, path, resp.Status, msg)
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

// ConfigPath is the agent config file under the state home.
func ConfigPath() string {
	if p := os.Getenv("KOTO_AGENT_CONFIG"); p != "" {
		return p
	}
	return state.StatePath("agent.json")
}

func SaveConfig(cfg Config) error {
	if err := os.MkdirAll(filepath.Dir(ConfigPath()), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := ConfigPath() + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, ConfigPath())
}

func LoadConfig() (Config, error) {
	var cfg Config
	b, err := os.ReadFile(ConfigPath())
	if err != nil {
		return cfg, err
	}
	err = json.Unmarshal(b, &cfg)
	return cfg, err
}

// CollectStatus reads local capacity and versions. Best effort only.
func CollectStatus(region string, labels map[string]string) Status {
	st := Status{Arch: runtime.GOARCH, Region: region, Labels: labels}
	if _, err := os.Stat("/dev/kvm"); err == nil {
		st.KVMavailable = true
	}
	if b, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		st.KernelVersion = strings.TrimSpace(string(b))
	}
	if out, err := exec.Command("firecracker", "--version").Output(); err == nil {
		st.FirecrackerVersion = strings.TrimSpace(strings.Split(string(out), "\n")[0])
	}
	st.Capacity.CPUCores = runtime.NumCPU()
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		var total, avail int
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) >= 2 {
				n, _ := strconv.Atoi(f[1])
				if f[0] == "MemTotal:" {
					total = n / 1024
				}
				if f[0] == "MemAvailable:" {
					avail = n / 1024
				}
			}
		}
		st.Capacity.MemoryTotalMiB = total
		if total > avail {
			st.Capacity.MemoryUsedMiB = total - avail
		}
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(state.Home(), &fs); err == nil {
		total := int64(fs.Blocks) * int64(fs.Bsize)
		free := int64(fs.Bavail) * int64(fs.Bsize)
		st.Capacity.DiskTotalGiB = int(total >> 30)
		st.Capacity.DiskUsedGiB = int((total - free) >> 30)
	}
	{
		r := vm.CapacityReport()
		st.Capacity.AllocatableVCPUs = r.Allocated.VCPUs + r.FreeVCPUs
		st.Capacity.AllocatedVCPUs = r.Allocated.VCPUs
		st.Capacity.AllocatedMemoryMiB = r.Allocated.MemoryMiB
		st.Capacity.FreeMemoryMiB = r.FreeMemoryMiB
		st.Capacity.AllocatableMemoryMiB = r.Allocated.MemoryMiB + r.FreeMemoryMiB
		st.Capacity.VMsAllocated = r.Allocated.VMs
		st.Capacity.VMsRunning = r.Allocated.Running
		st.Capacity.MaxVMs = r.Limits.MaxVMs
	}
	metrics := CollectNodeMetrics()
	st.Metrics = &metrics
	st.VMMetrics = CollectVMMetrics()
	st.LogLines = NodeLogLines(HeartbeatLogLines)
	return st
}

// VMSyncBody builds the sync payload from local VM records.
func VMSyncBody(full bool) map[string]any {
	vms := []map[string]any{}
	for _, v := range vm.List() {
		status := map[string]string{
			"running": "Running", "paused": "Paused",
			"created": "Stopped", "exited": "Stopped", "starting": "Starting",
		}[v.State]
		if status == "" {
			status = v.State
		}
		health := "Unknown"
		if v.State == "running" {
			health = "Healthy"
		}
		labels := v.Labels
		if labels == nil {
			labels = map[string]string{}
		}
		project := labels["koto.io/project"]
		if project == "" {
			project = "default"
		}
		diskGiB := 0
		if n, err := strconv.Atoi(strings.TrimSuffix(strings.ToUpper(v.DiskSize), "G")); err == nil {
			diskGiB = n
		}
		vms = append(vms, map[string]any{
			"resource_id": v.Name, "title": v.Name, "status": status,
			"health": health, "project": project, "labels": labels,
			"vcpus": v.CPUs, "memory_megabytes": v.MemoryMiB,
			"disk_gigabytes": diskGiB, "image": v.Image, "ip": v.IP,
		})
	}
	return map[string]any{"full": full, "vms": vms}
}

func syncHash(body map[string]any) string {
	b, _ := json.Marshal(body["vms"])
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Join trades a one-time join token for a node token.
func Join(ctx context.Context, client *Client, token, name, region string, labels map[string]string) (Config, SyncPolicy, error) {
	var resp struct {
		NodeID    string     `json:"node_id"`
		NodeToken string     `json:"node_token"`
		Sync      SyncPolicy `json:"sync"`
	}
	st := CollectStatus(region, labels)
	body := map[string]any{
		"token": token, "name": name, "region": region,
		"labels": labels, "capacity": st.Capacity,
		"arch": st.Arch, "kvm_available": st.KVMavailable,
		"firecracker_version": st.FirecrackerVersion,
		"kernel_version":      st.KernelVersion,
		"metrics":             st.Metrics,
		"vm_metrics":          st.VMMetrics,
		"log_lines":           st.LogLines,
	}
	if err := client.do(ctx, "POST", "/api/koto/v1/agent/join", body, &resp); err != nil {
		return Config{}, SyncPolicy{}, err
	}
	if resp.NodeID == "" || resp.NodeToken == "" {
		return Config{}, SyncPolicy{}, fmt.Errorf("central join response lacks node_id or node_token")
	}
	cfg := Config{
		CentralURL: strings.TrimRight(client.Base, "/"),
		NodeID:     resp.NodeID, NodeToken: resp.NodeToken,
		Name: name, Region: region, Labels: labels,
		JoinedAt: time.Now().UTC().Format(time.RFC3339),
	}
	return cfg, resp.Sync.withDefaults(), SaveConfig(cfg)
}

// Backoff is exponential with a cap. attempt starts at 0.
func Backoff(attempt int) time.Duration {
	d := time.Second << min(attempt, 5)
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	return d
}

// Agent is the run loop state. Fields are injectable for tests.
type Agent struct {
	Cfg     Config
	Client  *Client
	Exec    Executor
	Policy  SyncPolicy
	Sleep   func(ctx context.Context, d time.Duration) error
	Logf    func(format string, args ...any)
	NowFunc func() time.Time
}

func (a *Agent) logf(format string, args ...any) {
	if a.Logf != nil {
		a.Logf(format, args...)
	}
}

func (a *Agent) sleep(ctx context.Context, d time.Duration) error {
	if a.Sleep != nil {
		return a.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (a *Agent) heartbeat(ctx context.Context) error {
	var resp struct {
		Sync SyncPolicy `json:"sync"`
	}
	path := "/api/koto/v1/nodes/" + a.Cfg.NodeID + "/heartbeat"
	if err := a.Client.do(ctx, "POST", path, CollectStatus(a.Cfg.Region, a.Cfg.Labels), &resp); err != nil {
		return err
	}
	if resp.Sync.HeartbeatIntervalSeconds > 0 {
		a.Policy = resp.Sync.withDefaults()
	}
	return nil
}

func (a *Agent) syncVMs(ctx context.Context, full bool) (string, error) {
	body := VMSyncBody(full)
	path := "/api/koto/v1/nodes/" + a.Cfg.NodeID + "/vms"
	if err := a.Client.do(ctx, "POST", path, body, nil); err != nil {
		return "", err
	}
	return syncHash(body), nil
}

// PollOnce pulls queued commands, runs each, and posts each result.
func (a *Agent) PollOnce(ctx context.Context) (int, error) {
	wait := a.Policy.withDefaults().CommandPollWaitSeconds
	var resp struct {
		Commands []Command `json:"commands"`
	}
	path := fmt.Sprintf("/api/koto/v1/agent/commands?wait=%d", wait)
	if err := a.Client.do(ctx, "GET", path, nil, &resp); err != nil {
		return 0, err
	}
	for _, cmd := range resp.Commands {
		res := a.Exec(cmd)
		id := cmd.ID
		if id == "" {
			id = cmd.CommandID
		}
		rpath := "/api/koto/v1/agent/commands/" + id + "/result"
		if err := a.Client.do(ctx, "POST", rpath, res, nil); err != nil {
			return len(resp.Commands), err
		}
		a.logf("command %s %s ok=%v", cmd.Action, cmd.TargetID, res.OK)
	}
	return len(resp.Commands), nil
}

// Run is the outbound loop. It returns on context cancel (SIGTERM).
func (a *Agent) Run(ctx context.Context) error {
	a.Policy = a.Policy.withDefaults()
	attempt := 0
	lastHash := ""
	lastFull := time.Time{}
	lastBeat := time.Time{}
	for {
		if ctx.Err() != nil {
			return nil
		}
		now := time.Now()
		if a.NowFunc != nil {
			now = a.NowFunc()
		}
		err := func() error {
			if now.Sub(lastBeat) >= time.Duration(a.Policy.HeartbeatIntervalSeconds)*time.Second {
				if err := a.heartbeat(ctx); err != nil {
					return err
				}
				lastBeat = now
			}
			fullDue := now.Sub(lastFull) >= time.Duration(a.Policy.VMSyncFullIntervalSeconds)*time.Second
			body := VMSyncBody(fullDue)
			if fullDue || syncHash(body) != lastHash {
				h, err := a.syncVMs(ctx, fullDue)
				if err != nil {
					return err
				}
				lastHash = h
				if fullDue {
					lastFull = now
				}
			}
			_, err := a.PollOnce(ctx)
			return err
		}()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			a.logf("central link error: %v; retry in %s", err, Backoff(attempt))
			if serr := a.sleep(ctx, Backoff(attempt)); serr != nil {
				return nil
			}
			attempt++
			continue
		}
		attempt = 0
	}
}

const usage = cli.UsageAgentNode

// Group implements koto agent join|run|status|leave.
func Group(rest []string, exec Executor) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "%s", usage)
	}
	switch rest[0] {
	case "join":
		return joinCmd(rest[1:])
	case "run":
		return runCmd(exec)
	case "status":
		return statusCmd()
	case "leave":
		return leaveCmd()
	case "-h", "--help", "help":
		fmt.Print(usage)
		return nil
	}
	return errs.Fail(errs.ExitUsage, "unknown agent command %q\n%s", rest[0], usage)
}

func joinCmd(args []string) error {
	var central, token, name, region string
	labels := map[string]string{}
	for i := 0; i < len(args); i++ {
		next := func() (string, error) {
			if i+1 >= len(args) {
				return "", errs.Fail(errs.ExitUsage, "flag %s needs a value", args[i])
			}
			i++
			return args[i], nil
		}
		var err error
		switch {
		case args[i] == "--central":
			central, err = next()
		case strings.HasPrefix(args[i], "--central="):
			central = strings.TrimPrefix(args[i], "--central=")
		case args[i] == "--token":
			token, err = next()
		case strings.HasPrefix(args[i], "--token="):
			token = strings.TrimPrefix(args[i], "--token=")
		case args[i] == "--name":
			name, err = next()
		case strings.HasPrefix(args[i], "--name="):
			name = strings.TrimPrefix(args[i], "--name=")
		case args[i] == "--region":
			region, err = next()
		case strings.HasPrefix(args[i], "--region="):
			region = strings.TrimPrefix(args[i], "--region=")
		case args[i] == "--label":
			var v string
			v, err = next()
			if err == nil {
				k, val, ok := strings.Cut(v, "=")
				if !ok || k == "" {
					return errs.Fail(errs.ExitUsage, "label %q must be k=v", v)
				}
				labels[k] = val
			}
		case strings.HasPrefix(args[i], "--label="):
			v := strings.TrimPrefix(args[i], "--label=")
			k, val, ok := strings.Cut(v, "=")
			if !ok || k == "" {
				return errs.Fail(errs.ExitUsage, "label %q must be k=v", v)
			}
			labels[k] = val
		default:
			return errs.Fail(errs.ExitUsage, "unknown flag %q\n%s", args[i], usage)
		}
		if err != nil {
			return err
		}
	}
	if central == "" || token == "" {
		return errs.Fail(errs.ExitUsage, "join needs --central and --token\n%s", usage)
	}
	if err := ValidateCentralURL(central); err != nil {
		return errs.Fail(errs.ExitUsage, "%v", err)
	}
	if name == "" {
		name, _ = os.Hostname()
	}
	client := &Client{Base: central}
	cfg, _, err := Join(context.Background(), client, token, name, region, labels)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "agent join failed: %v", err)
	}
	util.Outf("joined central %s as node %s (%s)", cfg.CentralURL, cfg.Name, cfg.NodeID)
	util.Outf("config: %s", ConfigPath())
	util.Outf("next: koto agent run")
	return nil
}

func runCmd(exec Executor) error {
	cfg, err := LoadConfig()
	if err != nil {
		return errs.Fail(errs.ExitFailed, "no agent config at %s; run koto agent join first", ConfigPath())
	}
	if err := ValidateCentralURL(cfg.CentralURL); err != nil {
		return errs.Fail(errs.ExitFailed, "%v; re-join with an https central URL", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	a := &Agent{
		Cfg: cfg, Exec: exec,
		Client: &Client{Base: cfg.CentralURL, Token: cfg.NodeToken},
		Logf:   func(f string, args ...any) { util.Logf("agent: "+f, args...) },
	}
	util.Logf("agent: node %s dials %s (outbound only)", cfg.NodeID, cfg.CentralURL)
	return a.Run(ctx)
}

func statusCmd() error {
	cfg, err := LoadConfig()
	if err != nil {
		util.Outf("not joined (no config at %s)", ConfigPath())
		return nil
	}
	util.Outf("central: %s", cfg.CentralURL)
	util.Outf("node: %s (%s)", cfg.Name, cfg.NodeID)
	util.Outf("region: %s", cfg.Region)
	util.Outf("labels: %v", cfg.Labels)
	util.Outf("joined: %s", cfg.JoinedAt)
	util.Outf("config: %s", ConfigPath())
	return nil
}

func leaveCmd() error {
	if err := os.Remove(ConfigPath()); err != nil {
		if os.IsNotExist(err) {
			util.Outf("not joined")
			return nil
		}
		return errs.Fail(errs.ExitFailed, "remove agent config: %v", err)
	}
	util.Outf("left central; agent config removed")
	return nil
}
