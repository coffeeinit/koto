// Package fc is the typed client for the Firecracker v1.19.0 API over a unix socket.
package fc

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

// TargetVersion is the Firecracker Swagger/API version targeted by this package.
const TargetVersion = "1.19.0"

// UnplugParams is the JSON body of the hot-unplug DELETEs
// (/drives/{id}, /pmem/{id}, /network-interfaces/{id},
// /device-passthrough/{id}). Force is sent explicitly, including false
// for a graceful unplug; there is no ?force= query parameter.
type UnplugParams struct {
	Force bool `json:"force"`
}

// Error is the Firecracker API error body: {"fault_message": "..."}.
type Error struct {
	FaultMessage string `json:"fault_message"`
}

func (e Error) Error() string { return e.FaultMessage }

// faultMessage extracts fault_message from an error response body,
// falling back to the raw body when it is not a Firecracker error.
func faultMessage(body []byte) string {
	var e Error
	if err := json.Unmarshal(body, &e); err == nil && e.FaultMessage != "" {
		return e.FaultMessage
	}
	return strings.TrimSpace(string(body))
}

// Client talks to one Firecracker API socket.
type Client struct {
	sock string
	hc   *http.Client
}

// NewClient returns a client for the socket at sock.
func NewClient(sock string) *Client {
	return &Client{
		sock: sock,
		hc: &http.Client{
			Timeout: 30 * time.Second,
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					var d net.Dialer
					return d.DialContext(ctx, "unix", sock)
				},
			},
		},
	}
}

// Do sends a request with an optional JSON body. Non-2xx answers are errors.
func (c *Client) Do(method, path string, body any) error {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, "http://localhost"+path, rdr)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return errs.Fail(errs.ExitHost, "firecracker api %s: %v", path, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return errs.Fail(errs.ExitFailed, "firecracker %s: %s", path, faultMessage(b))
	}
	return nil
}

// Get sends a GET request and returns the raw response body.
func (c *Client) Get(path string) ([]byte, error) {
	req, err := http.NewRequest("GET", "http://localhost"+path, nil)
	if err != nil {
		return nil, errs.Fail(errs.ExitFailed, "%v", err)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, errs.Fail(errs.ExitHost, "firecracker api %s: %v", path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, errs.Fail(errs.ExitFailed, "%v", err)
	}
	if resp.StatusCode >= 300 {
		return nil, errs.Fail(errs.ExitFailed, "firecracker %s: %s", path, faultMessage(data))
	}
	return data, nil
}

// GetJSON sends a GET request and decodes the JSON body into out.
func (c *Client) GetJSON(path string, out any) error {
	data, err := c.Get(path)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return errs.Fail(errs.ExitFailed, "firecracker %s decode: %v", path, err)
	}
	return nil
}

// WaitReady polls the socket until the API answers or the timeout passes.
func (c *Client) WaitReady(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if util.FileExists(c.sock) {
			if err := c.Do("GET", "/", nil); err == nil {
				return nil
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return errs.Fail(errs.ExitHost, "firecracker api socket %s did not come up", c.sock)
}

// SetState changes the VM state. Valid values are "Paused" and "Resumed".
func (c *Client) SetState(state string) error {
	return c.Do("PATCH", "/vm", VmState{State: state})
}

// Version returns the first line of "firecracker --version", or "" when the binary is missing.
func Version() string {
	p, err := exec.LookPath("firecracker")
	if err != nil {
		return ""
	}
	out, err := exec.Command(p, "--version").CombinedOutput()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.Split(string(out), "\n")[0])
}

// UnplugPollTimeout bounds how long a graceful hot-unplug waits for
// the device to disappear from GET /vm/config. A guest that never
// releases the device (driver busy, no hotplug support) must surface
// as an error, not a silent "detached" while the device is still live.
var UnplugPollTimeout = 10 * time.Second

// UnplugPollInterval is the GET /vm/config poll cadence while waiting.
var UnplugPollInterval = 200 * time.Millisecond

// waitDeviceGone polls GET /vm/config until gone reports the device
// absent, or UnplugPollTimeout passes.
func (c *Client) waitDeviceGone(kind, id string, gone func(*FullVmConfiguration) bool) error {
	deadline := time.Now().Add(UnplugPollTimeout)
	for {
		cfg, err := c.GetVmConfig()
		if err != nil {
			return err
		}
		if gone(cfg) {
			return nil
		}
		if time.Now().After(deadline) {
			return errs.Fail(errs.ExitFailed,
				"graceful unplug of %s %s: still present in GET /vm/config after %s (guest did not release it); retry, or force it with --force",
				kind, id, UnplugPollTimeout)
		}
		time.Sleep(UnplugPollInterval)
	}
}

// ParseVersion extracts (major, minor, patch) from a Firecracker
// version string: "1.19.0", "v1.19.0", or a --version first line like
// "Firecracker v1.19.0". ok=false when no version is present.
func ParseVersion(s string) (major, minor, patch int, ok bool) {
	for _, field := range strings.Fields(s) {
		v := strings.TrimPrefix(strings.Trim(field, "(),"), "v")
		parts := strings.Split(v, ".")
		if len(parts) < 2 || len(parts) > 3 {
			continue
		}
		nums := make([]int, 3)
		good := true
		for i, p := range parts {
			// Strip a pre-release/build suffix on the last part.
			if j := strings.IndexAny(p, "-+"); j >= 0 {
				p = p[:j]
			}
			n, err := strconv.Atoi(p)
			if err != nil || n < 0 {
				good = false
				break
			}
			nums[i] = n
		}
		if good {
			return nums[0], nums[1], nums[2], true
		}
	}
	return 0, 0, 0, false
}

// CheckVersionString gates a Firecracker version against the pinned
// v1.19 API: older (or unparseable/missing) is a hard error naming
// the fix, newer returns a warning (the v1.19 swagger surface koto
// sends may not match), 1.19.x is clean.
func CheckVersionString(s string) (warning string, err error) {
	major, minor, _, ok := ParseVersion(s)
	if !ok {
		return "", errs.Fail(errs.ExitHost,
			"cannot determine Firecracker version from %q; koto requires Firecracker v%s (check: firecracker --version)", s, TargetVersion)
	}
	if major < 1 || (major == 1 && minor < 19) {
		return "", errs.Fail(errs.ExitHost,
			"Firecracker %s is too old: koto requires v%s or newer (the v1.19 API: sync_snapshot_files, disable_host_get, pcie hotplug); upgrade firecracker (and jailer) from the v%s release",
			strings.TrimSpace(s), TargetVersion, TargetVersion)
	}
	if major > 1 || minor > 19 {
		return "warn  Firecracker " + strings.TrimSpace(s) + " is newer than the pinned v" + TargetVersion +
			" API koto targets; proceeding, but snapshot format/API drift is possible", nil
	}
	return "", nil
}

// CheckVersion gates the live Firecracker via GET /version.
func (c *Client) CheckVersion() (warning string, err error) {
	v, err := c.GetVersion()
	if err != nil {
		return "", err
	}
	return CheckVersionString(v.FirecrackerVersion)
}

// CheckBinaryVersion gates the firecracker binary on PATH via
// --version, before any process or network side effect.
func CheckBinaryVersion() (warning string, err error) {
	v := Version()
	if v == "" {
		return "", errs.Fail(errs.ExitHost,
			"firecracker binary not found or --version failed; koto requires Firecracker v%s on PATH", TargetVersion)
	}
	return CheckVersionString(v)
}
