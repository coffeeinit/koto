package vm

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/util"
)

// DiffEntry is one config difference between a VM and its base image.
type DiffEntry struct {
	Field string `json:"field"`
	Image string `json:"image,omitempty"`
	VM    string `json:"vm,omitempty"`
}

// VMDiff compares VM runtime config against its base image config.
// Real microVM: guest files live inside the VM disk file, koto does
// not open/edit/diff them in place on host (inspect via ssh in guest);
// diff reports config drift plus mounts, ports and volumes only.
func VMDiff(v *KotoVM) ([]DiffEntry, error) {
	img, err := image.ResolveImage(v.Image)
	if err != nil {
		return nil, err
	}
	var out []DiffEntry
	cmp := func(field, a, b string) {
		if a != b {
			out = append(out, DiffEntry{Field: field, Image: a, VM: b})
		}
	}
	cmp("env", strings.Join(img.Config.Env, " "), strings.Join(v.Env, " "))
	cmp("command", strings.Join(img.Config.Cmd, " "), strings.Join(v.Command, " "))
	cmp("entrypoint", strings.Join(img.Config.Entrypoint, " "), strings.Join(v.Entrypoint, " "))
	cmp("user", img.Config.User, v.User)
	cmp("workingDir", img.Config.WorkingDir, v.WorkingDir)
	cmp("stopSignal", img.Config.StopSignal, v.StopSignal)
	cmp("kernel", img.Kernel, v.Kernel)
	if len(v.Mounts) > 0 {
		var ms []string
		for _, m := range v.Mounts {
			ms = append(ms, fmt.Sprintf("%s:%s", m.Volume+m.HostPath+m.PathOnHost, m.Dest))
		}
		sort.Strings(ms)
		out = append(out, DiffEntry{Field: "mounts", VM: strings.Join(ms, " ")})
	}
	if len(v.Ports) > 0 {
		var ps []string
		for _, p := range v.Ports {
			ps = append(ps, p.String())
		}
		out = append(out, DiffEntry{Field: "ports", VM: strings.Join(ps, " ")})
	}
	if len(v.Labels) > 0 {
		keys := make([]string, 0, len(v.Labels))
		for k := range v.Labels {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var ls []string
		for _, k := range keys {
			ls = append(ls, k+"="+v.Labels[k])
		}
		out = append(out, DiffEntry{Field: "labels", VM: strings.Join(ls, " ")})
	}
	return out, nil
}

// DiffCmd implements koto vm diff NAME [--json].
func DiffCmd(rest []string) error {
	jsonOut := false
	var args []string
	for _, a := range rest {
		if a == "--json" || a == "-o" {
			jsonOut = true
			continue
		}
		if a == "json" && jsonOut {
			continue
		}
		args = append(args, a)
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmDiff)
	}
	v, err := Load(args[0])
	if err != nil {
		return err
	}
	diff, err := VMDiff(v)
	if err != nil {
		return err
	}
	if jsonOut {
		if diff == nil {
			diff = []DiffEntry{}
		}
		b, _ := json.MarshalIndent(diff, "", "  ")
		util.Outf("%s", b)
		return nil
	}
	if len(diff) == 0 {
		util.Outf("no config differences from %s (guest files not diffed on host; ssh into VM)", v.Image)
		return nil
	}
	for _, d := range diff {
		util.Outf("C %s: %q -> %q", d.Field, d.Image, d.VM)
	}
	return nil
}

// CommitCmd implements koto vm commit NAME IMAGE, real microVM way:
// VM stopped first, then its own offline disk file is copied whole
// host-side (per-VM rootfs.ext4 when present, else shared squashfs
// base) into a new image. No guest file is opened or edited in
// place, and never hardlinked: the VM disk keeps changing after.
func CommitCmd(rest []string) error {
	if len(rest) != 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmCommit)
	}
	v, err := Load(rest[0])
	if err != nil {
		return err
	}
	if v.State == "running" || v.State == "paused" {
		return errs.Fail(errs.ExitFailed, "stop vm %s before commit: commit copies the offline disk file whole, it does not read/edit a live guest", v.Name)
	}
	if util.FileExists(filepath.Join(Dir(v.Name), "overlay.ext4")) {
		return errs.Fail(errs.ExitFailed, "vm %s has a separate overlay.ext4 disk: commit will not merge/edit guest files on host; use koto vm export (tar carries rootfs+overlay+volumes whole) or an ext4 rootfs image", v.Name)
	}
	ref, err := image.ParseImageRef(rest[1])
	if err != nil {
		return err
	}
	base, err := image.ResolveImage(v.Image)
	if err != nil {
		return err
	}
	if _, err := image.LoadImage(ref); err == nil {
		return errs.Fail(errs.ExitFailed, "image %s already exists", ref.String())
	}
	img := *base
	img.Name, img.Registry, img.Tag = ref.Repo, ref.Registry, ref.Tag
	img.Created = util.NowStamp()
	img.Config.Env = append([]string(nil), v.Env...)
	if len(v.Command) > 0 {
		img.Config.Cmd = append([]string(nil), v.Command...)
	}
	if len(v.Entrypoint) > 0 {
		img.Config.Entrypoint = append([]string(nil), v.Entrypoint...)
	}
	if v.User != "" {
		img.Config.User = v.User
	}
	if v.WorkingDir != "" {
		img.Config.WorkingDir = v.WorkingDir
	}
	if img.Config.Labels == nil {
		img.Config.Labels = map[string]string{}
	}
	for k, val := range v.Labels {
		img.Config.Labels[k] = val
	}
	img.Config.Labels["koto.committed-from"] = v.Name
	img.History = append(append([]image.HistoryStep(nil), base.History...),
		image.HistoryStep{Step: "commit " + v.Name, Size: base.Size})
	if err := os.MkdirAll(img.Dir(), 0o755); err != nil {
		return err
	}
	src, dst := base.Rootfs(), img.Rootfs()
	if vmDisk := filepath.Join(Dir(v.Name), "rootfs.ext4"); util.FileExists(vmDisk) {
		src = vmDisk
		img.RootfsFormat = "ext4"
		dst = img.Rootfs()
	}
	if err := util.CloneFile(src, dst, 0o644); err != nil {
		_ = os.RemoveAll(img.Dir())
		return err
	}
	if digest, err := util.SHA256File(dst); err == nil {
		img.Digest = digest
		img.ID = util.ShortDigest(digest)
		if st, err := os.Stat(dst); err == nil {
			img.Size = st.Size()
		}
	}
	if err := image.SaveImage(&img); err != nil {
		_ = os.RemoveAll(img.Dir())
		return err
	}
	util.Outf("%s", ref.String())
	return nil
}

func copyFileStreaming(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	buf := make([]byte, 1<<20)
	for {
		n, rerr := in.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				out.Close()
				return werr
			}
		}
		if rerr != nil {
			break
		}
	}
	return out.Close()
}
