package image

// Local OCI/docker archive parsing only. Koto has no registry client:
// users build images themselves (koto build, or docker build + docker
// save, or an OCI layout) and import the local artifact.

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

type ociDescriptor struct {
	MediaType string `json:"mediaType"`
	Digest    string `json:"digest"`
	Size      int64  `json:"size"`
	Platform  *struct {
		OS           string `json:"os"`
		Architecture string `json:"architecture"`
	} `json:"platform,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

type ociManifest struct {
	SchemaVersion int             `json:"schemaVersion"`
	MediaType     string          `json:"mediaType"`
	Config        ociDescriptor   `json:"config"`
	Layers        []ociDescriptor `json:"layers"`
	Manifests     []ociDescriptor `json:"manifests"`
}

// Pull download tuning. No total client timeout: a large layer on a
// slow link legitimately takes >60s (php layer stream died at the old
// 60s http.Client.Timeout). Instead: dial/TLS/header timeouts, a
// per-read idle watchdog, and per-layer retry with backoff. Completed
// layers live in the blob cache, so a retry/resume never re-downloads
// layers already fetched.

func pickPlatformManifest(list []ociDescriptor) string {
	arch := runtime.GOARCH
	for _, d := range list {
		if d.Platform != nil && d.Platform.OS == "linux" && d.Platform.Architecture == arch {
			return d.Digest
		}
	}
	return list[0].Digest
}

func verifyDigest(data []byte, expected string) error {
	if expected == "" {
		return nil
	}
	sum := sha256.Sum256(data)
	actual := "sha256:" + hex.EncodeToString(sum[:])
	if actual != expected {
		return errs.Fail(errs.ExitFailed, "digest mismatch: expected %s, got %s", expected, actual)
	}
	return nil
}

func extractBlobFile(path, rootfs string) error {
	f, err := os.Open(path)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	defer f.Close()
	var rdr io.Reader = f
	magic := make([]byte, 2)
	n, _ := f.Read(magic)
	_, _ = f.Seek(0, io.SeekStart)
	if n == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, gerr := gzip.NewReader(f)
		if gerr != nil {
			return errs.Fail(errs.ExitFailed, "gzip layer: %v", gerr)
		}
		defer gz.Close()
		rdr = gz
	}
	return extractOCITar(rdr, rootfs)
}

// tarPerm converts a tar header mode to a plain permission mask.
// Header modes may carry unix file-type bits (0o41777 for a sticky
// dir), setuid/setgid/sticky bits (0o1777), or Go FileMode type bits
// (os.ModeSticky); os.Root.MkdirAll/OpenFile reject anything beyond
// 0o777 with "unsupported file mode". Perm() strips all of it;
// applyTarMeta's chmod restores setuid/setgid/sticky afterwards.
func tarPerm(mode int64) os.FileMode {
	if p := os.FileMode(mode).Perm(); p != 0 {
		return p
	}
	return 0o755
}

func extractOCITar(r io.Reader, rootfs string) error {
	root, err := os.OpenRoot(rootfs)
	if err != nil {
		return fmt.Errorf("open OCI rootfs: %w", err)
	}
	defer root.Close()

	return extractOCITarFromRoot(r, root)
}

func extractOCITarFromRoot(r io.Reader, root *os.Root) error {
	tr := tar.NewReader(r)

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errs.Fail(errs.ExitFailed, "tar layer: %v", err)
		}

		rel, err := util.SafeArchivePath(hdr.Name)
		if err != nil {
			return errs.Fail(errs.ExitFailed, "unsafe OCI layer path: %v", err)
		}
		if rel == "." {
			continue
		}

		base := filepath.Base(rel)
		dir := filepath.Dir(rel)

		// OCI opaque whiteout: remove all lower-layer entries in this directory.
		if base == ".wh..wh..opq" {
			if rdir, rerr := util.ResolveInRoot(root, dir, true); rerr == nil {
				dir = rdir
			}
			f, err := root.Open(dir)
			if err != nil {
				if os.IsNotExist(err) {
					continue
				}
				return fmt.Errorf("open opaque whiteout directory %s: %w", dir, err)
			}

			entries, readErr := f.ReadDir(-1)
			closeErr := f.Close()
			if readErr != nil {
				return fmt.Errorf("read opaque whiteout directory %s: %w", dir, readErr)
			}
			if closeErr != nil {
				return closeErr
			}

			for _, entry := range entries {
				target := filepath.Join(dir, entry.Name())
				if err := root.RemoveAll(target); err != nil {
					return fmt.Errorf("apply opaque whiteout %s: %w", target, err)
				}
			}
			continue
		}

		// OCI normal whiteout: remove the matching lower-layer entry.
		if strings.HasPrefix(base, ".wh.") {
			targetName := strings.TrimPrefix(base, ".wh.")
			if targetName == "" || targetName == "." || targetName == ".." {
				return fmt.Errorf("invalid OCI whiteout: %s", rel)
			}

			target := filepath.Join(dir, targetName)
			if rtarget, rerr := util.ResolveInRoot(root, target, false); rerr == nil {
				target = rtarget
			}
			if err := root.RemoveAll(target); err != nil {
				return fmt.Errorf("apply whiteout %s: %w", target, err)
			}
			continue
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if rrel, rerr := util.ResolveInRoot(root, rel, true); rerr == nil {
				rel = rrel
			}
			if err := root.MkdirAll(rel, tarPerm(hdr.Mode)); err != nil {
				// Belt and braces: never let a mode quirk break a
				// pull (alpine tmp/ 0o1777); chmod restores bits.
				if err2 := root.MkdirAll(rel, 0o755); err2 != nil {
					return fmt.Errorf("create OCI directory %s (mode %#o): %w", rel, hdr.Mode, err)
				}
			}
			applyTarMeta(root, rel, hdr)

		case tar.TypeSymlink:
			if rrel, rerr := util.EnsureParentInRoot(root, rel); rerr != nil {
				return fmt.Errorf("create symlink parent %s: %w", rel, rerr)
			} else {
				rel = rrel
			}
			if err := root.RemoveAll(rel); err != nil {
				return fmt.Errorf("replace symlink %s: %w", rel, err)
			}
			// Preserve the link target as image data. os.Root prevents later
			// extraction operations from following it outside rootfs.
			if err := root.Symlink(hdr.Linkname, rel); err != nil {
				return fmt.Errorf("create OCI symlink %s: %w", rel, err)
			}

		case tar.TypeLink:
			target, err := util.SafeArchivePath(hdr.Linkname)
			if err != nil || target == "." {
				return fmt.Errorf("unsafe OCI hard-link target %q", hdr.Linkname)
			}

			if rtarget, rerr := util.ResolveInRoot(root, target, true); rerr == nil {
				target = rtarget
			}
			info, err := root.Stat(target)
			if err != nil {
				return fmt.Errorf("OCI hard-link target %s: %w", target, err)
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("OCI hard-link target is not a regular file: %s", target)
			}

			if rrel, rerr := util.EnsureParentInRoot(root, rel); rerr != nil {
				return rerr
			} else {
				rel = rrel
			}
			if err := root.RemoveAll(rel); err != nil {
				return err
			}
			if err := root.Link(target, rel); err != nil {
				return fmt.Errorf("create OCI hard link %s: %w", rel, err)
			}

		case tar.TypeReg, tar.TypeRegA:
			if rrel, rerr := util.EnsureParentInRoot(root, rel); rerr != nil {
				return fmt.Errorf("create OCI file parent %s: %w", rel, rerr)
			} else {
				rel = rrel
			}
			// A regular file replacing a symlink must not write
			// through it (absolute targets escape os.Root).
			if info, lerr := root.Lstat(rel); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
				_ = root.RemoveAll(rel)
			}

			f, err := root.OpenFile(
				rel,
				os.O_CREATE|os.O_WRONLY|os.O_TRUNC,
				tarPerm(hdr.Mode),
			)
			if err != nil {
				return fmt.Errorf("write OCI file %s: %w", rel, err)
			}

			copyErr := copySparse(f, tr)
			closeErr := f.Close()

			if copyErr != nil {
				return fmt.Errorf("extract OCI file %s: %w", rel, copyErr)
			}
			if closeErr != nil {
				return fmt.Errorf("close OCI file %s: %w", rel, closeErr)
			}
			applyTarMeta(root, rel, hdr)
		case tar.TypeChar, tar.TypeBlock, tar.TypeFifo:
			if rrel, rerr := util.EnsureParentInRoot(root, rel); rerr != nil {
				return fmt.Errorf("create device parent %s: %w", rel, rerr)
			} else {
				rel = rrel
			}
			_ = root.RemoveAll(rel)
			mode := uint32(hdr.Mode) & 0o7777
			dev := 0
			switch hdr.Typeflag {
			case tar.TypeChar:
				mode |= syscall.S_IFCHR
				dev = int(unixMkdev(uint32(hdr.Devmajor), uint32(hdr.Devminor)))
			case tar.TypeBlock:
				mode |= syscall.S_IFBLK
				dev = int(unixMkdev(uint32(hdr.Devmajor), uint32(hdr.Devminor)))
			case tar.TypeFifo:
				mode |= syscall.S_IFIFO
			}
			// Device nodes need privilege on the host; inside the guest
			// devtmpfs provides /dev anyway. Skip with a clear note
			// rather than failing the whole conversion.
			if err := syscall.Mknod(filepath.Join(root.Name(), rel), mode, dev); err != nil {
				fmt.Fprintf(os.Stderr, "warning: skipping device node %s (%v); guest devtmpfs provides /dev at boot\n", rel, err)
			} else {
				applyTarMeta(root, rel, hdr)
			}
		default:
			return fmt.Errorf("unsupported OCI layer entry type %d for %s: cannot convert faithfully; report this image", hdr.Typeflag, rel)
		}
	}
}

// applyTarMeta preserves ownership (when privileged) and xattrs from
// PAX records (SCHILY.xattr.*). Best-effort: unprivileged extraction
// keeps modes, which is what squashfs packing records.
func applyTarMeta(root *os.Root, rel string, hdr *tar.Header) {
	// Ownership first: chown clears setuid/setgid bits.
	if os.Geteuid() == 0 {
		_ = root.Chown(rel, hdr.Uid, hdr.Gid)
	}
	// Preserve setuid/setgid/sticky (OpenFile rejects them at create).
	_ = syscall.Chmod(filepath.Join(root.Name(), rel), uint32(hdr.Mode)&0o7777)
	for k, v := range hdr.PAXRecords {
		if name, ok := strings.CutPrefix(k, "SCHILY.xattr."); ok {
			_ = lsetxattr(filepath.Join(root.Name(), rel), name, []byte(v))
		}
	}
}

func unixMkdev(major, minor uint32) uint64 {
	return uint64(major&0xfff)<<8 | uint64(minor&0xff) | uint64(minor&^0xff)<<12 | uint64(major&^0xfff)<<32
}

// copySparse copies, seeking over all-zero blocks so sparse files in
// layers stay sparse on disk (and pack smaller).
func copySparse(dst *os.File, src io.Reader) error {
	buf := make([]byte, 64<<10)
	var pending int64
	for {
		n, err := src.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			zero := true
			for _, b := range chunk {
				if b != 0 {
					zero = false
					break
				}
			}
			if zero {
				pending += int64(n)
			} else {
				if pending > 0 {
					if _, serr := dst.Seek(pending, io.SeekCurrent); serr != nil {
						return serr
					}
					pending = 0
				}
				if _, werr := dst.Write(chunk); werr != nil {
					return werr
				}
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if pending > 0 {
		// Extend to full size without allocating the zero tail.
		cur, err := dst.Seek(0, io.SeekCurrent)
		if err != nil {
			return err
		}
		return dst.Truncate(cur + pending)
	}
	return nil
}

// lsetxattr via raw syscall (no x/sys dependency; slim binary).
func lsetxattr(path, name string, value []byte) error {
	num := uintptr(189) // amd64 SYS_LSETXATTR
	if runtime.GOARCH == "arm64" {
		num = 6
	}
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return err
	}
	n, err := syscall.BytePtrFromString(name)
	if err != nil {
		return err
	}
	var vp unsafe.Pointer
	if len(value) > 0 {
		vp = unsafe.Pointer(&value[0])
	}
	_, _, errno := syscall.Syscall6(num, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(n)),
		uintptr(vp), uintptr(len(value)), 0, 0)
	if errno != 0 {
		return errno
	}
	return nil
}

// insecureRegistryAllowed: KOTO_INSECURE_REGISTRY=1 allows HTTP only for
