package util

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ResolveInRoot resolves symlink components of rel inside root the way
// the guest would see them: an absolute link target (bin -> /usr/bin,
// common in usrmerged images like php:alpine) is re-rooted, a relative
// target is resolved against its parent, and ".." may never climb above
// the root. os.Root alone rejects traversing an absolute symlink
// ("path escapes from parent"), which broke pulling such images when a
// later layer wrote bin/tar through the bin symlink.
//
// followFinal also resolves the last component when it is a symlink
// (directory entries); otherwise only parents are resolved and the
// final name is appended verbatim (file/symlink creation).
// Non-existent components are appended unresolved: nothing below a
// missing directory can be a symlink yet.
func ResolveInRoot(root *os.Root, rel string, followFinal bool) (string, error) {
	rel = filepath.Clean(rel)
	if rel == "." {
		return ".", nil
	}
	queue := strings.Split(rel, string(filepath.Separator))
	var cur []string
	for hops := 0; len(queue) > 0; {
		comp := queue[0]
		queue = queue[1:]
		switch comp {
		case "", ".":
			continue
		case "..":
			if len(cur) == 0 {
				return "", fmt.Errorf("path %s escapes root", rel)
			}
			cur = cur[:len(cur)-1]
			continue
		}
		candidate := filepath.Join(append(append([]string{}, cur...), comp)...)
		isFinal := len(queue) == 0
		info, err := root.Lstat(candidate)
		if err != nil {
			if os.IsNotExist(err) {
				cur = append(cur, comp)
				cur = append(cur, queue...)
				queue = nil
				break
			}
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 && (!isFinal || followFinal) {
			hops++
			if hops > 40 {
				return "", fmt.Errorf("too many symlink levels resolving %s", rel)
			}
			target, err := root.Readlink(candidate)
			if err != nil {
				return "", err
			}
			if filepath.IsAbs(target) {
				cur = nil // re-root: /usr/bin means <root>/usr/bin
			}
			parts := strings.Split(filepath.Clean(target), string(filepath.Separator))
			queue = append(parts, queue...)
			continue
		}
		cur = append(cur, comp)
	}
	if len(cur) == 0 {
		return ".", nil
	}
	return filepath.Join(cur...), nil
}

// EnsureParentInRoot resolves rel's parent through symlinks, creates
// it, and returns the resolved path for rel itself.
func EnsureParentInRoot(root *os.Root, rel string) (string, error) {
	resolved, err := ResolveInRoot(root, rel, false)
	if err != nil {
		return "", err
	}
	if dir := filepath.Dir(resolved); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
	}
	return resolved, nil
}
