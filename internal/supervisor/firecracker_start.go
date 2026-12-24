package supervisor

import (
	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/security"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
)

// UsageFirecrackerStart is the help text for `koto firecracker start`
// (spec §27), kept in internal/cli/help_text.go with all other usage text.
const UsageFirecrackerStart = cli.UsageFirecrackerStart

// CmdFirecrackerStart implements `koto firecracker start VM [flags]`.
func CmdFirecrackerStart(rest []string) error {
	name, flags, err := parseFirecrackerStart(rest)
	if err != nil {
		return err
	}
	v, err := vm.Load(name)
	if err != nil {
		return err
	}
	if v.State == "running" || v.State == "paused" {
		return errs.Fail(errs.ExitFailed, "vm %s is already running", name)
	}
	if v.State == "starting" {
		return errs.Fail(errs.ExitFailed, "vm %s is already starting (koto ps; koto logs %s)", name, name)
	}
	merged, mode, filter, err := mergeFirecrackerStart(v, flags)
	if err != nil {
		return err
	}
	v.Firecracker = merged
	v.SeccompMode = mode
	v.SeccompFilter = filter
	if err := vm.Save(v); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	return CmdStart([]string{name})
}

// startFlags is one parsed `firecracker start` invocation. The seen set
// distinguishes "flag absent" (keep the stored value) from "flag given an
// empty/false value" (clear the stored value).
type startFlags struct {
	opts          fc.StartOptions
	noSeccomp     bool
	seccompFilter string
	seen          map[string]bool
}

func parseFirecrackerStart(rest []string) (string, startFlags, error) {
	var f startFlags
	var payloadSize, mmdsLimit string
	fs := cli.NewFlags()
	fs.Str("api-sock", &f.opts.APISock)
	fs.Bool("boot-timer", &f.opts.BootTimer)
	fs.Str("config-file", &f.opts.ConfigFile)
	fs.Str("http-api-max-payload-size", &payloadSize)
	fs.Str("level", &f.opts.Level)
	fs.Str("log-path", &f.opts.LogPath)
	fs.Str("metrics-path", &f.opts.MetricsPath)
	fs.Str("mmds-size-limit", &mmdsLimit)
	fs.Bool("no-api", &f.opts.NoAPI)
	fs.Bool("enable-pci", &f.opts.EnablePCI)
	fs.Str("metadata", &f.opts.Metadata)
	fs.Bool("no-seccomp", &f.noSeccomp)
	fs.Str("seccomp-filter", &f.seccompFilter)
	args, err := fs.Parse(rest, UsageFirecrackerStart)
	if err != nil {
		return "", f, err
	}
	if len(args) != 1 {
		return "", f, errs.Fail(errs.ExitUsage, "%s", UsageFirecrackerStart)
	}
	f.seen = map[string]bool{}
	for _, name := range []string{
		"api-sock", "boot-timer", "config-file", "http-api-max-payload-size",
		"level", "log-path", "metrics-path", "mmds-size-limit", "no-api",
		"enable-pci", "metadata", "no-seccomp", "seccomp-filter",
	} {
		f.seen[name] = fs.Seen(name)
	}
	if f.seen["http-api-max-payload-size"] {
		n, err := parseByteCount("--http-api-max-payload-size", payloadSize)
		if err != nil {
			return "", f, err
		}
		f.opts.HTTPAPIMaxPayloadSize = n
	}
	if f.seen["mmds-size-limit"] {
		n, err := parseByteCount("--mmds-size-limit", mmdsLimit)
		if err != nil {
			return "", f, err
		}
		f.opts.MMDSSizeLimit = n
	}
	if f.opts.Level != "" {
		level, err := fc.NormalizeLogLevel(f.opts.Level)
		if err != nil {
			return "", f, err
		}
		f.opts.Level = level
	}
	if f.noSeccomp && f.seccompFilter != "" {
		return "", f, errs.Fail(errs.ExitUsage, "--no-seccomp cannot be combined with --seccomp-filter")
	}
	return args[0], f, nil
}

// parseByteCount accepts a plain byte count or size syntax (512k, 1M).
// "0" and "" clear a stored value.
func parseByteCount(flag, s string) (int64, error) {
	if s == "" || s == "0" {
		return 0, nil
	}
	n, err := util.ParseSize(s)
	if err != nil || n < 1 {
		return 0, errs.Fail(errs.ExitUsage, "invalid %s %q (want a positive byte count, e.g. 65536 or 1M)", flag, s)
	}
	return n, nil
}

// mergeFirecrackerStart applies the flags that were given over the VM's
// stored options and seccomp setting, then validates the result. The two
// string results are the new SeccompMode and SeccompFilter.
func mergeFirecrackerStart(v *vm.KotoVM, f startFlags) (*fc.StartOptions, string, string, error) {
	merged := fc.StartOptions{}
	if v.Firecracker != nil {
		merged = *v.Firecracker
	}
	if f.seen["api-sock"] {
		merged.APISock = f.opts.APISock
	}
	if f.seen["boot-timer"] {
		merged.BootTimer = f.opts.BootTimer
	}
	if f.seen["config-file"] {
		merged.ConfigFile = f.opts.ConfigFile
	}
	if f.seen["http-api-max-payload-size"] {
		merged.HTTPAPIMaxPayloadSize = f.opts.HTTPAPIMaxPayloadSize
	}
	if f.seen["level"] {
		merged.Level = f.opts.Level
	}
	if f.seen["log-path"] {
		merged.LogPath = f.opts.LogPath
	}
	if f.seen["metrics-path"] {
		merged.MetricsPath = f.opts.MetricsPath
	}
	if f.seen["mmds-size-limit"] {
		merged.MMDSSizeLimit = f.opts.MMDSSizeLimit
	}
	if f.seen["no-api"] {
		merged.NoAPI = f.opts.NoAPI
	}
	if f.seen["enable-pci"] {
		merged.EnablePCI = f.opts.EnablePCI
	}
	if f.seen["metadata"] {
		merged.Metadata = f.opts.Metadata
	}
	if err := merged.Validate(); err != nil {
		return nil, "", "", err
	}
	if v.Jailer != nil && v.Jailer.Enabled {
		if merged.APISock != "" || merged.ConfigFile != "" || merged.LogPath != "" ||
			merged.MetricsPath != "" || merged.NoAPI || merged.Metadata != "" {
			return nil, "", "", errs.Fail(errs.ExitUsage,
				"vm %s uses the jailer: --api-sock/--config-file/--log-path/--metrics-path/--no-api/--metadata name host paths Firecracker cannot see inside its chroot; disable the jailer or drop those flags", v.Name)
		}
	}

	mode, filter := v.SeccompMode, v.SeccompFilter
	if f.seen["seccomp-filter"] {
		filter = f.seccompFilter
		if filter != "" {
			if err := security.ValidateFilterFile(filter); err != nil {
				return nil, "", "", err
			}
			mode = "" // the custom filter replaces the named profile
		}
	}
	if f.seen["no-seccomp"] {
		if f.noSeccomp {
			mode, filter = "off", ""
		} else if mode == "off" {
			mode = "advanced"
		}
	}
	var opts *fc.StartOptions
	if !merged.IsZero() {
		opts = &merged
	}
	return opts, mode, filter, nil
}
