package guestagent

import (
	"encoding/base64"
	"github.com/coffeeinit/koto/internal/cli"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/coffeeinit/koto/internal/agentproto"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
)

// CmdCP implements koto cp SRC DST. The guest side is NAME:/path.
func CmdCP(rest []string) error {
	args, err := parseArgs(rest)
	if err != nil {
		return err
	}
	srcName, srcPath, srcGuest := splitSide(args[0])
	dstName, dstPath, dstGuest := splitSide(args[1])
	if srcGuest == dstGuest {
		return errs.Fail(errs.ExitUsage, "exactly one side must be a guest path NAME:/path")
	}
	if srcGuest {
		return copyOut(srcName, srcPath, dstPath)
	}
	return copyIn(dstName, dstPath, srcPath)
}

func parseArgs(rest []string) ([]string, error) {
	if len(rest) != 2 {
		return nil, errs.Fail(errs.ExitUsage, cli.UsageCp)
	}
	return rest, nil
}

func splitSide(s string) (string, string, bool) {
	i := strings.Index(s, ":")
	if i <= 0 {
		return "", s, false
	}
	name, path := s[:i], s[i+1:]
	if !strings.HasPrefix(path, "/") {
		return "", s, false
	}
	return name, path, true
}

// copyOut streams a guest path to a host path.
func copyOut(name, guestPath, hostPath string) error {
	v, err := vm.Load(name)
	if err != nil {
		return err
	}
	c, err := Dial(v)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.Send(agentproto.Msg{Op: "cp-out", Path: guestPath}); err != nil {
		return errs.Fail(errs.ExitFailed, "cp: %v", err)
	}
	tmp, err := os.CreateTemp("", "koto-cp-out-*.tar")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	for {
		m, err := c.Recv()
		if err != nil {
			return errs.Fail(errs.ExitFailed, "cp: stream ended: %v", err)
		}
		switch m.Type {
		case "data":
			data, err := base64.StdEncoding.DecodeString(m.Data)
			if err != nil {
				return errs.Fail(errs.ExitFailed, "cp: invalid agent data: %v", err)
			}
			if _, err := tmp.Write(data); err != nil {
				return err
			}
		case "eof":
			if _, err := tmp.Seek(0, 0); err != nil {
				return err
			}
			return extractTo(tmp, hostPath)
		case "error":
			return errs.Fail(errs.ExitFailed, "guest: %s", m.Message)
		default:
			return errs.Fail(errs.ExitFailed, "cp: unexpected agent message type %q", m.Type)
		}
	}
}

// copyIn streams a host path to a guest path.
func copyIn(name, guestPath, hostPath string) error {
	v, err := vm.Load(name)
	if err != nil {
		return err
	}
	tmp, err := tarSourceFile(hostPath)
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	c, err := Dial(v)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.Send(agentproto.Msg{Op: "cp-in", Path: guestPath}); err != nil {
		return errs.Fail(errs.ExitFailed, "cp: %v", err)
	}
	chunk := make([]byte, 256*1024)
	for {
		n, rerr := tmp.Read(chunk)
		if n > 0 {
			if err := c.Send(agentproto.Msg{Type: "data", Data: base64.StdEncoding.EncodeToString(chunk[:n])}); err != nil {
				return errs.Fail(errs.ExitFailed, "cp: %v", err)
			}
		}
		if rerr != nil {
			break
		}
	}
	if err := c.Send(agentproto.Msg{Type: "eof"}); err != nil {
		return errs.Fail(errs.ExitFailed, "cp: %v", err)
	}
	m, err := c.Recv()
	if err != nil {
		return errs.Fail(errs.ExitFailed, "cp: %v", err)
	}
	if m.Type == "error" {
		return errs.Fail(errs.ExitFailed, "guest: %s", m.Message)
	}
	if m.Type != "eof" && m.Type != "ok" && m.Type != "" {
		return errs.Fail(errs.ExitFailed, "cp: unexpected agent message type %q", m.Type)
	}
	return nil
}

// tarSourceFile packs a host file/folder into a temp tar file (streamed,
// never fully buffered in memory).
func tarSourceFile(src string) (*os.File, error) {
	st, err := os.Stat(src)
	if err != nil {
		return nil, errs.Fail(errs.ExitUsage, "cp: %v", err)
	}
	tmp, err := os.CreateTemp("", "koto-cp-in-*.tar")
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*os.File, error) {
		tmp.Close()
		os.Remove(tmp.Name())
		return nil, err
	}
	if st.IsDir() {
		if err := util.TarDir(tmp, src); err != nil {
			return fail(errs.Fail(errs.ExitFailed, "cp: %v", err))
		}
	} else {
		dir, err := os.MkdirTemp("", "koto-cp-")
		if err != nil {
			return fail(err)
		}
		defer os.RemoveAll(dir)
		if err := util.CopyFile(src, filepath.Join(dir, filepath.Base(src)), st.Mode().Perm()); err != nil {
			return fail(errs.Fail(errs.ExitFailed, "cp: %v", err))
		}
		if err := util.TarDir(tmp, dir); err != nil {
			return fail(errs.Fail(errs.ExitFailed, "cp: %v", err))
		}
	}
	if _, err := tmp.Seek(0, 0); err != nil {
		return fail(err)
	}
	return tmp, nil
}

// extractTo unpacks cp-out data. A directory destination (existing, or
// written with a trailing slash) receives the files under their guest
// names. Any other destination is the new name of the single copied file
// or folder, so `koto cp vm:/etc/hosts ./myhosts` creates ./myhosts, not
// ./hosts. A multi-entry archive needs a directory destination.
func extractTo(data io.ReadSeeker, dst string) error {
	if st, err := os.Stat(dst); (err == nil && st.IsDir()) || strings.HasSuffix(dst, "/") {
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return errs.Fail(errs.ExitFailed, "cp: %v", err)
		}
		return util.ExtractTar(data, dst)
	}
	parent := filepath.Dir(dst)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return errs.Fail(errs.ExitFailed, "cp: %v", err)
	}
	tmp, err := os.MkdirTemp(parent, ".koto-cp-")
	if err != nil {
		return errs.Fail(errs.ExitFailed, "cp: %v", err)
	}
	defer os.RemoveAll(tmp)
	if _, err := data.Seek(0, 0); err != nil {
		return err
	}
	if err := util.ExtractTar(data, tmp); err != nil {
		return err
	}
	entries, err := os.ReadDir(tmp)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "cp: %v", err)
	}
	if len(entries) != 1 {
		return errs.Fail(errs.ExitUsage, "cp: destination %q is not a directory but the guest path holds %d entries; use a directory destination (trailing /)", dst, len(entries))
	}
	src := filepath.Join(tmp, entries[0].Name())
	if err := os.RemoveAll(dst); err != nil {
		return errs.Fail(errs.ExitFailed, "cp: %v", err)
	}
	if err := os.Rename(src, dst); err != nil {
		return errs.Fail(errs.ExitFailed, "cp: %v", err)
	}
	return nil
}
