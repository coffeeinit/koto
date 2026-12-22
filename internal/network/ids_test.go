package network

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
)

func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	fnErr := fn()
	_ = w.Close()
	os.Stdout = old
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	return buf.String(), fnErr
}

func TestNetworkLoadAmbiguousCanonicalAndListIDs(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	a := &Network{ID: "abcd1111111111111111111111111111", Name: "front", Subnet: "10.10.0.0/24", Gateway: "10.10.0.1", Created: "2026-01-01T00:00:00Z"}
	b := &Network{ID: "abcd2222222222222222222222222222", Name: "back", Subnet: "10.20.0.0/24", Gateway: "10.20.0.1", Created: "2026-01-01T00:00:00Z"}
	for _, n := range []*Network{a, b} {
		if err := Save(n); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Load("abcd"); !errs.IsAmbiguous(err) {
		t.Fatalf("ambiguous prefix: %v", err)
	}
	got, err := Load("abcd1111")
	if err != nil || got.Name != "front" {
		t.Fatalf("canonical load: %+v %v", got, err)
	}
	out, err := captureStdout(t, func() error { return Group([]string{"ls", "--json"}, Hooks{}) })
	if err != nil || !strings.Contains(out, `"FullID": "`+a.ID+`"`) {
		t.Fatalf("ls json FullID: %v\n%s", err, out)
	}
	out, err = captureStdout(t, func() error { return Group([]string{"ls", "-q"}, Hooks{}) })
	if err != nil || !strings.Contains(out, a.ID) || strings.Contains(out, "front") {
		t.Fatalf("ls -q must print IDs: %v\n%s", err, out)
	}
	// connect by ID prefix passes the canonical name to the hook.
	var connected string
	h := Hooks{Connect: func(netName, vmName string, connect bool) error {
		connected = netName
		return nil
	}}
	if err := Group([]string{"connect", "abcd1111", "web"}, h); err != nil {
		t.Fatal(err)
	}
	if connected != "front" {
		t.Fatalf("connect canonical name = %q", connected)
	}
}
