package guestagent

import (
	"bytes"
	"encoding/base64"
	"github.com/coffeeinit/koto/internal/cli"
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
	var buf bytes.Buffer
	for {
		m, err := c.Recv()
		if err != nil {
			return errs.Fail(errs.ExitFailed, "cp: stream ended: %v", err)
		}
		switch m.Type {
		case "data":
			data, _ := base64.StdEncoding.DecodeString(m.Data)
			buf.Write(data)
		case "eof":
			return extractTo(buf.Bytes(), hostPath)
		case "error":
			return errs.Fail(errs.ExitFailed, "guest: %s", m.Message)
		}
	}
}

// copyIn streams a host path to a guest path.
func copyIn(name, guestPath, hostPath string) error {
	v, err := vm.Load(name)
	if err != nil {
		return err
	}
	buf, err := tarSource(hostPath)
	if err != nil {
		return err
	}
	c, err := Dial(v)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.Send(agentproto.Msg{Op: "cp-in", Path: guestPath}); err != nil {
		return errs.Fail(errs.ExitFailed, "cp: %v", err)
	}
	data := buf.Bytes()
	for len(data) > 0 {
		n := 256 * 1024
		if n > len(data) {
			n = len(data)
		}
		if err := c.Send(agentproto.Msg{Type: "data", Data: base64.StdEncoding.EncodeToString(data[:n])}); err != nil {
			return errs.Fail(errs.ExitFailed, "cp: %v", err)
		}
		data = data[n:]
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
	return nil
}

// tarSource packs a host file or folder into a tar stream.
func tarSource(src string) (*bytes.Buffer, error) {
	st, err := os.Stat(src)
	if err != nil {
		return nil, errs.Fail(errs.ExitUsage, "cp: %v", err)
	}
	buf := &bytes.Buffer{}
	if st.IsDir() {
		if err := util.TarDir(buf, src); err != nil {
			return nil, errs.Fail(errs.ExitFailed, "cp: %v", err)
		}
		return buf, nil
	}
	// A single file is packed under its base name.
	f, err := os.Open(src)
	if err != nil {
		return nil, errs.Fail(errs.ExitUsage, "cp: %v", err)
	}
	defer f.Close()
	tmp, err := os.MkdirTemp("", "koto-cp-")
	if err != nil {
		return nil, errs.Fail(errs.ExitFailed, "cp: %v", err)
	}
	defer os.RemoveAll(tmp)
	if err := util.CopyFile(src, filepath.Join(tmp, filepath.Base(src)), st.Mode().Perm()); err != nil {
		return nil, errs.Fail(errs.ExitFailed, "cp: %v", err)
	}
	if err := util.TarDir(buf, tmp); err != nil {
		return nil, errs.Fail(errs.ExitFailed, "cp: %v", err)
	}
	return buf, nil
}

// extractTo unpacks cp-out data. A directory destination gets the files;
// a file destination gets the single file.
func extractTo(data []byte, dst string) error {
	st, err := os.Stat(dst)
	if (err == nil && st.IsDir()) || strings.HasSuffix(dst, "/") {
		return util.ExtractTar(bytes.NewReader(data), dst)
	}
	return util.ExtractTar(bytes.NewReader(data), filepath.Dir(dst))
}
