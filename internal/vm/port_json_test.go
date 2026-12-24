package vm

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/network"
)

func capturePort(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	ferr := fn()
	_ = w.Close()
	os.Stdout = old
	b, _ := io.ReadAll(r)
	return string(b), ferr
}

// port ls/inspect --json: stable fields, [] when empty.
func TestPortJSON(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())

	out, err := capturePort(t, func() error { return PortGroup([]string{"ls", "--json"}) })
	if err != nil || strings.TrimSpace(out) != "[]" {
		t.Fatalf("empty port ls --json = %q err=%v, want []", out, err)
	}
	out, err = capturePort(t, func() error { return PortGroup([]string{"--json"}) })
	if err != nil || strings.TrimSpace(out) != "[]" {
		t.Fatalf("bare port --json = %q err=%v, want []", out, err)
	}

	writeRecord(t, &KotoVM{Name: "web", State: "created", Ports: []network.PortMap{
		{HostIP: "127.0.0.1", Host: 8080, Guest: 80, Proto: "tcp"},
		{Host: 5353, Guest: 53, Proto: "udp"},
	}})

	out, err = capturePort(t, func() error { return PortGroup([]string{"ls", "--json"}) })
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 2 {
		t.Fatalf("port ls --json = %q err=%v", out, err)
	}
	if rows[0]["vm"] != "web" || rows[0]["host_ip"] != "127.0.0.1" ||
		rows[0]["host_port"] != float64(8080) || rows[0]["guest_port"] != float64(80) ||
		rows[0]["protocol"] != "tcp" || rows[0]["id"] != "127.0.0.1:8080/tcp" ||
		rows[0]["mapping"] != "127.0.0.1:8080->80/tcp" {
		t.Errorf("port ls --json[0] = %v", rows[0])
	}

	// VM filter + bare NAME form.
	out, err = capturePort(t, func() error { return PortGroup([]string{"web", "--json"}) })
	if err != nil || !strings.Contains(out, `"host_port": 5353`) {
		t.Errorf("port web --json = %q err=%v", out, err)
	}
	out, err = capturePort(t, func() error { return PortGroup([]string{"ls", "ghost", "--json"}) })
	if err != nil || strings.TrimSpace(out) != "[]" {
		t.Errorf("port ls ghost --json = %q err=%v, want []", out, err)
	}

	out, err = capturePort(t, func() error { return PortGroup([]string{"inspect", "--json", "5353/udp"}) })
	if err != nil {
		t.Fatal(err)
	}
	var one map[string]any
	if err := json.Unmarshal([]byte(out), &one); err != nil || one["id"] != "5353/udp" || one["vm"] != "web" {
		t.Errorf("port inspect --json = %q err=%v", out, err)
	}
	if _, err := capturePort(t, func() error { return PortGroup([]string{"ls", "--bogus"}) }); err == nil {
		t.Error("port ls --bogus accepted")
	}
}
