package image

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// Base image already providing composer: no download attempted.
func TestEnsureComposerSkipsWhenPresent(t *testing.T) {
	root := t.TempDir()
	dst := filepath.Join(root, "usr", "local", "bin", "composer")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := composerURL
	composerURL = "http://127.0.0.1:1/never"
	defer func() { composerURL = old }()
	if err := ensureComposer(root, nil); err != nil {
		t.Fatal(err)
	}
}

// A phar whose sha256 does not match the pin is refused, never installed.
func TestComposerDownloadRejectsBadHash(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not composer"))
	}))
	defer srv.Close()
	old := composerURL
	composerURL = srv.URL + "/composer.phar"
	defer func() { composerURL = old }()
	if _, err := cachedComposerPhar(nil); err == nil {
		t.Fatal("expected sha256 mismatch error")
	}
}
