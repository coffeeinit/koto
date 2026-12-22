package security

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/errs"
)

// SeccompilerAvailability is the doctor-style probe result for the
// Firecracker seccompiler-bin tool, which compiles JSON seccomp
// filters into the binary BPF Firecracker loads with --seccomp-filter.
type SeccompilerAvailability struct {
	Path    string // resolved binary path, "" when not on PATH
	Version string // first line of --help/--version output, best effort
	Usable  bool
	Reason  string // why it is unavailable; "" when Usable
}

// seccompilerLookPath and seccompilerRun are seams for tests.
var seccompilerLookPath = exec.LookPath
var seccompilerRun = func(path string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, args...).CombinedOutput()
	if ctx.Err() != nil {
		return string(out), fmt.Errorf("timed out after 30s")
	}
	return string(out), err
}

// ProbeSeccompiler reports whether seccompiler-bin (the name in
// Firecracker release archives) or seccompiler is on PATH and
// executable. It never fails: absence is a Reason, so doctor and
// `koto security check` can show it without aborting.
func ProbeSeccompiler() SeccompilerAvailability {
	for _, name := range []string{"seccompiler-bin", "seccompiler"} {
		path, err := seccompilerLookPath(name)
		if err != nil {
			if path != "" {
				return SeccompilerAvailability{Path: path, Reason: fmt.Sprintf("%s at %s is not executable", name, path)}
			}
			continue
		}
		a := SeccompilerAvailability{Path: path, Usable: true}
		if out, verr := seccompilerRun(path, "--version"); verr == nil {
			a.Version = strings.TrimSpace(strings.Split(out, "\n")[0])
		}
		return a
	}
	return SeccompilerAvailability{Reason: "seccompiler-bin not found on PATH"}
}

// seccompilerTargetArch maps the host arch to seccompiler-bin's
// --target-arch spelling (x86_64 | aarch64).
func seccompilerTargetArch(goarch string) (string, error) {
	switch goarch {
	case "amd64":
		return "x86_64", nil
	case "arm64":
		return "aarch64", nil
	default:
		return "", errs.Fail(errs.ExitHost, "seccompiler-bin has no target for arch %q (supported: x86_64, aarch64)", goarch)
	}
}

// CompileSeccompJSON compiles a JSON seccomp filter to binary BPF with
// seccompiler-bin. When the binary is absent the error is actionable:
// what to install, where it comes from, and the ways to run without it.
func CompileSeccompJSON(jsonPath, outPath string) error {
	a := ProbeSeccompiler()
	if !a.Usable {
		return errs.Fail(errs.ExitHost,
			"cannot compile seccomp JSON filter %s: %s. Install seccompiler-bin from the Firecracker release archive matching your firecracker version and put it on PATH, or pass a pre-compiled .bpf filter, or use --seccomp advanced|off (koto security check shows this probe)",
			jsonPath, a.Reason)
	}
	arch, err := seccompilerTargetArch(runtime.GOARCH)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o700); err != nil {
		return errs.Fail(errs.ExitHost, "create seccomp output dir: %v", err)
	}
	out, err := seccompilerRun(a.Path,
		"--target-arch", arch,
		"--input-file", jsonPath,
		"--output-file", outPath)
	if err != nil {
		return errs.Fail(errs.ExitHost, "seccompiler-bin failed compiling %s: %v\n%s",
			jsonPath, err, strings.TrimSpace(out))
	}
	st, err := os.Stat(outPath)
	if err != nil || st.Size() == 0 {
		return errs.Fail(errs.ExitHost, "seccompiler-bin produced no BPF output at %s for %s", outPath, jsonPath)
	}
	return nil
}

// compileJSONFilter compiles jsonPath into vmDir/seccomp.bpf, reusing a
// cached BPF that is newer than the JSON, and returns the BPF path.
func compileJSONFilter(vmDir, jsonPath string) (string, error) {
	bpf := filepath.Join(vmDir, "seccomp.bpf")
	if jst, err := os.Stat(jsonPath); err == nil {
		if bst, err := os.Stat(bpf); err == nil && bst.Size() > 0 && !bst.ModTime().Before(jst.ModTime()) {
			return bpf, nil
		}
	}
	if err := CompileSeccompJSON(jsonPath, bpf); err != nil {
		return "", err
	}
	return bpf, nil
}
