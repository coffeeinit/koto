package image

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKotoIgnoreCopy(t *testing.T) {
	ctx := t.TempDir()
	for p, body := range map[string]string{
		".kotoignore":    "node_modules/\n*.log\nsecret.txt\n",
		"app/main.go":    "package main",
		"app/debug.log":  "x",
		"secret.txt":     "x",
		"node_modules/a": "x",
		".git/config":    "x",
	} {
		full := filepath.Join(ctx, p)
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dst := filepath.Join(t.TempDir(), "out")
	if err := copyContextDir(ctx, ctx, dst, loadKotoIgnore(ctx)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "app/main.go")); err != nil {
		t.Fatal("kept file missing")
	}
	for _, gone := range []string{"app/debug.log", "secret.txt", "node_modules", ".git"} {
		if _, err := os.Stat(filepath.Join(dst, gone)); !os.IsNotExist(err) {
			t.Fatalf("%s should be ignored", gone)
		}
	}
}

func TestGitContextAtRefAndRedaction(t *testing.T) {
	spec, ok := ParseGitContextSpec("github.com/coffeeinit/koto@v1.0.0#services/api")
	if !ok || spec.Ref != "v1.0.0" || spec.Subdir != "services/api" ||
		spec.RepoURL != "https://github.com/coffeeinit/koto" {
		t.Fatalf("bad @ref parse %+v ok=%v", spec, ok)
	}
	spec, ok = ParseGitContextSpec("https://github.com/coffeeinit/koto#main:api")
	if !ok || spec.Ref != "main" || spec.Subdir != "api" {
		t.Fatalf("bad #ref parse %+v", spec)
	}
	if got := redactGitURL("https://user:token123@github.com/o/r.git"); strings.Contains(got, "token123") {
		t.Fatalf("credentials leaked: %s", got)
	}
}
