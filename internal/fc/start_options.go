package fc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
)

// StartOptions holds the Firecracker 1.19.0 process flags accepted by
// `koto firecracker start VM` (spec §27). They are persisted on the VM record
// so a later `koto start` / restart-policy restart launches Firecracker the
// same way; passing a flag again overrides the stored value, and passing an
// empty value (--log-path=, --boot-timer=false) clears it.
//
// The seccomp flags (--no-seccomp, --seccomp-filter) are deliberately not
// fields here: they map onto the record's existing SeccompMode/SeccompFilter
// so there is one source of truth for the filter. --level is Firecracker's
// *logger* level (Error|Warning|Info|Debug|Trace|Off), not a seccomp level.
type StartOptions struct {
	APISock               string `json:"APISock,omitempty"`               // --api-sock (default: <vm dir>/api.sock)
	BootTimer             bool   `json:"BootTimer,omitempty"`             // --boot-timer
	ConfigFile            string `json:"ConfigFile,omitempty"`            // --config-file (Firecracker configures + starts from it)
	HTTPAPIMaxPayloadSize int64  `json:"HTTPAPIMaxPayloadSize,omitempty"` // --http-api-max-payload-size, bytes
	Level                 string `json:"Level,omitempty"`                 // --level, logger level; requires LogPath
	LogPath               string `json:"LogPath,omitempty"`               // --log-path
	MetricsPath           string `json:"MetricsPath,omitempty"`           // --metrics-path
	MMDSSizeLimit         int64  `json:"MMDSSizeLimit,omitempty"`         // --mmds-size-limit, bytes
	NoAPI                 bool   `json:"NoAPI,omitempty"`                 // --no-api; requires ConfigFile
	EnablePCI             bool   `json:"EnablePCI,omitempty"`             // --enable-pci; required for PCIe hotplug/passthrough
	Metadata              string `json:"Metadata,omitempty"`              // --metadata FILE; MMDS seed JSON file
	ShowLevel             bool   `json:"ShowLevel,omitempty"`             // --show-level
	ShowLogOrigin         bool   `json:"ShowLogOrigin,omitempty"`         // --show-log-origin
}

// LogLevels are the Firecracker logger levels accepted by --level and
// PUT /logger. "Warn" is accepted as an alias and normalised to "Warning".
var LogLevels = []string{"Error", "Warning", "Info", "Debug", "Trace", "Off"}

// NormalizeLogLevel validates a logger level, returning its canonical form.
func NormalizeLogLevel(level string) (string, error) {
	for _, l := range LogLevels {
		if strings.EqualFold(level, l) {
			return l, nil
		}
	}
	if strings.EqualFold(level, "Warn") {
		return "Warning", nil
	}
	return "", errs.Fail(errs.ExitUsage,
		"invalid --level %q (want one of %s)", level, strings.Join(LogLevels, ", "))
}

// IsZero reports whether no start option is set.
func (o *StartOptions) IsZero() bool {
	return o == nil || *o == StartOptions{}
}

// Validate checks the options and their interactions. It stats the paths
// Firecracker will open, so a bad path fails before the process is spawned
// instead of as an opaque Firecracker exit.
func (o *StartOptions) Validate() error {
	if o == nil {
		return nil
	}
	if o.HTTPAPIMaxPayloadSize < 0 {
		return errs.Fail(errs.ExitUsage, "invalid --http-api-max-payload-size %d (want a positive byte count)", o.HTTPAPIMaxPayloadSize)
	}
	if o.MMDSSizeLimit < 0 {
		return errs.Fail(errs.ExitUsage, "invalid --mmds-size-limit %d (want a positive byte count)", o.MMDSSizeLimit)
	}
	if o.Level != "" {
		if _, err := NormalizeLogLevel(o.Level); err != nil {
			return err
		}
		if o.LogPath == "" {
			return errs.Fail(errs.ExitUsage, "--level requires --log-path (Firecracker only configures its logger from the CLI when --log-path is given)")
		}
	}
	if o.NoAPI && o.ConfigFile == "" {
		return errs.Fail(errs.ExitUsage, "--no-api requires --config-file (without the API there is no other way to configure and start the VM)")
	}
	if o.NoAPI && o.APISock != "" {
		return errs.Fail(errs.ExitUsage, "--api-sock cannot be combined with --no-api")
	}
	if o.APISock != "" {
		if !filepath.IsAbs(o.APISock) {
			return errs.Fail(errs.ExitUsage, "invalid --api-sock %q (want an absolute path; the detached supervisor's working directory is not the caller's)", o.APISock)
		}
		// sockaddr_un.sun_path is 108 bytes including the NUL terminator.
		if len(o.APISock) > 107 {
			return errs.Fail(errs.ExitUsage, "invalid --api-sock %q (path is %d bytes; Unix socket paths are limited to 107)", o.APISock, len(o.APISock))
		}
		if err := checkParentDir("--api-sock", o.APISock); err != nil {
			return err
		}
		if st, err := os.Stat(o.APISock); err == nil && st.Mode()&os.ModeSocket == 0 {
			return errs.Fail(errs.ExitUsage, "--api-sock %s already exists and is not a socket; refusing to replace it", o.APISock)
		}
	}
	if o.ConfigFile != "" {
		data, err := os.ReadFile(o.ConfigFile)
		if err != nil {
			return errs.Fail(errs.ExitUsage, "cannot read --config-file %s: %v", o.ConfigFile, err)
		}
		var doc map[string]any
		if err := json.Unmarshal(data, &doc); err != nil {
			return errs.Fail(errs.ExitUsage, "invalid --config-file %s: not a Firecracker JSON config object: %v", o.ConfigFile, err)
		}
		if len(doc) == 0 {
			return errs.Fail(errs.ExitUsage, "invalid --config-file %s: empty config object (Firecracker needs at least boot-source and drives)", o.ConfigFile)
		}
	}
	if o.Metadata != "" {
		data, err := os.ReadFile(o.Metadata)
		if err != nil {
			return errs.Fail(errs.ExitUsage, "cannot read --metadata %s: %v", o.Metadata, err)
		}
		var doc map[string]any
		if err := json.Unmarshal(data, &doc); err != nil {
			return errs.Fail(errs.ExitUsage, "invalid --metadata %s: not a JSON object: %v", o.Metadata, err)
		}
	}
	for _, p := range []struct{ flag, path string }{
		{"--log-path", o.LogPath},
		{"--metrics-path", o.MetricsPath},
	} {
		if p.path == "" {
			continue
		}
		if st, err := os.Stat(p.path); err == nil && st.IsDir() {
			return errs.Fail(errs.ExitUsage, "%s %s is a directory", p.flag, p.path)
		}
		if err := checkParentDir(p.flag, p.path); err != nil {
			return err
		}
	}
	if o.LogPath != "" && o.LogPath == o.MetricsPath {
		return errs.Fail(errs.ExitUsage, "--log-path and --metrics-path must be different files")
	}
	return nil
}

func checkParentDir(flag, path string) error {
	dir := filepath.Dir(path)
	st, err := os.Stat(dir)
	if err != nil {
		return errs.Fail(errs.ExitUsage, "%s %s: parent directory %s does not exist", flag, path, dir)
	}
	if !st.IsDir() {
		return errs.Fail(errs.ExitUsage, "%s %s: parent %s is not a directory", flag, path, dir)
	}
	return nil
}

// Args builds the Firecracker argv (without the binary name). defaultAPISock
// is Koto's per-VM socket; seccompArgs come from the security package
// (--no-seccomp / --seccomp-filter) and are appended last. With NoAPI no
// --api-sock is passed. The caller must have run Validate first.
func (o *StartOptions) Args(defaultAPISock string, seccompArgs []string) []string {
	var args []string
	if o == nil || !o.NoAPI {
		sock := defaultAPISock
		if o != nil && o.APISock != "" {
			sock = o.APISock
		}
		args = append(args, "--api-sock", sock)
	}
	return append(args, o.ArgsExtra(seccompArgs)...)
}

// ArgsExtra is Args without --api-sock, for the jailer path where the jailer
// wrapper already passes the in-chroot socket path.
func (o *StartOptions) ArgsExtra(seccompArgs []string) []string {
	var args []string
	if o != nil {
		if o.BootTimer {
			args = append(args, "--boot-timer")
		}
		if o.ConfigFile != "" {
			args = append(args, "--config-file", o.ConfigFile)
		}
		if o.HTTPAPIMaxPayloadSize > 0 {
			args = append(args, "--http-api-max-payload-size", strconv.FormatInt(o.HTTPAPIMaxPayloadSize, 10))
		}
		if o.LogPath != "" {
			args = append(args, "--log-path", o.LogPath)
		}
		if o.Level != "" {
			level, _ := NormalizeLogLevel(o.Level)
			args = append(args, "--level", level)
		}
		if o.MetricsPath != "" {
			args = append(args, "--metrics-path", o.MetricsPath)
		}
		if o.MMDSSizeLimit > 0 {
			args = append(args, "--mmds-size-limit", strconv.FormatInt(o.MMDSSizeLimit, 10))
		}
		if o.NoAPI {
			args = append(args, "--no-api")
		}
		if o.EnablePCI {
			args = append(args, "--enable-pci")
		}
		if o.Metadata != "" {
			args = append(args, "--metadata", o.Metadata)
		}
		if o.ShowLevel {
			args = append(args, "--show-level")
		}
		if o.ShowLogOrigin {
			args = append(args, "--show-log-origin")
		}
	}
	return append(args, seccompArgs...)
}
