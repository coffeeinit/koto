package supervisor

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/coffeeinit/koto/internal/jailer"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
)

// restartDecision applies the VM restart policy to one finished run.
// Boot failures count as failures (code != 0): a VM that cannot boot
// under restart=always/on-failure retries with backoff instead of the
// supervisor exiting and the policy silently not applying.
func restartDecision(policy string, code int, stopRequested bool) bool {
	if stopRequested {
		return false
	}
	switch policy {
	case "always":
		return true
	case "on-failure":
		return code != 0
	}
	return false
}

// restartBackoff returns the delay before restart attempt n (1-based
// consecutive failures): 1s, 2s, 4s, ... capped at 30s. A run that
// stayed up at least a minute resets the consecutive count, so a VM
// that crashes once a day restarts promptly while a crash-looping VM
// backs off instead of spinning Firecracker as fast as it can die.
func restartBackoff(consecutive int) time.Duration {
	if consecutive < 1 {
		consecutive = 1
	}
	d := time.Second << min(consecutive-1, 5)
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	return d
}

// resolveExitCode picks the VM exit code for one run. The guest
// workload marker wins; otherwise the Firecracker process status
// decides: a clean Firecracker exit (guest poweroff) is 0, not the
// old blanket 137 that made restart=on-failure resurrect cleanly
// stopped VMs. A signalled Firecracker reports 128+signal. 137 is
// only the fallback when neither source knows.
func resolveExitCode(markerCode int, markerFound bool, procErr error) int {
	if markerFound {
		return markerCode
	}
	if procErr == nil {
		return 0
	}
	if ee, ok := procErr.(*exec.ExitError); ok {
		if ws, ok := ee.ProcessState.Sys().(syscall.WaitStatus); ok {
			if ws.Signaled() {
				return 128 + int(ws.Signal())
			}
			return ws.ExitStatus()
		}
	}
	return 137
}

// fcWaitResult is the outcome of waiting for one Firecracker run.
type fcWaitResult struct {
	RealPID int   // Firecracker pid (differs from the spawned pid under jailer --new-pid-ns/--daemonize)
	ProcErr error // exit status of the spawned process, when it is Firecracker itself
}

// discoverFCPID resolves the real Firecracker pid. Without the jailer,
// or with a jailer that execs in place, it is the spawned pid. With
// --new-pid-ns or --daemonize the spawned jailer exits immediately and
// Firecracker runs under a new pid recorded in
// <chroot>/firecracker.pid (docs/jailer.md); poll briefly for that
// file because the daemonize grandchild writes it after the parent
// the supervisor spawned has already exited.
func discoverFCPID(proc *exec.Cmd, jailSpec jailer.Spec, chrootRoot string) int {
	spawned := proc.Process.Pid
	if !jailSpec.Enabled || (!jailSpec.NewPidNS && !jailSpec.Daemonize) {
		return spawned
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if pid, err := jailer.ReadExecPID(chrootRoot); err == nil && pid != spawned {
			return pid
		}
		if time.Now().After(deadline) {
			return spawned
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// waitFCExit waits for the Firecracker process to actually exit. The
// spawned process is only Firecracker itself in the unjailed and
// exec-in-place jailer cases; under --new-pid-ns/--daemonize it is a
// short-lived jailer parent, and treating its exit as VM exit (the
// old behaviour) marked running VMs exited and let the restart policy
// spawn duplicates next to the still-running Firecracker. In that
// case wait on the real pid from firecracker.pid, verifying identity
// so a recycled pid is not waited on forever.
func waitFCExit(proc *exec.Cmd, jailSpec jailer.Spec, chrootRoot, vmName string, realPID int) fcWaitResult {
	procErr := proc.Wait()
	if realPID == proc.Process.Pid {
		return fcWaitResult{RealPID: realPID, ProcErr: procErr}
	}
	// Spawned jailer parent exited; Firecracker lives on as realPID.
	for util.PidAlive(realPID) && pidIdentityOK(realPID, vmName, false) {
		time.Sleep(200 * time.Millisecond)
	}
	// No wait status is available for a non-child process; a clean
	// disappearance after a guest marker is resolved by the marker,
	// and without one resolveExitCode treats nil as clean exit only
	// when the caller passes it through — signal death of a jailed
	// Firecracker without a marker is indistinguishable here and is
	// reported via the marker/137 path by the caller.
	return fcWaitResult{RealPID: realPID, ProcErr: nil}
}

// rotatingWriter appends to a log file and rotates it by size during
// the run, not only at start: a chatty guest otherwise fills the disk
// between restarts. Rotation renames path -> path.1 -> ... -> path.N.
type rotatingWriter struct {
	path string
	max  int64
	keep int
	f    *os.File
	size int64
}

func newRotatingWriter(path string, max int64, keep int) (*rotatingWriter, error) {
	if keep <= 0 {
		keep = 3
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	w := &rotatingWriter{path: path, max: max, keep: keep, f: f}
	if st, err := f.Stat(); err == nil {
		w.size = st.Size()
	}
	return w, nil
}

func (w *rotatingWriter) Write(p []byte) (int, error) {
	if w.max > 0 && w.size > 0 && w.size+int64(len(p)) > w.max {
		w.rotate()
	}
	n, err := w.f.Write(p)
	w.size += int64(n)
	return n, err
}

func (w *rotatingWriter) rotate() {
	w.f.Close()
	_ = os.Remove(fmt.Sprintf("%s.%d", w.path, w.keep))
	for i := w.keep - 1; i >= 1; i-- {
		_ = os.Rename(fmt.Sprintf("%s.%d", w.path, i), fmt.Sprintf("%s.%d", w.path, i+1))
	}
	_ = os.Rename(w.path, w.path+".1")
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		// Keep logging to the renamed file rather than losing output.
		f, _ = os.OpenFile(w.path+".1", os.O_WRONLY|os.O_APPEND, 0o600)
	}
	w.f = f
	w.size = 0
}

func (w *rotatingWriter) Close() error {
	if w.f == nil {
		return nil
	}
	return w.f.Close()
}

// timestampCopy copies Firecracker stdout/stderr to the console log
// with UTC timestamps. Lines longer than 64KiB are truncated with a
// marker and copying continues: the previous bufio.Scanner version
// stopped at the first over-long line, after which the pipe filled
// and Firecracker blocked writing to stdout.
func timestampCopy(r io.Reader, w io.Writer) {
	br := bufio.NewReaderSize(r, 32*1024)
	const maxLine = 64 * 1024
	for {
		line, err := br.ReadString('\n')
		line = strings.TrimRight(line, "\n")
		if len(line) > maxLine {
			line = line[:maxLine] + "…[truncated]"
		}
		if line != "" || err == nil {
			fmt.Fprintf(w, "%s %s\n", time.Now().UTC().Format(time.RFC3339Nano), line)
		}
		if err != nil {
			return
		}
	}
}

// consoleMarkerCode is consoleExitCodeFrom plus whether a marker was
// present at all, so a clean Firecracker exit without a marker is not
// confused with a workload that exited 137.
func consoleMarkerCode(path string, offset int64) (int, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return 0, false
		}
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return 0, false
	}
	lines := splitLines(string(data))
	const marker = "koto-init: workload exited code="
	for i := len(lines) - 1; i >= 0; i-- {
		if j := strings.Index(lines[i], marker); j >= 0 {
			var n int
			if _, err := fmt.Sscanf(strings.TrimSpace(lines[i][j+len(marker):]), "%d", &n); err == nil {
				return n, true
			}
		}
	}
	return 0, false
}

// validateJailerForVM runs the jailer spec validation plus the
// cross-checks only the supervisor knows: an fsize resource limit
// below guest memory kills Firecracker when it creates the memfd
// backing for vhost-user/SharedMemfd or writes a snapshot
// (docs/jailer.md, block-vhost-user.md).
func validateJailerForVM(v *vm.KotoVM, spec jailer.Spec) error {
	if err := spec.Validate(v.Name); err != nil {
		return err
	}
	fsize := spec.FSizeBytes
	if fsize == 0 && spec.FSizeMiB > 0 {
		fsize = int64(spec.FSizeMiB) * 1024 * 1024
	}
	if fsize > 0 {
		memMiB := int64(v.MemoryMiB)
		if v.MemoryHotplug != nil {
			memMiB += int64(v.MemoryHotplug.TotalSizeMiB)
		}
		if fsize < memMiB*1024*1024 {
			return fmt.Errorf("jailer fsize resource limit %d bytes is below guest memory %d MiB; Firecracker would be killed creating the memory memfd/snapshot file — raise fsize to at least the guest memory size", fsize, memMiB)
		}
	}
	return nil
}

// rotateFileIfLarge rotates path -> path.1 -> ... when it exceeds max
// bytes. Used for supervisor.log at spawn time; the console log
// rotates continuously via rotatingWriter.
func rotateFileIfLarge(path string, max int64, keep int) {
	st, err := os.Stat(path)
	if err != nil || st.Size() < max {
		return
	}
	if keep <= 0 {
		keep = 3
	}
	_ = os.Remove(fmt.Sprintf("%s.%d", path, keep))
	for i := keep - 1; i >= 1; i-- {
		_ = os.Rename(fmt.Sprintf("%s.%d", path, i), fmt.Sprintf("%s.%d", path, i+1))
	}
	_ = os.Rename(path, path+".1")
}
