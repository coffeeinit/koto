package util

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/coffeeinit/koto/internal/errs"
)

// TarDir writes every file and folder under srcDir into a tar stream.
func TarDir(w io.Writer, srcDir string) error {
	tw := tar.NewWriter(w)
	defer tw.Close()
	return filepath.WalkDir(srcDir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcDir, p)
		if err != nil || rel == "." {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = rel
		if d.IsDir() {
			hdr.Name += "/"
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if d.Type().IsRegular() {
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			defer f.Close()
			if _, err := io.Copy(tw, f); err != nil {
				return err
			}
		}
		return nil
	})
}

// tarPerm strips unix/Go file-type and setuid/setgid/sticky bits from
// a tar header mode; os.Root rejects anything beyond 0o777.
func tarPerm(mode int64) os.FileMode {
	if p := os.FileMode(mode).Perm(); p != 0 {
		return p
	}
	return 0o755
}

// ExtractTar safely unpacks a plain or gzip tar stream into dest.
func ExtractTar(r io.Reader, dest string) error {
	br := bufio.NewReader(r)
	magic, _ := br.Peek(4)

	var tr *tar.Reader

	switch {
	case len(magic) >= 2 && magic[0] == 0x1f && magic[1] == 0x8b:
		gz, err := gzip.NewReader(br)
		if err != nil {
			return errs.Fail(errs.ExitFailed, "gzip: %v", err)
		}
		defer gz.Close()
		tr = tar.NewReader(gz)

	case len(magic) >= 4 &&
		magic[0] == 0x28 && magic[1] == 0xb5 &&
		magic[2] == 0x2f && magic[3] == 0xfd:
		return errs.Fail(errs.ExitFailed, "zstd tarball not supported here; decompress it first")

	default:
		tr = tar.NewReader(br)
	}

	root, err := os.OpenRoot(dest)
	if err != nil {
		return fmt.Errorf("open extraction root: %w", err)
	}
	defer root.Close()

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read archive: %w", err)
		}

		name, err := SafeArchivePath(hdr.Name)
		if err != nil {
			return err
		}
		if name == "." {
			continue
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if rname, rerr := ResolveInRoot(root, name, true); rerr == nil {
				name = rname
			}
			if err := root.MkdirAll(name, tarPerm(hdr.Mode)); err != nil {
				return fmt.Errorf("create directory %s: %w", name, err)
			}

		case tar.TypeReg, tar.TypeRegA:
			if rname, rerr := EnsureParentInRoot(root, name); rerr != nil {
				return fmt.Errorf("create parent for %s: %w", name, rerr)
			} else {
				name = rname
			}

			if info, lerr := root.Lstat(name); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
				_ = root.RemoveAll(name)
			}
			f, err := root.OpenFile(
				name,
				os.O_CREATE|os.O_WRONLY|os.O_TRUNC,
				tarPerm(hdr.Mode),
			)
			if err != nil {
				return fmt.Errorf("create file %s: %w", name, err)
			}

			_, copyErr := io.Copy(f, tr)
			closeErr := f.Close()

			if copyErr != nil {
				return fmt.Errorf("write file %s: %w", name, copyErr)
			}
			if closeErr != nil {
				return fmt.Errorf("close file %s: %w", name, closeErr)
			}

		case tar.TypeSymlink:
			if rname, rerr := EnsureParentInRoot(root, name); rerr != nil {
				return fmt.Errorf("create symlink parent %s: %w", name, rerr)
			} else {
				name = rname
			}
			if err := root.RemoveAll(name); err != nil {
				return fmt.Errorf("replace symlink %s: %w", name, err)
			}
			if err := root.Symlink(hdr.Linkname, name); err != nil {
				return fmt.Errorf("create symlink %s: %w", name, err)
			}

		case tar.TypeLink:
			target, err := SafeArchivePath(hdr.Linkname)
			if err != nil || target == "." {
				return fmt.Errorf("unsafe hard-link target %q", hdr.Linkname)
			}

			if rtarget, rerr := ResolveInRoot(root, target, true); rerr == nil {
				target = rtarget
			}
			info, err := root.Stat(target)
			if err != nil {
				return fmt.Errorf("hard-link target %s: %w", target, err)
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("hard-link target is not a regular file: %s", target)
			}

			if rname, rerr := EnsureParentInRoot(root, name); rerr != nil {
				return rerr
			} else {
				name = rname
			}
			if err := root.RemoveAll(name); err != nil {
				return err
			}
			if err := root.Link(target, name); err != nil {
				return fmt.Errorf("create hard link %s: %w", name, err)
			}

		default:
			return fmt.Errorf("unsupported tar entry type %d for %s", hdr.Typeflag, name)
		}
	}
}

// TarAddFile adds one file from disk to a tar writer under name.
func TarAddFile(tw *tar.Writer, name, path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	hdr, err := tar.FileInfoHeader(st, "")
	if err != nil {
		return err
	}
	hdr.Name = name
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(tw, f)
	return err
}

// TarAddBytes adds in-memory data to a tar writer under name.
func TarAddBytes(tw *tar.Writer, name string, data []byte) error {
	if err := tw.WriteHeader(&tar.Header{
		Name: name, Mode: 0o600, Size: int64(len(data)), Typeflag: tar.TypeReg,
	}); err != nil {
		return err
	}
	_, err := tw.Write(data)
	return err
}
