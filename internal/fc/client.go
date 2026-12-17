// Package fc is the typed client for the Firecracker v1.19.0-dev API over a unix socket.
package fc

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

// TargetVersion is the Firecracker Swagger/API version targeted by this package.
const TargetVersion = "1.19.0-dev"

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
		return errs.Fail(errs.ExitFailed, "firecracker %s: %s", path, strings.TrimSpace(string(b)))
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
		return nil, errs.Fail(errs.ExitFailed, "firecracker %s: %s", path, strings.TrimSpace(string(data)))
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
