package image

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Base image already providing composer: no cache lookup needed.
func TestEnsureComposerSkipsWhenPresent(t *testing.T) {
	root := t.TempDir()
	dst := filepath.Join(root, "usr", "local", "bin", "composer")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ensureComposer(root, nil); err != nil {
		t.Fatal(err)
	}
}

// Missing phar: plain error, koto never downloads toolchains.
func TestComposerMissingCachePlainError(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	_, err := cachedComposerPhar()
	if err == nil || !strings.Contains(err.Error(), "never downloads") {
		t.Fatalf("expected plain no-download error, got %v", err)
	}
}
