package image

// koto pull: download a public OCI image (docker.io, ghcr.io,
// quay.io, any Distribution v2 registry the user names) into the
// local store. Koto has no registry of its own: no push/login.

import (
	"os"
	"path/filepath"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

func ResolvePullRef(s string) (ImageRef, error) {
	ref, err := ParseImageRef(s)
	if err != nil {
		return ImageRef{}, err
	}
	if ref.Registry == "" {
		// Docker semantics: unqualified pull = docker.io.
		// Explicit hosts (ghcr.io/, quay.io/, ...) pull from there.
		ref.Registry = "docker.io"
	}
	return ref, nil
}

// PullCmd implements `koto pull [REGISTRY/]REPO[:TAG]` using Koto's pure-Go OCI Distribution v2 client.
func PullCmd(rest []string) error {
	if os.Getenv("KOTO_NO_PULL") == "1" {
		return errs.Fail(errs.ExitHost, "pull disabled (KOTO_NO_PULL=1): image must already be in the local store")
	}
	var native, jsonProgress, wantExt4, wantSquash, force bool
	var format string
	fs := newFlagsFor()
	fs.Bool("native", &native)
	fs.Bool("json", &jsonProgress)
	fs.Str("format,fs,rootfs-format", &format)
	fs.Bool("ext4", &wantExt4)
	fs.Bool("squashfs", &wantSquash)
	fs.Bool("force,f", &force)
	args, err := fs.Parse(rest, cli.UsagePull)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsagePull)
	}
	ref, err := ResolvePullRef(args[0])
	if err != nil {
		return err
	}
	format, err = resolveFormatFlags(format, wantExt4, wantSquash)
	if err != nil {
		return err
	}
	rep := newProgressReporter("pull", jsonProgress)
	rep.image = ref.String()
	if err := pullWithProgressFormatForce(ref, rep, format, force); err != nil {
		rep.failed("pull", err)
		return err
	}
	return nil
}

func pullWithProgress(ref ImageRef, rep *progressReporter) error {
	return pullWithProgressFormat(ref, rep, "")
}

func pullWithProgressFormat(ref ImageRef, rep *progressReporter, format string) error {
	return pullWithProgressFormatForce(ref, rep, format, false)
}

// pullWithProgressFormatForce is `koto pull`. When the image already
// exists locally with the current /koto-init, only the manifest
// digest is checked (HEAD, else manifest GET — no layers, no
// unpack/repack): unchanged prints "already up to date (cached)".
// A changed digest or outdated guest init re-pulls through the blob
// cache, so unchanged layers are still not re-downloaded. --force
// always re-pulls/repacks (layers still deduped from blob cache).
func pullWithProgressFormatForce(ref ImageRef, rep *progressReporter, format string, force bool) error {
	if err := state.EnsureHome(); err != nil {
		return err
	}
	if !force {
		if img, err := LoadImage(ref); err == nil && img.SourceDigest != "" &&
			util.FileExists(img.Rootfs()) &&
			(format == "" || format == img.RootfsFormat) {
			if img.GuestInitDigest != "" && img.GuestInitDigest == guestInitDigest() {
				remote, rerr := remoteManifestDigest(ref, img.SourceDigest)
				if rerr != nil {
					rep.stage("pull", "progress", "warning: cannot check "+ref.String()+" for updates ("+rerr.Error()+"); using cached image")
					remote = img.SourceDigest
				}
				if remote == img.SourceDigest {
					rep.stage("pull", "started", "=> resolve "+ref.String())
					rep.emit(progressEvent{Stage: "pull", Status: "completed", Cached: true,
						Digest: img.Digest, Size: img.Size, Format: img.RootfsFormat,
						ReadOnly: img.RootfsFormat != "ext4", Writable: WritablePaths,
						Message: "=> CACHED " + ref.String() + " (already up to date)"})
					return nil
				}
				rep.stage("pull", "progress", ref.String()+": manifest changed ("+util.ShortDigest(img.SourceDigest)+" -> "+util.ShortDigest(remote)+"), updating...")
			} else {
				rep.stage("pull", "progress", ref.String()+": guest init updated since last pull, re-packing (layers cached)...")
			}
		}
	}
	tmp := state.StatePath("tmp", "pull-"+util.RandSuffix(8))
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	defer os.RemoveAll(tmp)

	bundle := filepath.Join(tmp, "bundle")
	rep.stage("pull", "started", "=> resolve "+ref.String()+" ("+ref.Registry+")")
	rep.step("fetch", 1, 4, "=> [internal] load metadata for "+ref.String())
	manifestDigest, err := pullOCINative(ref, bundle, rep)
	if err != nil {
		return err
	}
	rep.step("unpack", 2, 4, "=> unpacked OCI rootfs & whiteout layers")
	rep.step("prepare", 3, 4, "=> [stage-0 1/1] INSTALL /koto-init & pack microVM rootfs")
	img, err := imageFromBundleFormat(ref, bundle, format)
	if err != nil {
		return err
	}
	img.SourceDigest = manifestDigest

	rep.step("verify", 4, 4, "=> verifying rootfs sha256 digest")
	digest, err := util.SHA256File(img.Rootfs())
	if err != nil {
		return errs.Fail(errs.ExitFailed, "verify: %v", err)
	}
	img.ID = util.ShortDigest(digest)
	img.Digest = digest
	if img.RootfsFormat == "" {
		img.RootfsFormat = "squashfs"
	}
	if st, err := os.Stat(img.Rootfs()); err == nil {
		img.Size = st.Size()
	}
	if len(img.History) == 0 {
		img.History = []HistoryStep{{Step: "pull " + ref.String() + " (" + img.RootfsFormat + ")", Size: img.Size}}
		img.Layers = img.History
	}
	if err := SaveImage(img); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	state.EmitEvent("image", img.Ref().String(), "pull", "digest "+util.ShortDigest(digest))
	rep.emit(formatEvent("pull", img.RootfsFormat, digest, img.Size,
		img.Ref().String()+"  "+util.ShortDigest(digest)+"…  "+util.HumanSize(img.Size)))
	return nil
}

// imageFromBundle turns an unpacked OCI image into a koto image.
//  1. koto-native image (made by koto push): image.json and rootfs.squashfs or rootfs.ext4 are in the layer.
//  2. Standard OCI image: bundle/rootfs is unpacked; build a koto image record from config.json,
//     preserve any /init symlink, install /koto-init, and pack into squashfs (zstd).
