package util

import (
	"fmt"
	"path"
	"strings"
)

// SafeArchivePath validates an untrusted tar entry name.
// It returns a clean path relative to the extraction root.
func SafeArchivePath(name string) (string, error) {
	if name == "" || strings.ContainsRune(name, '\x00') {
		return "", fmt.Errorf("invalid empty or null archive path")
	}

	if strings.HasPrefix(name, "/") {
		return "", fmt.Errorf("absolute archive path refused: %q", name)
	}

	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return "", fmt.Errorf("parent traversal refused: %q", name)
		}
	}

	clean := path.Clean(name)
	if clean == "." || clean == "" {
		return ".", nil
	}

	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("unsafe archive path: %q", name)
	}

	return clean, nil
}
