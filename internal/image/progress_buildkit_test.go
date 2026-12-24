package image

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBuildKitStyleLines(t *testing.T) {
	if got := buildHeaderLine(13900*time.Millisecond, 8, 15); got != "[+] Building 13.9s (8/15)" {
		t.Fatalf("header %q", got)
	}
	if got := internalLine("load build definition from koto.yml", 0); got != "=> [internal] load build definition from koto.yml 0.0s" {
		t.Fatalf("internal %q", got)
	}
	if got := stageStepLine(2, 7, "RUN apk add --no-cache curl", 9200*time.Millisecond, false); got != "=> [stage-0 2/7] RUN apk add --no-cache curl 9.2s" {
		t.Fatalf("step %q", got)
	}
	// CACHED only when the caller proved reuse (local base image);
	// a normal RUN/COPY step never renders CACHED.
	if got := stageStepLine(1, 7, "FROM alpine:3.20", 0, true); got != "=> CACHED FROM alpine:3.20 0.0s" {
		t.Fatalf("cached %q", got)
	}
	if strings.Contains(stageStepLine(3, 7, "COPY app /app", time.Second, false), "CACHED") {
		t.Fatal("COPY step must never be CACHED (no step cache)")
	}
}

func TestFormatElapsedAndTransferSize(t *testing.T) {
	cases := map[time.Duration]string{0: "0.0s", 1300 * time.Millisecond: "1.3s", 65 * time.Second: "1m05s"}
	for d, want := range cases {
		if got := formatElapsed(d); got != want {
			t.Fatalf("formatElapsed(%v)=%q want %q", d, got, want)
		}
	}
	sizes := map[int64]string{2: "2B", 854: "854B", 5240000: "5.24MB", 50000000: "50.00MB", 1500: "1.50kB"}
	for n, want := range sizes {
		if got := formatTransferSize(n); got != want {
			t.Fatalf("formatTransferSize(%d)=%q want %q", n, got, want)
		}
	}
}

func TestBuildProgressPlainNoANSI(t *testing.T) {
	var buf bytes.Buffer
	rep := &progressReporter{w: &buf, event: "build", image: "app:latest"}
	rep.beginBuild(5)
	rep.internal("load build definition from koto.yml", 0)
	rep.internal("transferring koto.yml: 854B", 0)
	rep.buildStep(1, 2, "FROM scratch", 0, false)
	rep.plain("export", "exporting to image (ext4, 1.0GB)", 0)
	rep.plain("export", "naming to app:latest (abc123)", 0)
	rep.finishBuild()
	out := buf.String()
	if strings.Contains(out, "\x1b") {
		t.Fatalf("plain progress must contain no ANSI codes:\n%q", out)
	}
	for _, want := range []string{"[+] Building 0.0s (0/5)", "=> [internal] load build definition from koto.yml",
		"=> transferring", "=> [stage-0 1/2] FROM scratch", "=> exporting to image", "=> naming to app:latest"} {
		// transferring line is an [internal] line in real builds
		if want == "=> transferring" {
			want = "transferring koto.yml: 854B"
		}
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func TestLinePrefixWriter(t *testing.T) {
	var buf bytes.Buffer
	w := newLinePrefixWriter(&buf)
	_, _ = w.Write([]byte("Hit:1 http://dl-cdn.alpinelinux.org alpine InRelease\npartial"))
	_, _ = w.Write([]byte(" line\nlast-no-newline"))
	w.Flush()
	want := "=> # Hit:1 http://dl-cdn.alpinelinux.org alpine InRelease\n=> # partial line\n=> # last-no-newline\n"
	if buf.String() != want {
		t.Fatalf("prefix writer:\ngot  %q\nwant %q", buf.String(), want)
	}
}

func TestCopySourceInContextEscapes(t *testing.T) {
	base := t.TempDir()
	ctx := filepath.Join(base, "app")
	evil := filepath.Join(base, "app-evil")
	if err := os.MkdirAll(ctx, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(evil, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ctx, "ok.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(evil, "secret.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := copySourceInContext(ctx, "ok.txt"); err != nil {
		t.Fatalf("inside context rejected: %v", err)
	}
	// Prefix bug: /x/app must not admit /x/app-evil.
	if _, err := copySourceInContext(ctx, "../app-evil/secret.txt"); err == nil {
		t.Fatal("prefix escape ../app-evil accepted")
	}
	if _, err := copySourceInContext(ctx, "../../etc/passwd"); err == nil {
		t.Fatal("../ escape accepted")
	}
	// Symlink inside context pointing outside.
	if err := os.Symlink(filepath.Join(evil, "secret.txt"), filepath.Join(ctx, "link.txt")); err == nil {
		if _, err := copySourceInContext(ctx, "link.txt"); err == nil {
			t.Fatal("symlink escape accepted")
		}
	}
}

func TestBuilderBaseImageFrameworkProviders(t *testing.T) {
	want := map[string]string{
		"js": "node:22-alpine", "react": "node:22-alpine",
		"php": "php:8.3-cli-alpine", "laravel": "php:8.3-cli-alpine",
		"python": "python:3.12-alpine", "django": "python:3.12-alpine",
		"flask": "python:3.12-alpine", "fastapi": "python:3.12-alpine",
	}
	for provider, base := range want {
		if got := builderBaseImage(provider); got != base {
			t.Fatalf("builderBaseImage(%q)=%q want %q", provider, got, base)
		}
	}
}

func TestBuildUnknownStepAndInvalidSizeError(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	ctx := t.TempDir()
	yml := "name: app\nfrom: scratch\nformat: ext4\nsteps:\n  - \"BOGUS frobnicate\"\ncmd: [\"/bin/sh\"]\n"
	if err := os.WriteFile(filepath.Join(ctx, "koto.yml"), []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := captureStdout(t, func() error {
		return Build([]string{"-f", filepath.Join(ctx, "koto.yml"), "-t", "app:latest", ctx})
	})
	if err == nil || !strings.Contains(err.Error(), "unknown build step") {
		t.Fatalf("unknown step must error, got err=%v out=%s", err, out)
	}
	// Invalid size: previously silently ignored.
	yml = "koto: 1\nimages:\n  app:\n    from: scratch\n    size: bogus\n"
	if err := os.WriteFile(filepath.Join(ctx, "koto.yml"), []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = captureStdout(t, func() error {
		return Build([]string{"-f", filepath.Join(ctx, "koto.yml"), "-t", "app:latest", ctx})
	})
	if err == nil || !strings.Contains(err.Error(), "invalid size") {
		t.Fatalf("invalid size must error, got %v", err)
	}
}

func TestBuildTagRenamesSingleImage(t *testing.T) {
	if _, err := exec.LookPath("mksquashfs"); err != nil {
		t.Skip("mksquashfs not installed")
	}
	t.Setenv("KOTO_HOME", t.TempDir())
	ctx := t.TempDir()
	yml := "name: hello\ntag: v1\nfrom: scratch\nformat: squashfs\ncmd: [\"/bin/sh\"]\n"
	if err := os.WriteFile(filepath.Join(ctx, "koto.yml"), []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := captureStdout(t, func() error {
		return Build([]string{"-f", filepath.Join(ctx, "koto.yml"), "-t", "renamed:v9", ctx})
	})
	if err != nil {
		t.Fatalf("build -t renamed:v9 (single image): %v\n%s", err, out)
	}
	if !strings.Contains(out, "naming to renamed:v9") {
		t.Fatalf("output missing naming line:\n%s", out)
	}
	if _, err := ResolveImage("renamed:v9"); err != nil {
		t.Fatalf("renamed image not in store: %v", err)
	}
}

func TestDistrolessAliasAndValidation(t *testing.T) {
	if got := ResolveDistrolessRef("distroless/static"); got != "gcr.io/distroless/static-debian12:nonroot" {
		t.Fatalf("alias %q", got)
	}
	if got := ResolveDistrolessRef("distroless/python3:debug"); got != "gcr.io/distroless/python3-debian12:debug-nonroot" {
		t.Fatalf("debug alias %q", got)
	}
	if !IsDistrolessRef("gcr.io/distroless/cc-debian12:nonroot") || IsDistrolessRef("alpine:3.20") {
		t.Fatal("IsDistrolessRef wrong")
	}
	ctx := t.TempDir()
	yml := "name: app\nfrom: distroless/static\npackages: [curl]\ncmd: [\"/app\"]\n"
	if err := os.WriteFile(filepath.Join(ctx, "koto.yml"), []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKotoYML(filepath.Join(ctx, "koto.yml")); err == nil ||
		!strings.Contains(err.Error(), "no shell/apk") {
		t.Fatalf("distroless packages must error clearly, got %v", err)
	}
}

func TestFirewallYMLAndAIAgentProfile(t *testing.T) {
	ctx := t.TempDir()
	yml := "name: agent\nfrom: distroless/static\ncmd: [\"/app\"]\nprofile: ai-agent\nnetworking:\n  mode: allowlist\n  allow_out:\n    - \"api.openai.com:443\"\n    - \"https://api.anthropic.com/v1\"\n  allow_in:\n    - \"10.0.0.0/8:8080\"\n"
	if err := os.WriteFile(filepath.Join(ctx, "koto.yml"), []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	y, err := LoadKotoYML(filepath.Join(ctx, "koto.yml"))
	if err != nil {
		t.Fatal(err)
	}
	dr := y.DefaultRun
	if dr.Egress != "restricted" || len(dr.EgressAllow) != 2 || len(dr.InboundAllow) != 1 ||
		dr.Profile != "ai-agent" || dr.TTL != "30m" || dr.Seccomp != "advanced" {
		t.Fatalf("default run %+v", dr)
	}
	// Bad allow entry + ai-agent with ports both rejected.
	for _, bad := range []string{
		"name: a\nfrom: scratch\nnetworking:\n  mode: allowlist\n  allow_out: [\"not a domain\"]\n",
		"name: a\nfrom: scratch\nprofile: ai-agent\nports: [\"8080:80\"]\n",
	} {
		if err := os.WriteFile(filepath.Join(ctx, "koto.yml"), []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadKotoYML(filepath.Join(ctx, "koto.yml")); err == nil {
			t.Fatalf("bad yml accepted:\n%s", bad)
		}
	}
	// Backward compat: old egress fields still parse.
	yml = "name: a\nfrom: alpine:3.20\nnetworking:\n  mode: allow-all\n"
	if err := os.WriteFile(filepath.Join(ctx, "koto.yml"), []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	y, err = LoadKotoYML(filepath.Join(ctx, "koto.yml"))
	if err != nil || y.DefaultRun.Egress != "nat" {
		t.Fatalf("legacy egress nat: %v %+v", err, y.DefaultRun)
	}
}
