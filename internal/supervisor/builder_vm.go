package supervisor

import (
	"encoding/base64"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/guestagent"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/jailer"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/packer"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
)

// Packer builder microVM backend (wired into image.BuilderVMHook by
// wire.go). The prepared builder rootfs (provider base + context at
// /app) is packed as a throwaway ext4 image, booted as an agent-only
// microVM on the default NAT network (egress for package installs,
// localhost isolation on, no published ports, seccomp advanced), and
// each plan step runs through the guest agent. The VM is then powered
// off and its mutated root drive is extracted back over builderRootfs,
// so the caller packs the result exactly like the chroot backend's
// output. The builder VM and its temporary image are always removed.
//
// Sizing/timeout knobs: KOTO_BUILDER_CPUS (default 2),
// KOTO_BUILDER_MEMORY_MIB (default 2048), KOTO_BUILDER_TIMEOUT
// (Go duration, default 30m, 0 disables).

var builderBaseEnv = []string{
	"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
	"HOME=/root",
	"CI=true",
	"COMPOSER_ALLOW_SUPERUSER=1",
	"COMPOSER_HOME=/root/.composer",
}

func parseBuilderResources(getenv func(string) string) (cpus, memMiB int, timeout time.Duration, err error) {
	cpus, memMiB, timeout = 2, 2048, 30*time.Minute
	if s := strings.TrimSpace(getenv("KOTO_BUILDER_CPUS")); s != "" {
		n, perr := strconv.Atoi(s)
		if perr != nil || n < 1 || n > 16 {
			return 0, 0, 0, errs.Fail(errs.ExitUsage, "invalid KOTO_BUILDER_CPUS=%q (want 1..16)", s)
		}
		cpus = n
	}
	if s := strings.TrimSpace(getenv("KOTO_BUILDER_MEMORY_MIB")); s != "" {
		n, perr := strconv.Atoi(s)
		if perr != nil || n < 512 || n > 65536 {
			return 0, 0, 0, errs.Fail(errs.ExitUsage, "invalid KOTO_BUILDER_MEMORY_MIB=%q (want 512..65536)", s)
		}
		memMiB = n
	}
	if s := strings.TrimSpace(getenv("KOTO_BUILDER_TIMEOUT")); s != "" {
		d, perr := time.ParseDuration(s)
		if perr != nil || d < 0 {
			return 0, 0, 0, errs.Fail(errs.ExitUsage, "invalid KOTO_BUILDER_TIMEOUT=%q (want a Go duration like 45m, or 0 to disable)", s)
		}
		timeout = d
	}
	return cpus, memMiB, timeout, nil
}

// builderVMRecord is the throwaway builder VM: agent-only (no workload
// command, keep-alive serves exec), NAT egress for installs, host
// localhost isolated, nothing published.
func builderVMRecord(name, imageRef, ip string, cpus, memMiB int) *vm.KotoVM {
	isolate := true
	return &vm.KotoVM{
		Name: name, Hostname: name, Image: imageRef,
		State: "created", CPUs: cpus, MemoryMiB: memMiB,
		Env:              append([]string(nil), builderBaseEnv...),
		WorkingDir:       "/app",
		Labels:           map[string]string{"koto.builder": "packer", "koto.ephemeral": "true"},
		Network:          errs.DefaultNetworkName,
		IP:               ip,
		MAC:              vm.MacFor(name),
		Egress:           "nat",
		IsolateLocalhost: &isolate,
		SeccompMode:      "advanced",
		Restart:          "no",
		RootfsFormat:     "ext4",
		CreatedAt:        util.NowStamp(),
	}
}

// ExecutePackerPlanInBuilderVM implements image.BuilderVMHook.
func ExecutePackerPlanInBuilderVM(plan *packer.Plan, _ string, builderRootfs string, log func(string)) error {
	if log == nil {
		log = func(string) {}
	}
	cpus, memMiB, timeout, err := parseBuilderResources(os.Getenv)
	if err != nil {
		return err
	}
	suffix := util.RandSuffix(8)
	name := "koto-builder-" + suffix

	// Pack the prepared builder rootfs as a throwaway ext4 image with
	// install headroom (node_modules/vendor/pip trees). Sparse, and
	// the VM gets its own writable clone of it at start.
	image.EnsureGuestDirs(builderRootfs)
	img := &image.Image{
		Name: name, Tag: "latest", RootfsFormat: "ext4",
		Created: util.NowStamp(),
		Config: image.ImageConfig{
			Env:        append([]string(nil), builderBaseEnv...),
			WorkingDir: "/app",
			Labels:     map[string]string{"koto.builder": "packer", "koto.ephemeral": "true"},
		},
	}
	if err := os.MkdirAll(img.Dir(), 0o700); err != nil {
		return err
	}
	defer os.RemoveAll(img.Dir())
	sizeMiB := int(util.DirSize(builderRootfs)>>20) + 4096
	digest, size, err := image.PackRootfsExt4(builderRootfs, img.Rootfs(), sizeMiB)
	if err != nil {
		return errs.Fail(errs.ExitBuild, "pack builder rootfs for microVM: %v", err)
	}
	img.Digest, img.ID, img.Size = digest, util.ShortDigest(digest), size
	if err := image.SaveImage(img); err != nil {
		return err
	}

	// Allocate an IP on the default network and record the VM.
	n, err := network.EnsureDefault()
	if err != nil {
		return err
	}
	var used []string
	for _, other := range vm.List() {
		if other.Network == n.Name && other.IP != "" {
			used = append(used, other.IP)
		}
	}
	ip, err := network.NextFreeIP(n, used)
	if err != nil {
		return err
	}
	v := builderVMRecord(name, img.Ref().String(), ip, cpus, memMiB)
	// Same jailer default as new VMs: on when a usable jailer binary
	// is present, warned unjailed fallback when it is not.
	if a := jailer.Probe(); a.Usable {
		spec := jailer.DefaultSpec()
		v.Jailer = &spec
	} else {
		log("warn  " + a.Reason + "; builder VM runs unjailed Firecracker (KVM + seccomp still apply)")
	}
	if err := os.MkdirAll(vm.Dir(name), 0o700); err != nil {
		return err
	}
	if err := vm.Save(v); err != nil {
		_ = os.RemoveAll(vm.Dir(name))
		return err
	}
	if v.Jailer != nil {
		_ = jailer.SaveSpec(name, *v.Jailer)
	}
	n.Members = util.AppendUnique(n.Members, name)
	if err := network.Save(n); err != nil {
		_ = os.RemoveAll(vm.Dir(name))
		return err
	}
	// Whatever happens below, the builder VM does not outlive the build.
	defer func() {
		if cur, lerr := vm.Load(name); lerr == nil {
			if cur.State == "running" || cur.State == "paused" {
				KillProcess(cur)
			}
			vm.CleanupVM(cur)
		} else {
			_ = os.RemoveAll(vm.Dir(name))
		}
		if v.Jailer != nil {
			_ = os.RemoveAll(filepath.Dir(jailer.ChrootRoot(*v.Jailer, name)))
			_ = jailer.RemoveSpec(name)
		}
	}()

	log(fmt.Sprintf("starting throwaway builder VM %s (%d vCPU, %dMiB, NAT egress, localhost isolated)", name, cpus, memMiB))
	if err := bootBuilderVM(v); err != nil {
		if v.Jailer == nil {
			return err
		}
		// Jailed builder boot failed (staging/permissions on some
		// hosts): retry once unjailed. The builder is throwaway and
		// KVM + seccomp + NAT isolation still apply; this is never a
		// fallback to host-kernel chroot execution.
		log("warn  jailed builder VM boot failed (" + err.Error() + "); retrying builder VM unjailed (KVM + seccomp still apply)")
		stopBuilderVM(name)
		if cur, lerr := vm.Load(name); lerr == nil {
			KillProcess(cur)
		}
		_ = WaitVMState(name, "exited", 10*time.Second)
		v.Jailer = nil
		_ = jailer.RemoveSpec(name)
		v.State = "created"
		v.PID, v.FCPID = 0, 0
		if serr := vm.Save(v); serr != nil {
			return serr
		}
		if err := bootBuilderVM(v); err != nil {
			return err
		}
	}
	log("builder VM " + name + " ready; running plan steps via guest agent")

	if err := runBuilderSteps(name, plan, timeout); err != nil {
		return err
	}

	// Sync + power off from inside so the ext4 root drive is clean,
	// then extract it back over the builder rootfs directory.
	stopBuilderVM(name)
	rootDrive := builderRootDrive(v)
	if !util.FileExists(rootDrive) {
		return errs.Fail(errs.ExitBuild, "builder VM %s root drive missing at %s", name, rootDrive)
	}
	outDir := builderRootfs + ".vm-out"
	defer os.RemoveAll(outDir)
	if err := image.ExtractExt4Rootfs(rootDrive, outDir); err != nil {
		return errs.Fail(errs.ExitBuild, "extract builder VM rootfs: %v", err)
	}
	cleanBuilderRootfs(outDir)
	aside := builderRootfs + ".pre-vm"
	_ = os.RemoveAll(aside)
	if err := os.Rename(builderRootfs, aside); err != nil {
		return err
	}
	if err := os.Rename(outDir, builderRootfs); err != nil {
		_ = os.Rename(aside, builderRootfs) // restore pre-VM rootfs
		return err
	}
	_ = os.RemoveAll(aside)
	log("builder VM " + name + " done; rootfs extracted, VM removed")
	return nil
}

// bootBuilderVM starts the builder VM and waits for running + guest
// agent, failing fast when the supervisor/Firecracker dies and
// attaching console + supervisor log tails to any boot error (the VM
// is deleted after the build, so the error is the only evidence).
func bootBuilderVM(v *vm.KotoVM) error {
	name := v.Name
	if err := StartVM(v, false); err != nil {
		return builderBootError(name, err)
	}
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		cur, err := vm.Load(name)
		if err != nil {
			return builderBootError(name, err)
		}
		if cur.State == "running" {
			break
		}
		if cur.State == "exited" {
			return builderBootError(name, errs.Fail(errs.ExitBuild, "builder VM %s exited before reaching running", name))
		}
		if cur.PID > 0 && !util.PidMatches(cur.PID, "supervisor", name) {
			return builderBootError(name, errs.Fail(errs.ExitBuild, "builder VM %s supervisor (pid %d) died before reaching running", name, cur.PID))
		}
		time.Sleep(200 * time.Millisecond)
	}
	if cur, err := vm.Load(name); err != nil || cur.State != "running" {
		return builderBootError(name, errs.Fail(errs.ExitBuild, "builder VM %s did not reach running within 1m30s", name))
	}
	if err := waitBuilderAgent(name, 90*time.Second); err != nil {
		return builderBootError(name, err)
	}
	return nil
}

func builderBootError(name string, err error) error {
	tail := logTail(vm.ConsolePath(name), 40)
	sup := logTail(vm.SupLogPath(name), 20)
	msg := err.Error()
	if tail != "" {
		msg += "\n--- builder VM console log (tail) ---\n" + tail
	}
	if sup != "" {
		msg += "\n--- builder VM supervisor log (tail) ---\n" + sup
	}
	if tail == "" && sup == "" {
		msg += " (no console/supervisor log output captured)"
	}
	return errs.Fail(errs.ExitBuild, "%s", msg)
}

func logTail(path string, lines int) string {
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return ""
	}
	ls := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(ls) > lines {
		ls = ls[len(ls)-lines:]
	}
	return strings.Join(ls, "\n")
}

// waitBuilderAgent polls the guest agent until it answers exec.
func waitBuilderAgent(name string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		v, err := vm.Load(name)
		if err != nil {
			return err
		}
		if v.State == "exited" {
			return errs.Fail(errs.ExitBuild, "builder VM %s exited during boot (see: koto logs %s)", name, name)
		}
		if v.State == "running" {
			code, _, err := guestagent.ExecCapture(v, []string{"/bin/sh", "-c", "true"}, nil, "/")
			if err == nil && code == 0 {
				return nil
			}
			lastErr = err
		}
		time.Sleep(500 * time.Millisecond)
	}
	return errs.Fail(errs.ExitBuild, "builder VM %s guest agent not ready within %s: %v (see: koto logs %s)", name, timeout, lastErr, name)
}

// runBuilderSteps executes every plan command in the guest, bounded
// by timeout (0 = unbounded). On timeout the VM is killed; the exec
// stream then ends and the goroutine exits.
func runBuilderSteps(name string, plan *packer.Plan, timeout time.Duration) error {
	done := make(chan error, 1)
	go func() { done <- runBuilderStepsInner(name, plan) }()
	if timeout <= 0 {
		return <-done
	}
	select {
	case err := <-done:
		return err
	case <-time.After(timeout):
		if v, err := vm.Load(name); err == nil {
			KillProcess(v)
		}
		return errs.Fail(errs.ExitBuild, "packer builder VM timed out after %s (raise KOTO_BUILDER_TIMEOUT, or 0 to disable)", timeout)
	}
}

func runBuilderStepsInner(name string, plan *packer.Plan) error {
	for _, st := range plan.Steps {
		env := builderStepEnv(st)
		for _, c := range st.Commands {
			script, run, err := guestShellCommand(c)
			if err != nil {
				return errs.Fail(errs.ExitBuild, "packer step %q: %v", st.Name, err)
			}
			if !run {
				continue
			}
			v, err := vm.Load(name)
			if err != nil {
				return err
			}
			code, err := guestagent.Exec(v, []string{"/bin/sh", "-c", script}, env, "/app")
			if err != nil {
				return errs.Fail(errs.ExitBuild, "packer step %q in builder VM: %v", st.Name, err)
			}
			if code != 0 {
				what := c.Cmd
				if c.Kind != "exec" {
					what = c.Kind + " " + c.Src + c.Path + c.Dest
				}
				return errs.Fail(errs.ExitBuild, "packer step %q command %q in builder VM exited %d", st.Name, what, code)
			}
		}
	}
	return nil
}

// builderStepEnv is the fixed builder env plus the step's declared
// variables (step wins). Host environment and secret values are never
// forwarded; plan secrets are names only.
func builderStepEnv(st packer.Step) []string {
	env := append([]string(nil), builderBaseEnv...)
	keys := make([]string, 0, len(st.Env))
	for k := range st.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		kv := k + "=" + st.Env[k]
		replaced := false
		for i, e := range env {
			if strings.HasPrefix(e, k+"=") {
				env[i] = kv
				replaced = true
			}
		}
		if !replaced {
			env = append(env, kv)
		}
	}
	return env
}

// guestShellCommand translates one plan command to a guest /bin/sh
// script. run=false means no guest action (path commands). Copy/file
// semantics mirror the chroot backend: copy src is /app-relative and
// merges directories into dest; file path is rootfs-absolute.
func guestShellCommand(c packer.Command) (script string, run bool, err error) {
	switch c.Kind {
	case "exec":
		return c.Cmd, true, nil
	case "path":
		return "", false, nil
	case "file":
		dst := "/" + strings.TrimPrefix(c.Path, "/")
		mode := c.Mode
		if mode == 0 {
			mode = 0o644
		}
		b64 := base64.StdEncoding.EncodeToString([]byte(c.Body))
		return fmt.Sprintf("mkdir -p %s && printf %%s %s | base64 -d > %s && chmod %o %s",
			shellQuote(path.Dir(dst)), shellQuote(b64), shellQuote(dst), mode, shellQuote(dst)), true, nil
	case "copy":
		src := path.Join("/app", c.Src)
		dst := "/" + strings.TrimPrefix(c.Dest, "/")
		return fmt.Sprintf("if [ -d %s ]; then mkdir -p %s && cp -a %s %s; else mkdir -p %s && cp -a %s %s; fi",
			shellQuote(src), shellQuote(dst), shellQuote(src+"/."), shellQuote(dst+"/"),
			shellQuote(path.Dir(dst)), shellQuote(src), shellQuote(dst)), true, nil
	default:
		return "", false, fmt.Errorf("unknown command kind %q", c.Kind)
	}
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// stopBuilderVM syncs and powers the builder VM off from inside,
// falling back to the normal stop/kill path.
func stopBuilderVM(name string) {
	if v, err := vm.Load(name); err == nil && v.State == "running" {
		// Best effort: stream may end as the guest powers off.
		_, _, _ = guestagent.ExecCapture(v, []string{"/bin/sh", "-c", "sync; reboot -f"}, nil, "/")
	}
	if err := WaitVMState(name, "exited", 15*time.Second); err == nil {
		return
	}
	if v, err := vm.Load(name); err == nil {
		_ = StopOne(v, 2)
	}
	_ = WaitVMState(name, "exited", 10*time.Second)
}

// cleanBuilderRootfs strips runtime state the booted builder VM left
// in its root drive so the packed image is a clean rootfs, not a
// snapshot of a running system.
func cleanBuilderRootfs(root string) {
	_ = os.RemoveAll(filepath.Join(root, "lost+found"))
	// Guest init rewrites resolv.conf at every boot; do not bake the
	// builder network's resolver into the image.
	_ = os.Remove(filepath.Join(root, "etc", "resolv.conf"))
	for _, d := range []string{"proc", "sys", "dev", "run"} {
		dir := filepath.Join(root, d)
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
	image.EnsureGuestDirs(root)
}

// builderRootDrive is the ext4 file the builder VM actually wrote:
// the jailer-staged copy inside the chroot when jailed (staging
// hardlinks, but falls back to a copy across devices), else the
// per-VM rootfs clone.
func builderRootDrive(v *vm.KotoVM) string {
	if v.Jailer != nil && v.Jailer.Enabled {
		staged := filepath.Join(jailer.ChrootRoot(*v.Jailer, v.Name), "rootfs.ext4")
		if util.FileExists(staged) {
			return staged
		}
	}
	return filepath.Join(vm.Dir(v.Name), "rootfs.ext4")
}
