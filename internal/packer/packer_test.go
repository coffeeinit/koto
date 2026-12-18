package packer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseRailpackPlanArrayAndMap(t *testing.T) {
	p, err := Parse([]byte(`{"steps":[{"name":"build","inputs":[{"local":true}],"commands":["make"],"secrets":["TOKEN"]}],"deploy":{"inputs":[{"step":"build"}],"startCommand":"./app","variables":{"PORT":"8080"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if p.Deploy.StartCommand != "./app" || p.NeedsExternal() == "" {
		t.Fatalf("plan %+v", p)
	}
	p2, err := Parse([]byte(`{"steps":{"install":{"commands":["npm install"]}},"deploy":{"startCommand":"node ."}}`))
	if err != nil || len(p2.Steps) != 1 || p2.Steps[0].Name != "install" {
		t.Fatalf("map plan %+v %v", p2, err)
	}
	for _, bad := range []string{
		`{"steps":[]}`,
		`{"steps":[{"name":"a","inputs":[{"step":"nope"}]}]}`,
		`{"steps":[{"name":"a","commands":[{"bogus":1}]}]}`,
		`{"steps":[{"name":"a"}],"secrets":["bad=value"]}`,
		`not json`,
	} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Fatalf("bad plan accepted: %s", bad)
		}
	}
}

func TestDetectProviders(t *testing.T) {
	cases := map[string]string{"package.json": "js", "composer.json": "php", "requirements.txt": "python"}
	for file, want := range cases {
		dir := t.TempDir()
		body := "{}"
		if file == "package.json" {
			body = `{"scripts":{"start":"node s.js","build":"tsc"}}`
		}
		_ = os.WriteFile(filepath.Join(dir, file), []byte(body), 0o644)
		p := Detect(dir)
		if p == nil || p.Provider != want || p.Deploy.StartCommand == "" {
			t.Fatalf("%s -> %+v", file, p)
		}
		if err := p.Validate(); err != nil {
			t.Fatal(err)
		}
	}
	if Detect(t.TempDir()) != nil {
		t.Fatal("empty dir detected")
	}
}

func TestCacheKeyAndStore(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "index.html"), []byte("hi"), 0o644)
	p := &Plan{Provider: "static", Steps: []Step{{Name: "site", Inputs: []Input{{Local: true}}}}, Deploy: Deploy{Inputs: []Input{{Step: "site"}}, StartCommand: "serve"}}
	k1, err := CacheKey(p, dir)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "index.html"), []byte("changed"), 0o644)
	k2, _ := CacheKey(p, dir)
	if k1 == k2 {
		t.Fatal("cache key ignores content")
	}
	blobs := t.TempDir()
	if err := CacheStore(blobs, CacheRecord{Key: k1, Provider: "js", Image: "x:latest"}); err != nil {
		t.Fatal(err)
	}
	rec, ok := CacheLookup(blobs, k1)
	if !ok || rec.Image != "x:latest" {
		t.Fatalf("lookup %+v %v", rec, ok)
	}
}

func TestExecuteNativeStaticDirectRootfs(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "index.html"), []byte("<h1>hi</h1>"), 0o644)
	p, err := Parse([]byte(`{"steps":[{"name":"site","inputs":[{"local":true}],"commands":[{"file":{"path":"/usr/local/bin/serve","contents":"#!/bin/sh\n","mode":493}}]}],"deploy":{"inputs":[{"step":"site"}],"startCommand":"/usr/local/bin/serve"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if p.NeedsExternal() != "" {
		t.Fatalf("copy/file plan needs external: %s", p.NeedsExternal())
	}
	out := filepath.Join(t.TempDir(), "rootfs")
	if err := ExecuteNative(p, dir, t.TempDir(), out); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(out, "index.html")); err != nil || !strings.Contains(string(b), "hi") {
		t.Fatalf("rootfs index %v %s", err, b)
	}
	if _, err := os.Stat(filepath.Join(out, "usr/local/bin/serve")); err != nil {
		t.Fatal(err)
	}
}

func TestDetectJSReactLockfilesAndPHP(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"dependencies":{"react":"18"},"scripts":{"build":"vite build"}}`), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "pnpm-lock.yaml"), []byte("x"), 0o644)
	p := Detect(dir)
	if p.Provider != "react" || !strings.Contains(p.Steps[0].Commands[0].Cmd, "pnpm install") || len(p.Steps) != 2 {
		t.Fatalf("react plan %+v", p)
	}
	// Build script present: devDependencies (vite) must be installed,
	// not production-only (tensemi: vite: not found, exit 127).
	if strings.Contains(p.Steps[0].Commands[0].Cmd, "--prod") || strings.Contains(p.Steps[0].Commands[0].Cmd, "--omit=dev") {
		t.Fatalf("react plan %+v", p)
	}
	dir2 := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir2, "composer.json"), []byte(`{}`), 0o644)
	_ = os.WriteFile(filepath.Join(dir2, "artisan"), []byte("x"), 0o644)
	p = Detect(dir2)
	if p.Provider != "laravel" || !strings.Contains(p.Deploy.StartCommand, "artisan serve") {
		t.Fatalf("laravel plan %+v", p)
	}
	// go/rust fall back (nil)
	dir3 := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir3, "go.mod"), []byte("module x"), 0o644)
	if Detect(dir3) != nil {
		t.Fatal("go should fall back to external/koto.yml")
	}
}
