package misc

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/host"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// Host install/uninstall/upgrade (v1 beta).
//
// What is built: installing the running (or a given) koto binary, plus a
// sibling koto-init when present, into a prefix directory; creating the
// state directories; and reporting host dependency status via the same
// checks as `koto doctor`. Uninstall removes the binaries and preserves
// state unless --purge is given. Upgrade installs a newer local binary
// given with --from after a version check.
//
// What is deliberately not built: downloading Firecracker, a guest kernel,
// or a newer koto release. There is no signed release channel configured
// in the beta, so `koto upgrade` without --from exits 2 with that reason
// instead of fetching anything. Firecracker/kernel setup stays manual
// (docs/INSTALL.md); doctor reports what is missing.

const defaultPrefix = "/usr/local/bin"

// installOptions is the testable core of install/upgrade. Tests always
// point prefix, source and stateHome at temp dirs.
type installOptions struct {
	prefix     string // directory the binaries go into
	source     string // koto binary to install
	initSource string // koto-init binary; "" = sibling of source if present
	initGiven  bool   // initSource was explicit: missing file is an error
	stateHome  string
	skipDoctor bool
	doctor     func() error // nil = host.DoctorCmd
}

func (o *installOptions) runDoctor() error {
	if o.skipDoctor {
		return nil
	}
	if o.doctor != nil {
		return o.doctor()
	}
	return host.DoctorCmd(nil)
}

// validatePrefix rejects prefixes that would make install/uninstall
// dangerous or surprising: relative paths, the filesystem root, and
// top-level system directories.
func validatePrefix(prefix string) (string, error) {
	if prefix == "" {
		return "", errs.Fail(errs.ExitUsage, "--prefix must not be empty")
	}
	if !filepath.IsAbs(prefix) {
		return "", errs.Fail(errs.ExitUsage, "--prefix %q must be an absolute path", prefix)
	}
	clean := filepath.Clean(prefix)
	if clean == "/" || filepath.Dir(clean) == "/" {
		return "", errs.Fail(errs.ExitUsage, "refusing --prefix %q: too broad, use a bin directory such as /usr/local/bin", prefix)
	}
	return clean, nil
}

// copyBinaryAtomically copies src to dst (mode 0755) via a temp file in
// the same directory, so a failed copy never leaves a truncated binary.
// It reports whether dst already held identical content.
func copyBinaryAtomically(src, dst string) (already bool, err error) {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return false, errs.Fail(errs.ExitFailed, "cannot stat %s: %v", src, err)
	}
	if !srcInfo.Mode().IsRegular() {
		return false, errs.Fail(errs.ExitUsage, "%s is not a regular file", src)
	}
	if abs, aerr := filepath.Abs(src); aerr == nil && abs == dst {
		return true, nil
	}
	if util.FileExists(dst) {
		srcSum, serr := util.SHA256File(src)
		dstSum, derr := util.SHA256File(dst)
		if serr == nil && derr == nil && srcSum == dstSum {
			return true, nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return false, errs.Fail(errs.ExitFailed, "cannot create %s: %v (try sudo)", filepath.Dir(dst), err)
	}
	in, err := os.Open(src)
	if err != nil {
		return false, errs.Fail(errs.ExitFailed, "cannot open %s: %v", src, err)
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".koto-install-*")
	if err != nil {
		return false, errs.Fail(errs.ExitFailed, "cannot write in %s: %v (try sudo)", filepath.Dir(dst), err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return false, errs.Fail(errs.ExitFailed, "copy %s: %v", src, err)
	}
	if err := tmp.Chmod(0o755); err != nil {
		tmp.Close()
		return false, errs.Fail(errs.ExitFailed, "chmod %s: %v", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return false, errs.Fail(errs.ExitFailed, "sync %s: %v", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return false, errs.Fail(errs.ExitFailed, "close %s: %v", tmpName, err)
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return false, errs.Fail(errs.ExitFailed, "install %s: %v (try sudo)", dst, err)
	}
	return false, nil
}

// doInstall installs the binaries and state dirs, then runs doctor.
// Doctor failure does not roll the install back; it is returned so the
// exit code says the host is not ready yet.
func doInstall(o installOptions) error {
	prefix, err := validatePrefix(o.prefix)
	if err != nil {
		return err
	}
	if o.source == "" {
		return errs.Fail(errs.ExitFailed, "cannot locate the running koto binary; pass --from PATH")
	}
	initSource := o.initSource
	if initSource == "" && !o.initGiven {
		sibling := filepath.Join(filepath.Dir(o.source), "koto-init")
		if util.FileExists(sibling) {
			initSource = sibling
		}
	}
	if o.initGiven && !util.FileExists(initSource) {
		return errs.NotFound("koto-init binary", initSource)
	}
	already, err := copyBinaryAtomically(o.source, filepath.Join(prefix, "koto"))
	if err != nil {
		return err
	}
	if already {
		util.Outf("%s (already installed)", filepath.Join(prefix, "koto"))
	} else {
		util.Outf("installed %s", filepath.Join(prefix, "koto"))
	}
	if initSource != "" {
		alreadyInit, err := copyBinaryAtomically(initSource, filepath.Join(prefix, "koto-init"))
		if err != nil {
			return err
		}
		if alreadyInit {
			util.Outf("%s (already installed)", filepath.Join(prefix, "koto-init"))
		} else {
			util.Outf("installed %s", filepath.Join(prefix, "koto-init"))
		}
	} else {
		util.Outf("no koto-init next to %s; the koto binary also acts as guest /koto-init", o.source)
	}
	// State dirs: EnsureHome honours KOTO_HOME. When a caller pins a
	// different state home (tests), create the same layout there.
	if o.stateHome != "" && o.stateHome != state.Home() {
		for _, d := range []string{"images", "vms", "volumes", "networks", "network-groups", "kernels", "profiles", "tmp"} {
			if err := os.MkdirAll(filepath.Join(o.stateHome, d), 0o700); err != nil {
				return errs.Fail(errs.ExitFailed, "cannot create state dir: %v", err)
			}
		}
	} else if err := state.EnsureHome(); err != nil {
		return err
	}
	util.Outf("state %s", stateHomeOf(o))
	if err := o.runDoctor(); err != nil {
		return errs.Fail(errs.ExitHost, "koto is installed in %s but host checks failed; fix the FAIL lines above (see docs/INSTALL.md), then run koto doctor", prefix)
	}
	return nil
}

func stateHomeOf(o installOptions) string {
	if o.stateHome != "" {
		return o.stateHome
	}
	return state.Home()
}

// InstallCmd implements koto install [--prefix DIR] [--from PATH]
// [--init-from PATH] [--skip-doctor].
func InstallCmd(rest []string) error {
	o := installOptions{prefix: defaultPrefix, source: util.SelfPath()}
	fs := cli.NewFlags()
	fs.Str("prefix", &o.prefix)
	fs.Str("from", &o.source)
	fs.Str("init-from", &o.initSource)
	fs.Bool("skip-doctor", &o.skipDoctor)
	args, err := fs.Parse(rest, cli.UsageByCmd["install"])
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageInstall)
	}
	o.initGiven = o.initSource != ""
	return doInstall(o)
}

// runningVMs lists VMs recorded as running/paused under stateHome.
func runningVMs(stateHome string) []string {
	var out []string
	entries, _ := os.ReadDir(filepath.Join(stateHome, "vms"))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		var rec struct {
			State string `json:"State"`
		}
		if util.ReadJSON(filepath.Join(stateHome, "vms", e.Name(), "vm.json"), &rec) == nil &&
			(rec.State == "running" || rec.State == "paused") {
			out = append(out, e.Name())
		}
	}
	return out
}

// validatePurgeTarget refuses to recursively delete anything that is not
// plausibly a koto state directory.
func validatePurgeTarget(stateHome, prefix string) error {
	if !filepath.IsAbs(stateHome) {
		return errs.Fail(errs.ExitUsage, "refusing to purge relative state path %q", stateHome)
	}
	clean := filepath.Clean(stateHome)
	parts := strings.Split(strings.Trim(clean, "/"), "/")
	if clean == "/" || len(parts) < 2 {
		return errs.Fail(errs.ExitUsage, "refusing to purge %q: too broad to be a koto state directory", stateHome)
	}
	if home, err := os.UserHomeDir(); err == nil && clean == filepath.Clean(home) {
		return errs.Fail(errs.ExitUsage, "refusing to purge %q: that is your home directory, not koto state", stateHome)
	}
	if clean == prefix || strings.HasPrefix(prefix, clean+"/") {
		return errs.Fail(errs.ExitUsage, "refusing to purge %q: it contains the install prefix %s", stateHome, prefix)
	}
	return nil
}

type uninstallOptions struct {
	prefix    string
	stateHome string
	purge     bool
	force     bool
}

func doUninstall(o uninstallOptions) error {
	prefix, err := validatePrefix(o.prefix)
	if err != nil {
		return err
	}
	stateHome := o.stateHome
	if stateHome == "" {
		stateHome = state.Home()
	}
	if running := runningVMs(stateHome); len(running) > 0 && !o.force {
		return errs.Fail(errs.ExitFailed, "VMs still running (%s); stop them first or pass --force", strings.Join(running, ", "))
	}
	if o.purge {
		if err := validatePurgeTarget(stateHome, prefix); err != nil {
			return err
		}
	}
	removed := 0
	for _, name := range []string{"koto", "koto-init"} {
		path := filepath.Join(prefix, name)
		if !util.FileExists(path) {
			continue
		}
		if err := os.Remove(path); err != nil {
			return errs.Fail(errs.ExitFailed, "remove %s: %v (try sudo)", path, err)
		}
		util.Outf("removed %s", path)
		removed++
	}
	if removed == 0 && !o.purge {
		return errs.NotFound("installed koto binary in", prefix)
	}
	if removed == 0 {
		util.Outf("no koto binary in %s; purging state only", prefix)
	}
	if o.purge {
		if err := os.RemoveAll(stateHome); err != nil {
			return errs.Fail(errs.ExitFailed, "purge state %s: %v", stateHome, err)
		}
		util.Outf("purged state %s", stateHome)
	} else {
		util.Outf("state preserved at %s (pass --purge to delete it)", stateHome)
	}
	return nil
}

// UninstallCmd implements koto uninstall [--prefix DIR] [--purge] [--force].
func UninstallCmd(rest []string) error {
	o := uninstallOptions{prefix: defaultPrefix}
	fs := cli.NewFlags()
	fs.Str("prefix", &o.prefix)
	fs.Bool("purge", &o.purge)
	fs.Bool("f,force", &o.force)
	args, err := fs.Parse(rest, cli.UsageByCmd["uninstall"])
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageUninstall)
	}
	return doUninstall(o)
}

// binaryVersion runs `path version --json` and returns the Koto version.
func binaryVersion(path string) (string, error) {
	cmd := exec.Command(path, "version", "--json")
	done := make(chan error, 1)
	var out []byte
	go func() {
		var err error
		out, err = cmd.Output()
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			return "", errs.Fail(errs.ExitFailed, "%s version --json failed: %v (not a koto binary?)", path, err)
		}
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		return "", errs.Fail(errs.ExitFailed, "%s version --json timed out (not a koto binary?)", path)
	}
	var v map[string]string
	if err := json.Unmarshal(out, &v); err != nil || v["Koto"] == "" {
		return "", errs.Fail(errs.ExitFailed, "%s version --json did not report a Koto version (not a koto binary?)", path)
	}
	return v["Koto"], nil
}

// compareVersions compares dotted numeric versions ("v1.2.3" == "1.2.3").
// ok=false when either side is not dotted-numeric (e.g. a dev build).
func compareVersions(a, b string) (cmp int, ok bool) {
	parse := func(s string) ([]int, bool) {
		s = strings.TrimPrefix(strings.TrimSpace(s), "v")
		if i := strings.Index(s, "+"); i >= 0 {
			s = s[:i]
		}
		// Prerelease (1.0.0-beta) sorts before release (1.0.0): encode as
		// a trailing -1 part so beta -> GA is an upgrade, not "same".
		pre := false
		if i := strings.Index(s, "-"); i >= 0 {
			pre = true
			s = s[:i]
		}
		if s == "" {
			return nil, false
		}
		var parts []int
		for _, p := range strings.Split(s, ".") {
			n, err := strconv.Atoi(p)
			if err != nil || n < 0 {
				return nil, false
			}
			parts = append(parts, n)
		}
		if pre {
			parts = append(parts, -1)
		}
		return parts, true
	}
	pa, oka := parse(a)
	pb, okb := parse(b)
	if !oka || !okb {
		return 0, false
	}
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			if x < y {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

type upgradeOptions struct {
	installOptions
	check bool
	force bool
	// versionOf is injectable for tests; nil = binaryVersion.
	versionOf func(path string) (string, error)
}

func doUpgrade(o upgradeOptions) error {
	prefix, err := validatePrefix(o.prefix)
	if err != nil {
		return err
	}
	versionOf := o.versionOf
	if versionOf == nil {
		versionOf = binaryVersion
	}
	installed := filepath.Join(prefix, "koto")
	installedVersion := ""
	if util.FileExists(installed) {
		if v, verr := versionOf(installed); verr == nil {
			installedVersion = v
		}
	}
	if o.check {
		util.Outf("running koto %s", host.KotoVersion)
		if installedVersion != "" {
			util.Outf("installed %s (%s)", installed, installedVersion)
		} else {
			util.Outf("no koto binary found in %s", prefix)
		}
		util.Outf("remote upgrade check is not built in this beta (no signed release channel); upgrade from a local binary with: koto upgrade --from PATH")
		return nil
	}
	if o.source == "" {
		return errs.NotBuilt("koto upgrade (remote)",
			"No signed release channel is configured in this beta, so koto will not download binaries. Download a release tarball (docs/INSTALL.md), then run: koto upgrade --from ./koto")
	}
	if !util.FileExists(o.source) {
		return errs.NotFound("upgrade binary", o.source)
	}
	newVersion, err := versionOf(o.source)
	if err != nil {
		return err
	}
	current := installedVersion
	if current == "" {
		current = host.KotoVersion
	}
	if cmp, ok := compareVersions(newVersion, current); ok {
		if cmp < 0 && !o.force {
			return errs.Fail(errs.ExitFailed, "%s is version %s, older than current %s; pass --force to downgrade", o.source, newVersion, current)
		}
		if cmp == 0 && !o.force {
			util.Outf("already at version %s (%s); pass --force to reinstall", current, installed)
			return nil
		}
	} else if !o.force {
		return errs.Fail(errs.ExitFailed, "cannot compare versions %q (new) and %q (current); pass --force to install anyway", newVersion, current)
	}
	util.Outf("upgrading %s: %s -> %s", installed, current, newVersion)
	o.installOptions.prefix = prefix
	return doInstall(o.installOptions)
}

// UpgradeCmd implements koto upgrade [--check] [--from PATH]
// [--prefix DIR] [--force] [--skip-doctor].
func UpgradeCmd(rest []string) error {
	o := upgradeOptions{}
	o.prefix = defaultPrefix
	fs := cli.NewFlags()
	fs.Str("prefix", &o.prefix)
	fs.Str("from", &o.source)
	fs.Str("init-from", &o.initSource)
	fs.Bool("check", &o.check)
	fs.Bool("f,force", &o.force)
	fs.Bool("skip-doctor", &o.skipDoctor)
	args, err := fs.Parse(rest, cli.UsageByCmd["upgrade"])
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageUpgrade)
	}
	o.initGiven = o.initSource != ""
	return doUpgrade(o)
}
