package fc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStartOptionsArgsAllFlags(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "fc.json")
	if err := os.WriteFile(cfg, []byte(`{"boot-source":{"kernel_image_path":"/vmlinux"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := &StartOptions{
		APISock:               filepath.Join(dir, "custom.sock"),
		BootTimer:             true,
		ConfigFile:            cfg,
		HTTPAPIMaxPayloadSize: 1 << 20,
		Level:                 "debug", // normalised in Args
		LogPath:               filepath.Join(dir, "fc.log"),
		MetricsPath:           filepath.Join(dir, "metrics.json"),
		MMDSSizeLimit:         512 << 10,
	}
	if err := opts.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	got := strings.Join(opts.Args("/vm/api.sock", []string{"--no-seccomp"}), " ")
	want := "--api-sock " + opts.APISock +
		" --boot-timer --config-file " + cfg +
		" --http-api-max-payload-size 1048576" +
		" --log-path " + opts.LogPath + " --level Debug" +
		" --metrics-path " + opts.MetricsPath +
		" --mmds-size-limit 524288 --no-seccomp"
	if got != want {
		t.Fatalf("Args:\n got %s\nwant %s", got, want)
	}

	// NoAPI drops --api-sock entirely.
	noAPI := &StartOptions{ConfigFile: cfg, NoAPI: true}
	if err := noAPI.Validate(); err != nil {
		t.Fatalf("Validate no-api: %v", err)
	}
	got = strings.Join(noAPI.Args("/vm/api.sock", nil), " ")
	if got != "--config-file "+cfg+" --no-api" {
		t.Fatalf("no-api Args: %s", got)
	}

	// Zero options are exactly the historical invocation.
	var none *StartOptions
	if got := strings.Join(none.Args("/vm/api.sock", nil), " "); got != "--api-sock /vm/api.sock" {
		t.Fatalf("nil Args: %s", got)
	}
	if !none.IsZero() || !(&StartOptions{}).IsZero() {
		t.Fatal("IsZero")
	}
}

func TestStartOptionsValidateRejects(t *testing.T) {
	dir := t.TempDir()
	regular := filepath.Join(dir, "regular")
	if err := os.WriteFile(regular, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	badJSON := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badJSON, []byte("{nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		opts StartOptions
		want string
	}{
		{"level without log-path", StartOptions{Level: "Debug"}, "--level requires --log-path"},
		{"bad level", StartOptions{Level: "Chatty", LogPath: filepath.Join(dir, "l")}, "invalid --level"},
		{"no-api without config", StartOptions{NoAPI: true}, "--no-api requires --config-file"},
		{"api-sock with no-api", StartOptions{NoAPI: true, ConfigFile: regular, APISock: filepath.Join(dir, "s")}, "cannot be combined"},
		{"relative api-sock", StartOptions{APISock: "rel.sock"}, "absolute path"},
		{"api-sock over regular file", StartOptions{APISock: regular}, "not a socket"},
		{"api-sock missing parent", StartOptions{APISock: filepath.Join(dir, "nope", "s.sock")}, "does not exist"},
		{"config missing", StartOptions{ConfigFile: filepath.Join(dir, "nope.json")}, "cannot read --config-file"},
		{"config bad json", StartOptions{ConfigFile: badJSON}, "not a Firecracker JSON config"},
		{"negative payload", StartOptions{HTTPAPIMaxPayloadSize: -1}, "--http-api-max-payload-size"},
		{"negative mmds", StartOptions{MMDSSizeLimit: -1}, "--mmds-size-limit"},
		{"log is dir", StartOptions{LogPath: dir}, "is a directory"},
		{"log equals metrics", StartOptions{LogPath: regular, MetricsPath: regular}, "must be different"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.opts.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate = %v, want error containing %q", err, tc.want)
			}
		})
	}
}

func TestNormalizeLogLevel(t *testing.T) {
	for in, want := range map[string]string{
		"Error": "Error", "warn": "Warning", "WARNING": "Warning",
		"info": "Info", "Debug": "Debug", "trace": "Trace", "Off": "Off",
	} {
		got, err := NormalizeLogLevel(in)
		if err != nil || got != want {
			t.Fatalf("NormalizeLogLevel(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := NormalizeLogLevel("2"); err == nil {
		t.Fatal("numeric level must be rejected: --level is the logger level, not seccomp")
	}
}
