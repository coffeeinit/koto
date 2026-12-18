package supervisor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/jailer"
	"github.com/coffeeinit/koto/internal/vm"
)

func TestParseFirecrackerStartAllFlags(t *testing.T) {
	name, f, err := parseFirecrackerStart([]string{
		"web", "--api-sock", "/tmp/web.sock", "--boot-timer",
		"--config-file", "/tmp/fc.json", "--http-api-max-payload-size", "1M",
		"--level", "debug", "--log-path", "/tmp/fc.log",
		"--metrics-path", "/tmp/metrics.json", "--mmds-size-limit=512k",
		"--no-seccomp",
	})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if name != "web" || !f.opts.BootTimer || f.opts.Level != "Debug" ||
		f.opts.HTTPAPIMaxPayloadSize != 1<<20 || f.opts.MMDSSizeLimit != 512<<10 ||
		!f.noSeccomp || f.opts.NoAPI {
		t.Fatalf("unexpected parse: name=%s flags=%+v", name, f)
	}
	for _, flag := range []string{"api-sock", "boot-timer", "config-file", "level", "no-seccomp"} {
		if !f.seen[flag] {
			t.Fatalf("flag %s not marked seen", flag)
		}
	}
	if f.seen["no-api"] || f.seen["seccomp-filter"] {
		t.Fatal("absent flags marked seen")
	}
}

func TestParseFirecrackerStartRejects(t *testing.T) {
	for _, args := range [][]string{
		{},                      // no VM
		{"web", "db"},           // two VMs
		{"web", "--level", "2"}, // numeric level is not a logger level
		{"web", "--http-api-max-payload-size", "lots"},
		{"web", "--mmds-size-limit", "-5"},
		{"web", "--no-seccomp", "--seccomp-filter", "/tmp/f.bpf"},
		{"web", "--bogus"},
	} {
		if _, _, err := parseFirecrackerStart(args); err == nil {
			t.Fatalf("parse %v: expected error", args)
		}
	}
}

func TestMergeFirecrackerStartKeepsAndClears(t *testing.T) {
	dir := t.TempDir()
	v := &vm.KotoVM{
		Name: "web", SeccompMode: "advanced",
		Firecracker: &fc.StartOptions{
			BootTimer: true, Level: "Debug", LogPath: filepath.Join(dir, "fc.log"),
			MMDSSizeLimit: 1024,
		},
	}
	// No flags: stored options survive untouched.
	_, f, err := parseFirecrackerStart([]string{"web"})
	if err != nil {
		t.Fatal(err)
	}
	merged, mode, _, err := mergeFirecrackerStart(v, f)
	if err != nil || merged == nil || !merged.BootTimer || merged.Level != "Debug" || mode != "advanced" {
		t.Fatalf("keep: merged=%+v mode=%s err=%v", merged, mode, err)
	}
	// Empty/false values clear; --no-seccomp switches the profile off.
	_, f, err = parseFirecrackerStart([]string{
		"web", "--boot-timer=false", "--level=", "--log-path=",
		"--mmds-size-limit=0", "--no-seccomp",
	})
	if err != nil {
		t.Fatal(err)
	}
	merged, mode, filter, err := mergeFirecrackerStart(v, f)
	if err != nil || merged != nil || mode != "off" || filter != "" {
		t.Fatalf("clear: merged=%+v mode=%s filter=%s err=%v", merged, mode, filter, err)
	}
	// --no-seccomp=false turns a stored "off" back to the default filter.
	v.SeccompMode = "off"
	_, f, _ = parseFirecrackerStart([]string{"web", "--no-seccomp=false"})
	if _, mode, _, err = mergeFirecrackerStart(v, f); err != nil || mode != "advanced" {
		t.Fatalf("no-seccomp=false: mode=%s err=%v", mode, err)
	}
	// A custom .bpf filter replaces the named profile; a missing file fails.
	bpf := filepath.Join(dir, "filter.bpf")
	if err := os.WriteFile(bpf, []byte{0x1}, 0o600); err != nil {
		t.Fatal(err)
	}
	_, f, _ = parseFirecrackerStart([]string{"web", "--seccomp-filter", bpf})
	if _, mode, filter, err = mergeFirecrackerStart(v, f); err != nil || mode != "" || filter != bpf {
		t.Fatalf("seccomp-filter: mode=%s filter=%s err=%v", mode, filter, err)
	}
	_, f, _ = parseFirecrackerStart([]string{"web", "--seccomp-filter", filepath.Join(dir, "nope.bpf")})
	if _, _, _, err = mergeFirecrackerStart(v, f); err == nil {
		t.Fatal("missing seccomp filter must fail")
	}
	// Jailer VMs reject host-path flags with a clear message.
	jailed := &vm.KotoVM{Name: "web", Jailer: &jailer.Spec{Enabled: true}}
	_, f, _ = parseFirecrackerStart([]string{"web", "--log-path", filepath.Join(dir, "fc.log")})
	if _, _, _, err = mergeFirecrackerStart(jailed, f); err == nil ||
		!strings.Contains(err.Error(), "jailer") {
		t.Fatalf("jailer guard: %v", err)
	}
}
