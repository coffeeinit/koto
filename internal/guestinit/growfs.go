package guestinit

import (
	"fmt"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"syscall"
)

// growFS grows the filesystem on a guest device/mountpoint using the
// tools present in the image (resize2fs for ext4, xfs_growfs for XFS).
func growFS(path string) error {
	if path == "" {
		return fmt.Errorf("grow-fs: device or mountpoint required")
	}
	for _, attempt := range [][]string{
		{"resize2fs", path},
		{"xfs_growfs", path},
		{"btrfs", "filesystem", "resize", "max", path},
	} {
		bin, err := exec.LookPath(attempt[0])
		if err != nil {
			continue
		}
		out, err := exec.Command(bin, attempt[1:]...).CombinedOutput()
		if err == nil {
			return nil
		}
		_ = out
	}
	return fmt.Errorf("grow-fs %s: no working resize tool (resize2fs/xfs_growfs/btrfs) in guest image", path)
}

// setCmdUser runs cmd as a named or numeric guest user.
func setCmdUser(cmd *exec.Cmd, name string) error {
	uid, gid := -1, -1
	if n, err := strconv.Atoi(name); err == nil {
		uid, gid = n, n
	} else if u, err := user.Lookup(name); err == nil {
		uid, _ = strconv.Atoi(u.Uid)
		gid, _ = strconv.Atoi(u.Gid)
	} else {
		return fmt.Errorf("unknown guest user %q", name)
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Credential = &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}
	cmd.Env = append(cmd.Env, "USER="+strings.TrimSpace(name))
	return nil
}
