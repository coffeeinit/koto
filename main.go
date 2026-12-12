//go:build linux

// koto — Docker-style commands for Firecracker microVMs.
// One binary, one machine, no cluster.
//
// This file implements the full "koto v1 command reference" surface:
//   - Commands marked "in koto" in the reference are implemented here.
//   - Commands marked "to add" exit 2 with a clear message (never a silent
//     success), as the reference requires.
//   - Post-v1 commands (node, context, project, ...) are named and exit 2.
//
// The same binary is the guest init: when argv[0] is "koto-init" it runs as
// PID 1 inside the microVM (mounts volumes, writes resolv.conf, starts the
// vsock agent on port 5000, then starts the workload).
//
// Build: CGO_ENABLED=0 go build -o koto main.go   (static, so it also runs
// inside the guest as /koto-init).
package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"text/tabwriter"
	"text/template"
	"time"
	"unsafe"
)

const kotoVersion = "0.1.0"

// Exit codes, per the v1 reference.
const (
	exitOK       = 0 // ok
	exitFailed   = 1 // failed
	exitUsage    = 2 // usage error, or not implemented
	exitNotFound = 3 // not found
	exitHost     = 4 // host problem: KVM, Firecracker or a missing tool
	exitBuild    = 5 // build failed
)

const (
	defaultNetworkName = "default"
	defaultSubnet      = "10.44.0.0/16"
	defaultGateway     = "10.44.0.1"
	defaultBridge      = "kotobr0"
	agentVsockPort     = 5000
	guestCID           = 3
)

// ---------------------------------------------------------------------------
// errors and logging

type exitError struct {
	code int
	msg  string
}

func (e exitError) Error() string {
	if e.msg != "" {
		return e.msg
	}
	return fmt.Sprintf("exit %d", e.code)
}

func fail(code int, format string, a ...any) error {
	return exitError{code: code, msg: fmt.Sprintf(format, a...)}
}

func notFound(kind, name string) error {
	return fail(exitNotFound, "%s %q not found", kind, name)
}

// notBuilt is the reference rule: "Not built yet -> exit 2 with a clear
// message, never a silent success."
func notBuilt(what, detail string) error {
	msg := what + " is not built yet (specified in the v1 reference; exit 2 by convention)."
	if detail != "" {
		msg += " " + detail
	}
	return exitError{code: exitUsage, msg: msg}
}

type helpError struct{ usage string }

func (h helpError) Error() string { return h.usage }

func logf(format string, a ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", a...)
}

func outf(format string, a ...any) {
	fmt.Fprintf(os.Stdout, format+"\n", a...)
}

// ---------------------------------------------------------------------------
// environment and state layout
//
// KOTO_HOME (default ~/.koto) holds:
//   images/<name>/<tag>/   image.json + rootfs.squashfs
//   vms/<name>/            vm.json, console.log, config.ext4, api.sock, ...
//   volumes/<name>.ext4
//   networks/<name>.json
//   kernels/<name>/        vmlinux + kernel.json
//   profiles/<name>.json
//   events.log, config.json, tokens.json

func home() string {
	if h := os.Getenv("KOTO_HOME"); h != "" {
		return h
	}
	return "/var/lib/koto"
}

// elevate re-runs koto as root through sudo, unless the command
// does not need root. sudo asks for your password once.
func elevate() {
	if os.Geteuid() == 0 || len(os.Args) < 2 {
		return
	}
	switch os.Args[1] {
	case "help", "--help", "-h", "version", "--version":
		return
	}
	sudoPath, err := exec.LookPath("sudo")
	if err != nil {
		logf("koto needs root for this command, and sudo was not found")
		os.Exit(exitHost)
	}
	args := append([]string{"sudo", "--preserve-env=KOTO_HOME,KOTO_KERNEL,KOTO_TOKEN,KOTO_REGISTRY", selfPath()}, os.Args[1:]...)
	if err := syscall.Exec(sudoPath, args, os.Environ()); err != nil {
		logf("cannot run sudo: %v", err)
		os.Exit(exitHost)
	}
}


func statePath(parts ...string) string {
	return filepath.Join(append([]string{home()}, parts...)...)
}

func ensureHome() error {
	for _, d := range []string{"images", "vms", "volumes", "networks", "kernels", "profiles", "tmp"} {
		if err := os.MkdirAll(statePath(d), 0o700); err != nil {
			return fail(exitFailed, "cannot create state dir: %v", err)
		}
	}
	_ = os.Chmod(home(), 0o700)
	return nil
}

type hostConfig struct {
	Kernel   string `json:"Kernel,omitempty"`
	Registry string `json:"Registry,omitempty"`
	Profile  string `json:"Profile,omitempty"`
	LogLevel string `json:"LogLevel,omitempty"`
}

func loadHostConfig() hostConfig {
	var c hostConfig
	_ = readJSON(statePath("config.json"), &c)
	return c
}

func saveHostConfig(c hostConfig) error {
	return writeJSON(statePath("config.json"), &c)
}

func kernelPath() string {
	if k := os.Getenv("KOTO_KERNEL"); k != "" {
		return k
	}
	if c := loadHostConfig(); c.Kernel != "" {
		return c.Kernel
	}
	return statePath("vmlinux")
}

func defaultRegistry() string {
	if r := os.Getenv("KOTO_REGISTRY"); r != "" {
		return r
	}
	return loadHostConfig().Registry
}

type registryToken struct {
	Username string `json:"Username"`
	Token    string `json:"Token"`
}

func loadTokens() map[string]registryToken {
	t := map[string]registryToken{}
	_ = readJSON(statePath("tokens.json"), &t)
	return t
}

func saveTokens(t map[string]registryToken) error {
	return writeJSON(statePath("tokens.json"), &t)
}

func registryCreds(host string) (string, string, bool) {
	if tok := os.Getenv("KOTO_TOKEN"); tok != "" {
		return "koto", tok, true
	}
	if t, ok := loadTokens()[host]; ok && t.Token != "" {
		u := t.Username
		if u == "" {
			u = "koto"
		}
		return u, t.Token, true
	}
	return "", "", false
}

// ---------------------------------------------------------------------------
// events

type kotoEvent struct {
	Time    string `json:"Time"`
	Type    string `json:"Type"`
	Object  string `json:"Object"`
	Action  string `json:"Action"`
	Message string `json:"Message,omitempty"`
}

func emitEvent(typ, object, action, msg string) {
	e := kotoEvent{Time: time.Now().UTC().Format(time.RFC3339Nano), Type: typ, Object: object, Action: action, Message: msg}
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	f, err := os.OpenFile(statePath("events.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

// ---------------------------------------------------------------------------
// small helpers

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

func dirSize(path string) int64 {
	var total int64
	_ = filepath.WalkDir(path, func(_ string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

func humanSize(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%dB", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit && exp < 4; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f%cB", float64(b)/float64(div), "KMGTPE"[exp])
}

var sizeRe = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?)\s*([a-zA-Z]*)$`)

// parseSize accepts 1g, 1GiB, 512m, 256MiB, 1024 (bytes), 1.5g.
func parseSize(s string) (int64, error) {
	m := sizeRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, fail(exitUsage, "invalid size %q (examples: 512m, 1g, 1GiB, 256MiB)", s)
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil || n <= 0 {
		return 0, fail(exitUsage, "invalid size %q", s)
	}
	mult := map[string]float64{
		"":  1,
		"b": 1,
		"k": 1 << 10, "kb": 1 << 10, "kib": 1 << 10,
		"m": 1 << 20, "mb": 1 << 20, "mib": 1 << 20,
		"g": 1 << 30, "gb": 1 << 30, "gib": 1 << 30,
		"t": 1 << 40, "tb": 1 << 40, "tib": 1 << 40,
	}
	f, ok := mult[strings.ToLower(m[2])]
	if !ok {
		return 0, fail(exitUsage, "invalid size unit %q", m[2])
	}
	return int64(n * f), nil
}

// parseMemory: a plain number means MiB ("--memory 256").
func parseMemory(s string) (int, error) {
	s = strings.TrimSpace(s)
	if n, err := strconv.Atoi(s); err == nil {
		if n <= 0 {
			return 0, fail(exitUsage, "invalid memory %q", s)
		}
		return n, nil
	}
	b, err := parseSize(s)
	if err != nil {
		return 0, err
	}
	mib := b >> 20
	if mib < 16 {
		return 0, fail(exitUsage, "memory %q is too small (minimum 16MiB)", s)
	}
	return int(mib), nil
}

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

func validName(kind, name string) error {
	if !nameRe.MatchString(name) {
		return fail(exitUsage, "invalid %s name %q: names are lowercase [a-z0-9._-], up to 64 chars", kind, name)
	}
	return nil
}

func randSuffix(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano()%100000, 16)
	}
	return hex.EncodeToString(b)[:n]
}

func shortDigest(d string) string {
	d = strings.TrimPrefix(d, "sha256:")
	if len(d) > 12 {
		return d[:12]
	}
	return d
}

func nowStamp() string { return time.Now().UTC().Format(time.RFC3339) }

func confirm(force bool, prompt string) error {
	if force {
		return nil
	}
	fi, err := os.Stdin.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return fail(exitFailed, "refusing to %s without confirmation: stdin is not a terminal (use -f to skip the prompt)", prompt)
	}
	fmt.Fprintf(os.Stderr, "%s [y/N] ", prompt)
	r := bufio.NewReader(os.Stdin)
	line, _ := r.ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return nil
	}
	return fail(exitFailed, "aborted")
}

func requireRoot(op string) error {
	if os.Geteuid() != 0 {
		return fail(exitHost, "%s needs root (bridge/tap/nftables/KVM access); try sudo", op)
	}
	return nil
}

func lookTool(name string) (string, error) {
	p, err := exec.LookPath(name)
	if err != nil {
		return "", fail(exitHost, "missing tool %q on the host; run koto doctor to see everything koto needs", name)
	}
	return p, nil
}

func runTool(name string, args ...string) error {
	_, err := runToolOut(name, args...)
	return err
}

func runToolOut(name string, args ...string) (string, error) {
	p, err := lookTool(name)
	if err != nil {
		return "", err
	}
	out, err := exec.Command(p, args...).CombinedOutput()
	if err != nil {
		return string(out), fail(exitHost, "%s %s: %v\n%s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func runToolIn(stdin, name string, args ...string) error {
	p, err := lookTool(name)
	if err != nil {
		return err
	}
	cmd := exec.Command(p, args...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fail(exitHost, "%s: %v\n%s", name, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return syscall.Kill(pid, 0) == nil
}

func selfPath() string {
	p, err := os.Executable()
	if err != nil {
		return os.Args[0]
	}
	return p
}

// ---------------------------------------------------------------------------
// image references: repo/name:tag, optionally registry/repo/name:tag

type imageRef struct {
	Registry string // "" when the name has no registry host
	Repo     string // e.g. "web/nginx"
	Tag      string
}

func parseImageRef(s string) (imageRef, error) {
	if s == "" {
		return imageRef{}, fail(exitUsage, "empty image name")
	}
	ref := imageRef{Tag: "latest"}
	name := s
	// tag is after the last ":" only if it comes after the last "/"
	if i := strings.LastIndex(name, ":"); i >= 0 && i > strings.LastIndex(name, "/") {
		ref.Tag = name[i+1:]
		name = name[:i]
	}
	parts := strings.Split(name, "/")
	if len(parts) > 1 && (strings.ContainsAny(parts[0], ".:") || parts[0] == "localhost") {
		ref.Registry = parts[0]
		parts = parts[1:]
	}
	ref.Repo = strings.Join(parts, "/")
	if ref.Repo == "" || ref.Tag == "" {
		return imageRef{}, fail(exitUsage, "invalid image name %q (want repo/name:tag)", s)
	}
	if !regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]*$`).MatchString(ref.Repo) {
		return imageRef{}, fail(exitUsage, "invalid image name %q: images are lowercase repo/name:tag", s)
	}
	if !regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`).MatchString(ref.Tag) {
		return imageRef{}, fail(exitUsage, "invalid image tag %q", ref.Tag)
	}
	return ref, nil
}

func (r imageRef) String() string {
	if r.Registry != "" {
		return r.Registry + "/" + r.Repo + ":" + r.Tag
	}
	return r.Repo + ":" + r.Tag
}

// dirKey is the on-disk folder for the repo (registry host included, ":" safe).
func (r imageRef) dirKey() string {
	reg := strings.ReplaceAll(r.Registry, ":", "+")
	if reg == "" {
		reg = "_"
	}
	return filepath.Join(reg, r.Repo)
}

// ---------------------------------------------------------------------------
// records: image, vm, volume, network, kernel, profile

type imageConfig struct {
	Env        []string          `json:"Env,omitempty"`
	Cmd        []string          `json:"Cmd,omitempty"`
	Entrypoint []string          `json:"Entrypoint,omitempty"`
	User       string            `json:"User,omitempty"`
	WorkingDir string            `json:"WorkingDir,omitempty"`
	Exposed    []string          `json:"Exposed,omitempty"`
	StopSignal string            `json:"StopSignal,omitempty"`
	Volumes    []string          `json:"Volumes,omitempty"`
	Labels     map[string]string `json:"Labels,omitempty"`
}

type historyStep struct {
	Step string `json:"Step"`
	Size int64  `json:"Size"`
}

type kotoImage struct {
	Name     string        `json:"Name"` // repo/name, no registry
	Registry string        `json:"Registry,omitempty"`
	Tag      string        `json:"Tag"`
	ID       string        `json:"ID"`
	Digest   string        `json:"Digest"` // sha256 of rootfs.squashfs
	Size     int64         `json:"Size"`
	Created  string        `json:"Created"`
	Config   imageConfig   `json:"Config"`
	History  []historyStep `json:"History,omitempty"`
}

func (i *kotoImage) ref() imageRef {
	return imageRef{Registry: i.Registry, Repo: i.Name, Tag: i.Tag}
}

func (i *kotoImage) dir() string {
	return statePath("images", i.ref().dirKey(), i.Tag)
}

func (i *kotoImage) rootfs() string { return filepath.Join(i.dir(), "rootfs.squashfs") }

func loadImage(ref imageRef) (*kotoImage, error) {
	var img kotoImage
	if err := readJSON(filepath.Join(statePath("images", ref.dirKey(), ref.Tag), "image.json"), &img); err != nil {
		return nil, notFound("image", ref.String())
	}
	return &img, nil
}

// resolveImage accepts name, name:tag (default tag latest).
func resolveImage(s string) (*kotoImage, error) {
	ref, err := parseImageRef(s)
	if err != nil {
		return nil, err
	}
	return loadImage(ref)
}

func saveImage(img *kotoImage) error {
	return writeJSON(filepath.Join(img.dir(), "image.json"), img)
}

func listImages() []*kotoImage {
	var out []*kotoImage
	root := statePath("images")
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "image.json" {
			return nil
		}
		var img kotoImage
		if readJSON(p, &img) == nil {
			out = append(out, &img)
		}
		return nil
	})
	sort.Slice(out, func(a, b int) bool { return out[a].ref().String() < out[b].ref().String() })
	return out
}

type portMap struct {
	Host    int      `json:"Host"`
	Guest   int      `json:"Guest"`
	Proto   string   `json:"Proto"`
	Handles []string `json:"Handles,omitempty"` // nft "chain:handle", live only
}

func (p portMap) String() string { return fmt.Sprintf("%d->%d/%s", p.Host, p.Guest, p.Proto) }

type vmMount struct {
	Volume   string `json:"Volume,omitempty"`   // koto volume name
	HostPath string `json:"HostPath,omitempty"` // host folder, packed at start
	Dest     string `json:"Dest"`
	RO       bool   `json:"RO,omitempty"`
}

type tmpfsMount struct {
	Path      string `json:"Path"`
	SizeBytes int64  `json:"SizeBytes,omitempty"`
}

type kotoVM struct {
	Name          string            `json:"Name"`
	Hostname      string            `json:"Hostname"`
	Image         string            `json:"Image"`
	State         string            `json:"State"` // created|running|paused|exited
	CPUs          int               `json:"CPUs"`
	MemoryMiB     int               `json:"MemoryMiB"`
	Env           []string          `json:"Env,omitempty"`
	Command       []string          `json:"Command,omitempty"`
	Labels        map[string]string `json:"Labels,omitempty"`
	Ports         []portMap         `json:"Ports,omitempty"`
	Mounts        []vmMount         `json:"Mounts,omitempty"`
	Tmpfs         []tmpfsMount      `json:"Tmpfs,omitempty"`
	Network       string            `json:"Network"`
	IP            string            `json:"IP,omitempty"`
	MAC           string            `json:"MAC,omitempty"`
	Restart       string            `json:"Restart"`
	AutoRemove    bool              `json:"AutoRemove,omitempty"`
	PID           int               `json:"PID,omitempty"`   // supervisor pid
	FCPID         int               `json:"FCPID,omitempty"` // firecracker pid
	ExitCode      *int              `json:"ExitCode,omitempty"`
	StopRequested bool              `json:"StopRequested,omitempty"`
	CreatedAt     string            `json:"CreatedAt"`
	StartedAt     string            `json:"StartedAt,omitempty"`
	FinishedAt    string            `json:"FinishedAt,omitempty"`
}

func vmDir(name string) string         { return statePath("vms", name) }
func vmJSONPath(name string) string    { return filepath.Join(vmDir(name), "vm.json") }
func vmConsolePath(name string) string { return filepath.Join(vmDir(name), "console.log") }
func vmAPIPath(name string) string     { return filepath.Join(vmDir(name), "api.sock") }
func vmVsockPath(name string) string   { return filepath.Join(vmDir(name), "vsock.sock") }
func vmConfigDrive(name string) string { return filepath.Join(vmDir(name), "config.ext4") }
func vmSupLogPath(name string) string  { return filepath.Join(vmDir(name), "supervisor.log") }
func vmSnapDir(name, label string) string {
	return filepath.Join(vmDir(name), "snapshots", label)
}

func loadVM(name string) (*kotoVM, error) {
	if err := validName("vm", name); err != nil {
		return nil, err
	}
	var v kotoVM
	if err := readJSON(vmJSONPath(name), &v); err != nil {
		return nil, notFound("vm", name)
	}
	v.refresh()
	return &v, nil
}

// refresh fixes the recorded state when the supervisor died unexpectedly.
func (v *kotoVM) refresh() {
	if (v.State == "running" || v.State == "paused") && !pidAlive(v.PID) {
		v.State = "exited"
		v.FCPID = 0
		if v.ExitCode == nil {
			c := 137
			v.ExitCode = &c
		}
		if v.FinishedAt == "" {
			v.FinishedAt = nowStamp()
		}
		_ = saveVM(v)
	}
}

func saveVM(v *kotoVM) error { return writeJSON(vmJSONPath(v.Name), v) }

func listVMs() []*kotoVM {
	var out []*kotoVM
	entries, _ := os.ReadDir(statePath("vms"))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		var v kotoVM
		if readJSON(vmJSONPath(e.Name()), &v) == nil {
			v.refresh()
			out = append(out, &v)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

func (v *kotoVM) tapName() string {
	n := v.Name
	if len(n) > 12 {
		n = n[:12]
	}
	return "kt-" + n
}

func (v *kotoVM) portsString() string {
	var ps []string
	for _, p := range v.Ports {
		ps = append(ps, p.String())
	}
	return strings.Join(ps, ", ")
}

type kotoVolume struct {
	Name    string `json:"Name"`
	Size    int64  `json:"Size"`
	Created string `json:"Created"`
}

func volumePath(name string) string { return statePath("volumes", name+".ext4") }

func loadVolume(name string) (*kotoVolume, error) {
	if err := validName("volume", name); err != nil {
		return nil, err
	}
	var vol kotoVolume
	if err := readJSON(statePath("volumes", name+".json"), &vol); err != nil {
		if !fileExists(volumePath(name)) {
			return nil, notFound("volume", name)
		}
		vol = kotoVolume{Name: name}
		if st, err := os.Stat(volumePath(name)); err == nil {
			vol.Size = st.Size()
		}
	}
	return &vol, nil
}

func saveVolume(vol *kotoVolume) error {
	return writeJSON(statePath("volumes", vol.Name+".json"), vol)
}

func listVolumes() []*kotoVolume {
	var out []*kotoVolume
	entries, _ := os.ReadDir(statePath("volumes"))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		var vol kotoVolume
		if readJSON(filepath.Join(statePath("volumes"), e.Name()), &vol) == nil {
			out = append(out, &vol)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

func volumeAttachments(name string) []*kotoVM {
	var out []*kotoVM
	for _, v := range listVMs() {
		for _, m := range v.Mounts {
			if m.Volume == name {
				out = append(out, v)
				break
			}
		}
	}
	return out
}

func volumeUsedBytes(name string) int64 {
	var st syscall.Stat_t
	if err := syscall.Stat(volumePath(name), &st); err != nil {
		return 0
	}
	return st.Blocks * 512
}

func volumeFreeBytes(name string) (int64, bool) {
	out, err := runToolOut("dumpe2fs", "-h", volumePath(name))
	if err != nil {
		return 0, false
	}
	var free, bs int64
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "Free blocks":
			free, _ = strconv.ParseInt(v, 10, 64)
		case "Block size":
			bs, _ = strconv.ParseInt(v, 10, 64)
		}
	}
	if bs == 0 {
		return 0, false
	}
	return free * bs, true
}

type kotoNetwork struct {
	Name    string   `json:"Name"`
	Subnet  string   `json:"Subnet"`
	Gateway string   `json:"Gateway"`
	Mode    string   `json:"Mode"` // bridge (user mode: to add)
	Bridge  string   `json:"Bridge"`
	Members []string `json:"Members,omitempty"`
	Created string   `json:"Created"`
}

func loadNetwork(name string) (*kotoNetwork, error) {
	if err := validName("network", name); err != nil {
		return nil, err
	}
	var n kotoNetwork
	if err := readJSON(statePath("networks", name+".json"), &n); err != nil {
		return nil, notFound("network", name)
	}
	return &n, nil
}

func saveNetwork(n *kotoNetwork) error {
	return writeJSON(statePath("networks", n.Name+".json"), n)
}

func listNetworks() []*kotoNetwork {
	var out []*kotoNetwork
	entries, _ := os.ReadDir(statePath("networks"))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		var n kotoNetwork
		if readJSON(filepath.Join(statePath("networks"), e.Name()), &n) == nil {
			out = append(out, &n)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

func bridgeNameFor(netName string) string {
	if netName == defaultNetworkName {
		return defaultBridge
	}
	n := netName
	if len(n) > 10 {
		n = n[:10]
	}
	return "kbr-" + n
}

// nextFreeIP walks the subnet from .2 and skips gateway, broadcast and used IPs.
func nextFreeIP(n *kotoNetwork) (string, error) {
	_, ipnet, err := net.ParseCIDR(n.Subnet)
	if err != nil {
		return "", fail(exitFailed, "network %s has invalid subnet %q", n.Name, n.Subnet)
	}
	used := map[string]bool{n.Gateway: true}
	for _, v := range listVMs() {
		if v.Network == n.Name && v.IP != "" {
			used[v.IP] = true
		}
	}
	ip := ipnet.IP.To4()
	if ip == nil {
		return "", fail(exitFailed, "only IPv4 subnets are supported in v1")
	}
	mask4 := []byte(ipnet.Mask)
	broadcast := make(net.IP, 4)
	for i := 0; i < 4 && i < len(mask4); i++ {
		broadcast[i] = ip[i] | ^mask4[i]
	}
	cur := make(net.IP, 4)
	copy(cur, ip)
	cur[3] += 2 // network address + 1 is the gateway; start at +2
	for ipnet.Contains(cur) {
		s := cur.String()
		if !used[s] && s != n.Gateway && !cur.Equal(broadcast) {
			return s, nil
		}
		// increment
		for i := 3; i >= 0; i-- {
			cur[i]++
			if cur[i] != 0 {
				break
			}
		}
	}
	return "", fail(exitFailed, "network %s (%s) has no free addresses", n.Name, n.Subnet)
}

func macFor(name string) string {
	h := sha256.Sum256([]byte("koto-mac:" + name))
	return fmt.Sprintf("AA:FC:00:%02X:%02X:%02X", h[0], h[1], h[2])
}

type kotoKernel struct {
	Name    string `json:"Name"`
	Version string `json:"Version,omitempty"`
	Path    string `json:"Path"`
	Digest  string `json:"Digest"`
	Created string `json:"Created"`
}

func kernelDir(name string) string { return statePath("kernels", name) }

func loadKernel(name string) (*kotoKernel, error) {
	if err := validName("kernel", name); err != nil {
		return nil, err
	}
	var k kotoKernel
	if err := readJSON(filepath.Join(kernelDir(name), "kernel.json"), &k); err != nil {
		return nil, notFound("kernel", name)
	}
	return &k, nil
}

func listKernels() []*kotoKernel {
	var out []*kotoKernel
	entries, _ := os.ReadDir(statePath("kernels"))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		var k kotoKernel
		if readJSON(filepath.Join(kernelDir(e.Name()), "kernel.json"), &k) == nil {
			out = append(out, &k)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

type kotoProfile struct {
	Name      string `json:"Name"`
	CPUs      int    `json:"CPUs"`
	MemoryMiB int    `json:"MemoryMiB"`
	Created   string `json:"Created"`
}

func loadProfile(name string) (*kotoProfile, error) {
	if err := validName("profile", name); err != nil {
		return nil, err
	}
	var p kotoProfile
	if err := readJSON(statePath("profiles", name+".json"), &p); err != nil {
		return nil, notFound("profile", name)
	}
	return &p, nil
}

func listProfiles() []*kotoProfile {
	var out []*kotoProfile
	entries, _ := os.ReadDir(statePath("profiles"))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		var p kotoProfile
		if readJSON(filepath.Join(statePath("profiles"), e.Name()), &p) == nil {
			out = append(out, &p)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

// ---------------------------------------------------------------------------
// flag parsing
//
// Docker-style: flags come before positionals; "--" ends flag parsing (used
// by exec, job, cron so the guest command can carry its own dashes).
// Flags that the v1 reference marks "to add" are registered as planned and
// exit 2 with a clear message instead of being silently ignored.

type flagSpec struct {
	bools     map[string]*bool
	strs      map[string]*string
	ints      map[string]*int
	slices    map[string]*[]string
	planned   map[string]string
	stopAtPos bool // run/exec: everything after IMAGE/NAME is the guest command
}

// StopAtPositional makes parsing stop at the first positional argument, so a
// guest command keeps its own flags (koto run IMAGE cmd --flag, koto exec).
func (f *flagSpec) StopAtPositional() { f.stopAtPos = true }

func newFlags() *flagSpec {
	return &flagSpec{
		bools:   map[string]*bool{},
		strs:    map[string]*string{},
		ints:    map[string]*int{},
		slices:  map[string]*[]string{},
		planned: map[string]string{},
	}
}

func (f *flagSpec) Bool(names string, p *bool) {
	for _, n := range strings.Split(names, ",") {
		f.bools[n] = p
	}
}

func (f *flagSpec) Str(names string, p *string) {
	for _, n := range strings.Split(names, ",") {
		f.strs[n] = p
	}
}

func (f *flagSpec) Int(names string, p *int) {
	for _, n := range strings.Split(names, ",") {
		f.ints[n] = p
	}
}

func (f *flagSpec) Slice(names string, p *[]string) {
	for _, n := range strings.Split(names, ",") {
		f.slices[n] = p
	}
}

// Plan registers flags that are specified for v1 (or after v1) but not built.
func (f *flagSpec) Plan(names, note string) {
	for _, n := range strings.Split(names, ",") {
		f.planned[n] = note
	}
}

func (f *flagSpec) parse(args []string, usage string) ([]string, error) {
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return append(pos, args[i+1:]...), nil
		}
		if a == "-h" || a == "--help" {
			return nil, helpError{usage: usage}
		}
		if len(a) < 2 || a[0] != '-' {
			if f.stopAtPos {
				return append(pos, args[i:]...), nil
			}
			pos = append(pos, a)
			continue
		}
		body := strings.TrimLeft(a, "-")
		name, val, hasVal := strings.Cut(body, "=")
		if note, ok := f.planned[name]; ok {
			return nil, notBuilt("flag --"+name, note)
		}
		if p, ok := f.bools[name]; ok {
			if hasVal {
				b, err := strconv.ParseBool(val)
				if err != nil {
					return nil, fail(exitUsage, "flag --%s wants true or false", name)
				}
				*p = b
			} else {
				*p = true
			}
			continue
		}
		// combined short bools, e.g. -it or -af
		if !strings.HasPrefix(a, "--") && !hasVal && len(name) > 1 {
			allBool, allPlanned := true, true
			var planNote string
			for _, c := range name {
				cs := string(c)
				if _, ok := f.bools[cs]; !ok {
					allBool = false
				}
				if note, ok := f.planned[cs]; ok {
					planNote = note
				} else {
					allPlanned = false
				}
			}
			if allBool {
				for _, c := range name {
					*f.bools[string(c)] = true
				}
				continue
			}
			if allPlanned {
				return nil, notBuilt("flag -"+name, planNote)
			}
		}
		getVal := func() (string, error) {
			if hasVal {
				return val, nil
			}
			if i+1 < len(args) {
				i++
				return args[i], nil
			}
			return "", fail(exitUsage, "flag --%s needs a value", name)
		}
		if p, ok := f.strs[name]; ok {
			v, err := getVal()
			if err != nil {
				return nil, err
			}
			*p = v
			continue
		}
		if p, ok := f.ints[name]; ok {
			v, err := getVal()
			if err != nil {
				return nil, err
			}
			n, err := strconv.Atoi(v)
			if err != nil {
				return nil, fail(exitUsage, "flag --%s wants a number, got %q", name, v)
			}
			*p = n
			continue
		}
		if p, ok := f.slices[name]; ok {
			v, err := getVal()
			if err != nil {
				return nil, err
			}
			*p = append(*p, v)
			continue
		}
		return nil, fail(exitUsage, "unknown flag %q. Run koto help.", a)
	}
	return pos, nil
}

// ---------------------------------------------------------------------------
// list output conventions: --json, -q, --filter K=V, --format TEMPLATE
// JSON field names are PascalCase and do not change inside v1.

type listFlags struct {
	JSON    bool
	Quiet   bool
	Filters []string
	Format  string
}

func addListFlags(f *flagSpec, lf *listFlags) {
	f.Bool("json", &lf.JSON)
	f.Bool("q,quiet", &lf.Quiet)
	f.Slice("filter", &lf.Filters)
	f.Str("format", &lf.Format)
}

type column struct{ Key, Header string }

func rowString(row map[string]any, key string) string {
	if v, ok := row[key]; ok && v != nil {
		return fmt.Sprint(v)
	}
	return ""
}

func applyFilters(rows []map[string]any, filters []string) ([]map[string]any, error) {
	for _, f := range filters {
		k, v, ok := strings.Cut(f, "=")
		if !ok {
			return nil, fail(exitUsage, "invalid --filter %q (want K=V)", f)
		}
		var kept []map[string]any
		for _, row := range rows {
			if k == "label" {
				lk, lv, ok2 := strings.Cut(v, "=")
				if !ok2 {
					return nil, fail(exitUsage, "invalid --filter label=%q (want label=K=V)", v)
				}
				if labels, ok := row["Labels"].(map[string]string); ok && labels[lk] == lv {
					kept = append(kept, row)
				}
				continue
			}
			match := false
			for rk, rv := range row {
				if strings.EqualFold(rk, k) && strings.EqualFold(fmt.Sprint(rv), v) {
					match = true
					break
				}
			}
			if match {
				kept = append(kept, row)
			}
		}
		rows = kept
	}
	return rows, nil
}

var tmplFuncs = template.FuncMap{
	"join":  strings.Join,
	"json":  func(v any) string { b, _ := json.Marshal(v); return string(b) },
	"lower": strings.ToLower,
	"upper": strings.ToUpper,
}

func renderTemplate(format string, data any) error {
	t, err := template.New("format").Funcs(tmplFuncs).Parse(format)
	if err != nil {
		return fail(exitUsage, "invalid --format template: %v", err)
	}
	if err := t.Execute(os.Stdout, data); err != nil {
		return fail(exitFailed, "template: %v", err)
	}
	fmt.Println()
	return nil
}

func renderRows(rows []map[string]any, cols []column, lf listFlags, idKey string) error {
	rows, err := applyFilters(rows, lf.Filters)
	if err != nil {
		return err
	}
	switch {
	case lf.Format != "":
		for _, row := range rows {
			if err := renderTemplate(lf.Format, row); err != nil {
				return err
			}
		}
	case lf.JSON:
		if rows == nil {
			rows = []map[string]any{}
		}
		b, err := json.MarshalIndent(rows, "", "  ")
		if err != nil {
			return fail(exitFailed, "%v", err)
		}
		fmt.Println(string(b))
	case lf.Quiet:
		for _, row := range rows {
			fmt.Println(rowString(row, idKey))
		}
	default:
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 3, ' ', 0)
		var headers []string
		for _, c := range cols {
			headers = append(headers, c.Header)
		}
		fmt.Fprintln(w, strings.Join(headers, "\t"))
		for _, row := range rows {
			var cells []string
			for _, c := range cols {
				cells = append(cells, rowString(row, c.Key))
			}
			fmt.Fprintln(w, strings.Join(cells, "\t"))
		}
		return w.Flush()
	}
	return nil
}

// inspectObjects prints full records (JSON by default, Go template with -f).
func inspectObjects(objs []any, format string) error {
	if format != "" {
		for _, o := range objs {
			if err := renderTemplate(format, o); err != nil {
				return err
			}
		}
		return nil
	}
	b, err := json.MarshalIndent(objs, "", "  ")
	if err != nil {
		return fail(exitFailed, "%v", err)
	}
	fmt.Println(string(b))
	return nil
}

// ---------------------------------------------------------------------------
// help

const rootHelp = `koto — Docker-style commands for Firecracker microVMs. One binary, one machine.

usage: koto <command> [flags]        (grammar: koto <noun> <verb>, plus Docker shortcuts)

Images
  build        Build from your Dockerfile with the run settings in koto.yml
  images       List images (--json, --digests)
  image        inspect | verify | prune | history* | diff* | export* | import*
  tag          Add a second name to an image
  rmi          Delete an image
  push, pull   Publish / fetch against a registry you set (no default registry)
  init*        Write a starting koto.yml
  convert*     Turn a prebuilt OCI/Docker image into a microVM image

VMs
  run          Create and start a VM (-d for background)
  create       Create without starting
  ps           List VMs (-a, -q, --filter, --format, --json)
  start, stop, restart, pause, unpause, kill, wait, rm, rename
  logs         Console output (-f, -t, --tail)
  exec         Run a command in the guest over vsock
  cp           Copy files in or out (NAME:/path)
  stats, top   Resource use and guest processes
  inspect      Full view of a VM, image, volume or network (-f TEMPLATE)
  events       Event stream (-f, --json, --filter type=T)
  vm           export | import | update* | console* | clone*
  snapshot     create | ls | restore | rm

Volumes
  volume       create | ls | inspect | attach | detach | resize | clone |
               check | format | rm | backup* | restore* | snapshot* | cp* | prune*

Network and ports
  network      create | ls | inspect | connect | disconnect | rm | policy* | dns*
  port*        ls | expose | unexpose | check

Replicas and orchestration (specified for v1, not built yet)
  replica*     create | ls | inspect | scale | autoscale | update | rollout |
               rollback | restart | pause | exec | logs | events | rm
  up*, down*   Build and run everything in koto.yml
  compose      up | down | ps | logs (multi-service file)
  deploy*      Managed update of a set
  rollout*     status | history | undo
  service*     create | ls | inspect | rm
  route*       add | ls | inspect | rm
  secret*      create | ls | inspect | rm
  config*      set | get | ls | create | inspect | rm
  job*         run | ls | inspect | logs | rm
  cron*        add | ls | inspect | pause | resume | rm

Shell, logs and debug (not built yet)
  ssh*, attach*, tunnel*, metrics*, diff*, debug*, commit*
  exec -it*, logs --since/--grep/--source/--export*

Install and host
  install*, uninstall*, upgrade*     Host setup
  version      Versions of koto, guest init, Firecracker, kernel
  info         Host resources, versions, paths
  doctor       Check KVM, Firecracker, network and tools
  system       df | prune | start* | status* | install-service*
  kernel       ls | install | inspect | verify | use | remove
  os           pull | ls (minimal guest bases)
  profile      create | ls | use | inspect
  security     check
  token        Store a registry token (login*/logout* will alias it)
  completion*  bash | zsh | fish
  registry*    serve | ls | gc
  ui*          Web UI

After v1, with more machines (named so the v1 surface does not change)
  node*, context*, project*, vm migrate*, run --spread/--require*

* not built yet: exits 2 with a clear message, never a silent success.

Environment: KOTO_HOME (state folder, default ~/.koto), KOTO_KERNEL (vmlinux),
KOTO_TOKEN (registry token), KOTO_REGISTRY (default registry host).
Exit codes: 0 ok, 1 failed, 2 usage/not implemented, 3 not found,
4 host problem, 5 build failed.

Run koto help <command> for details.
`

var usageByCmd = map[string]string{
	"run": `usage: koto run [-d] [flags] IMAGE [COMMAND...]

Creates and starts a microVM. koto create takes the same flags, without starting.

  -d                    Run in the background
  --name NAME           VM name (lowercase, unique)
  --hostname HOST       Guest hostname
  --label K=V           Labels (repeatable)
  --cpus N              vCPU count (default 1, or the current profile)
  --memory MiB          Memory (default 256, or the current profile)
  -e K=V                Environment (repeatable)
  --env-file FILE       Read environment from a file
  -p HOST:GUEST[/tcp|udp]  Publish a port (repeatable)
  -v SRC:DST[:ro]       Volume name or host folder (repeatable)
  --tmpfs PATH[:size=64m]  Memory-backed folder (repeatable)
  --network NAME|none   Network (default "default", bridge 10.44.0.0/16)
  --ip ADDR             Static guest IP inside the network subnet
  --restart no|on-failure|always   Restart policy (default no)
  --rm                  Remove the VM when it exits

Not built yet (exit 2): --cpu-template --smt --hugepages --balloon
--mem-hotplug --disk-size --net-rx-limit --net-tx-limit --disk-iops --disk-bw
--entropy --mmds --kernel-arg --user --workdir --entrypoint --stop-signal
--stop-timeout --liveness --readiness --startup --autostart --secret --config
--cpuset --cpu-shares --log-max-size --log-keep --egress --spread --require
`,
	"create": "usage: koto create [flags] IMAGE [COMMAND...]\n\nSame flags as koto run, but does not start the VM. See koto help run.\n",
	"ps": `usage: koto ps [-a] [-q] [--filter K=V] [--format TEMPLATE] [--json]

  -a, --all     Include created and exited VMs
  --filter      name=web, state=running, image=..., label=K=V
  --selector*   Label selectors are specified for v1 but not built yet
`,
	"start":   "usage: koto start NAME...\n",
	"stop":    "usage: koto stop [-t SECONDS] NAME...\n\nSends the image's stop signal, waits (default 10s), then kills.\n",
	"restart": "usage: koto restart [-t SECONDS] NAME...\n",
	"pause":   "usage: koto pause NAME...\n",
	"unpause": "usage: koto unpause NAME...\n",
	"kill":    "usage: koto kill [-s SIGNAL] NAME...\n",
	"wait":    "usage: koto wait NAME...\n\nBlocks until each VM exits, then prints its exit code.\n",
	"rm":      "usage: koto rm [-f] NAME...\n\nDeletes stopped VMs. -f forces (kills a running VM) and skips the prompt.\n",
	"rename":  "usage: koto rename OLD NEW\n",
	"logs": `usage: koto logs [-f] [-t] [--tail N] NAME

  -f, --follow      Keep streaming
  -t, --timestamps  Show timestamps
  --tail N          Last N lines (default all)

Not built yet (exit 2): --since --grep --source --export
`,
	"exec": `usage: koto exec [-w DIR] [-e K=V] NAME COMMAND...

Runs a command in the guest over vsock (no sshd needed).
-it (interactive shell) is specified for v1 but not built yet.
`,
	"cp": `usage: koto cp SRC DST

Copy files in or out of a VM. The guest side is NAME:/path.
  koto cp ./index.html web:/usr/share/nginx/html/
  koto cp web:/etc/nginx/nginx.conf ./
`,
	"stats":   "usage: koto stats [--json] NAME...\n\nOne-shot CPU, memory, disk and network sample per VM.\n",
	"top":     "usage: koto top NAME...\n\nProcesses running in the guest.\n",
	"inspect": "usage: koto inspect [-f FORMAT] NAME...\n\nFull view of a VM, image, volume or network. -f is a Go template,\ne.g. koto inspect -f '{{.State}} {{.IP}}' web\n",
	"events":  "usage: koto events [-f] [--json] [--filter type=T]\n",
	"build": `usage: koto build [-f FILE] [-t NAME:TAG] [--target STAGE] [--build-arg K=V] [--no-cache] [CONTEXT]

Builds your Dockerfile (docker or buildah on the host), applies the filter
and run settings from koto.yml in the context, installs /koto-init and packs
a read-only squashfs (zstd). Needs skopeo, umoci and mksquashfs.
`,
	"images": "usage: koto images [--json] [--digests] [-q] [--filter K=V] [--format TEMPLATE]\n",
	"image": `usage: koto image <verb>

  inspect IMAGE...   Config, size, sha256, labels
  verify IMAGE       Check kernel, rootfs and digest
  prune [-f]         Remove unused images
  history* IMAGE     Steps and size per step (not built yet)
  diff* SRC IMAGE    Size before and after stripping (not built yet)
  export* IMAGE -o FILE / import* FILE (not built yet)
`,
	"tag":  "usage: koto tag SRC DST\n",
	"rmi":  "usage: koto rmi [-f] IMAGE...\n",
	"push": "usage: koto push REGISTRY/REPO:TAG\n\nThere is no default registry. Set one in the name, KOTO_REGISTRY, or koto config.\n",
	"pull": "usage: koto pull REGISTRY/REPO:TAG\n\nFetches and verifies digests.\n",
	"vm": `usage: koto vm <verb>

  export NAME -o FILE    Move a VM with its volumes as one file
  import FILE [--name N] Load an exported VM
  update* NAME [--cpus N] [--memory MiB]   (not built yet)
  console* NAME                            (not built yet)
  clone* SRC DST                           (not built yet)
  migrate* NAME --to HOST                  (after v1)
`,
	"snapshot": `usage: koto snapshot <verb>

  create NAME [--label L]   Pause, snapshot memory+state, resume
  ls [NAME]                 List snapshots
  restore NAME --label L    Restore into the same VM (must be stopped)
  rm NAME --label L         Delete a snapshot
`,
	"volume": `usage: koto volume <verb>

  create [--size 1g] NAME        New ext4 volume
  ls                             Volumes and which VM uses each
  inspect NAME...                Size, free space, attached VM
  attach NAME VM --mount /PATH [--read-only]
  detach NAME VM
  resize NAME --size SIZE        Grow with an ext4 check (never shrinks)
  clone SOURCE DEST
  check NAME                     Read-only fsck
  format NAME [--force]          New filesystem; destroys data
  rm NAME...
  backup* restore* snapshot* cp* prune*   (not built yet)
`,
	"network": `usage: koto network <verb>

  create [--subnet CIDR] [--mode bridge] NAME   (--mode user: not built yet)
  ls
  inspect NAME
  connect NETWORK VM / disconnect NETWORK VM
  rm NAME
  policy* set NAME --egress deny --allow IP:PORT   (not built yet)
  dns*                                             (not built yet)
`,
	"kernel": `usage: koto kernel <verb>

  ls
  install NAME --file PATH [--version V]
  inspect NAME...
  verify NAME
  use NAME            Make it the default kernel
  remove NAME
`,
	"os": `usage: koto os <verb>

  pull IMAGE          Fetch a minimal guest base (e.g. alpine:3.20),
                      strip it and install /koto-init; stored as os/NAME:TAG
  ls                  List installed bases
`,
	"profile": `usage: koto profile <verb>

  create NAME --cpus N --memory MiB
  ls
  use NAME            Default size preset for koto run
  inspect NAME...
`,
	"security": "usage: koto security check\n\nAudits state permissions, registry token and exposed ports.\n",
	"compose": `usage: koto compose <up|down|ps|logs> [-f FILE] [-p PROJECT]

Multi-service file (block-style YAML). Default file: compose.yaml,
compose.yml or koto-compose.yml in the current directory.
`,
	"system": `usage: koto system <verb>

  df                  Disk used by images, VMs, volumes
  prune [-f]          Clean unused data (exited VMs, unused images, tmp)
  start*              Supervisor for probes, self-heal, autoscale, cron (not built yet)
  status*             Supervisor and host state (not built yet)
  install-service*    systemd unit (not built yet)
`,
	"token": `usage: koto token REGISTRY [--username U]   Store a registry token (read from stdin)
       koto token ls
       koto token rm REGISTRY

KOTO_TOKEN overrides the stored token. login/logout (not built yet) will alias this.
`,
	"info":    "usage: koto info [--json]\n",
	"doctor":  "usage: koto doctor\n\nChecks KVM, Firecracker, kernel, network and tools. Exit 4 on host problems.\n",
	"version": "usage: koto version [--json]\n",
	"init":    "usage: koto init [--from Dockerfile, compose file or IMAGE]\n\nWrites a starting koto.yml. Not built yet (exit 2).\n",
	"convert": "usage: koto convert IMAGE [-t NAME:TAG] [--spec FILE]\n\nPulls a prebuilt image, strips it, maps ENV/CMD/EXPOSE/USER/VOLUME into a\nmicroVM image. Not built yet (exit 2).\n",
}

func cmdHelp(rest []string) error {
	if len(rest) == 0 {
		fmt.Print(rootHelp)
		return nil
	}
	key := strings.Join(rest, " ")
	if u, ok := usageByCmd[key]; ok {
		fmt.Print(u)
		return nil
	}
	if u, ok := usageByCmd[rest[0]]; ok {
		fmt.Print(u)
		return nil
	}
	return fail(exitUsage, "no help for %q. Run koto help.", key)
}

// plannedGroup handles nouns whose verbs are all specified but not built.
func plannedGroup(name, verbs, when string, rest []string) error {
	usage := fmt.Sprintf("usage: koto %s <%s>\n\nAll %s commands are %s. They exit 2 with a clear message until built.\n", name, verbs, name, when)
	if len(rest) == 0 || rest[0] == "-h" || rest[0] == "--help" || rest[0] == "help" {
		fmt.Print(usage)
		return nil
	}
	verb := rest[0]
	for _, v := range strings.Split(verbs, "|") {
		if v == verb {
			return notBuilt("koto "+name+" "+verb, "")
		}
	}
	return fail(exitUsage, "unknown %s command %q. usage: koto %s <%s>", name, verb, name, verbs)
}

// ---------------------------------------------------------------------------
// dispatch — the full v1 surface

func dispatch(argv []string) error {
	if len(argv) == 0 {
		fmt.Print(rootHelp)
		return nil
	}
	cmd, rest := argv[0], argv[1:]
	switch cmd {
	case "help", "--help", "-h":
		return cmdHelp(rest)
	case "version", "--version":
		return cmdVersion(rest)

	// Docker shortcuts and VM verbs (in koto)
	case "run":
		return cmdRun(rest, true)
	case "create":
		return cmdRun(rest, false)
	case "ps":
		return cmdPS(rest)
	case "start":
		return cmdStart(rest)
	case "stop":
		return cmdStop(rest)
	case "restart":
		return cmdRestart(rest)
	case "kill":
		return cmdKill(rest)
	case "pause":
		return cmdPause(rest)
	case "unpause":
		return cmdUnpause(rest)
	case "wait":
		return cmdWait(rest)
	case "rm":
		return cmdRm(rest)
	case "rename":
		return cmdRename(rest)
	case "logs":
		return cmdLogs(rest)
	case "exec":
		return cmdExec(rest)
	case "cp":
		return cmdCP(rest)
	case "stats":
		return cmdStats(rest)
	case "top":
		return cmdTop(rest)
	case "inspect":
		return cmdInspect(rest)
	case "events":
		return cmdEvents(rest)

	// images (in koto)
	case "build":
		return cmdBuild(rest)
	case "images":
		return cmdImages(rest)
	case "image":
		return cmdImageGroup(rest)
	case "tag":
		return cmdTag(rest)
	case "rmi":
		return cmdRmi(rest)
	case "push":
		return cmdPush(rest)
	case "pull":
		return cmdPull(rest)

	// noun groups (in koto)
	case "vm":
		return cmdVMGroup(rest)
	case "volume":
		return cmdVolumeGroup(rest)
	case "network":
		return cmdNetworkGroup(rest)
	case "snapshot":
		return cmdSnapshotGroup(rest)
	case "kernel":
		return cmdKernelGroup(rest)
	case "os":
		return cmdOSGroup(rest)
	case "profile":
		return cmdProfileGroup(rest)
	case "security":
		return cmdSecurityGroup(rest)
	case "compose":
		return cmdCompose(rest)
	case "system":
		return cmdSystem(rest)
	case "info":
		return cmdInfo(rest)
	case "host": // pre-v1 alias, kept for compatibility
		return cmdInfo(rest)
	case "doctor":
		return cmdDoctor(rest)
	case "token":
		return cmdToken(rest)

	// internal: per-VM supervisor spawned by run -d / start / snapshot restore
	case "supervisor":
		if len(rest) == 1 {
			return supervise(rest[0], "", false)
		}
		if len(rest) == 3 && rest[1] == "restore" {
			return supervise(rest[0], rest[2], false)
		}
		return fail(exitUsage, "internal: supervisor NAME [restore LABEL]")

	// specified for v1, not built yet (exit 2, never a silent success)
	case "init":
		return notBuilt("koto init", "It will write a starting koto.yml from a Dockerfile, compose file or image.")
	case "convert":
		return notBuilt("koto convert", "It will pull a prebuilt OCI/Docker image and strip it into a microVM image. Until then use koto build with a Dockerfile.")
	case "up", "down":
		return notBuilt("koto "+cmd, "It will build and run everything in koto.yml. koto compose up works today for multi-service files.")
	case "deploy":
		return notBuilt("koto deploy", "")
	case "replica":
		return plannedGroup("replica", "create|ls|inspect|scale|autoscale|update|rollout|rollback|restart|pause|exec|logs|events|rm", "specified for v1 but not built yet", rest)
	case "rollout":
		return plannedGroup("rollout", "status|history|undo", "specified for v1 but not built yet", rest)
	case "service":
		return plannedGroup("service", "create|ls|inspect|rm", "specified for v1 but not built yet", rest)
	case "route":
		return plannedGroup("route", "add|ls|inspect|rm", "specified for v1 but not built yet", rest)
	case "secret":
		return plannedGroup("secret", "create|ls|inspect|rm", "specified for v1 but not built yet", rest)
	case "config":
		return plannedGroup("config", "set|get|ls|create|inspect|rm", "specified for v1 but not built yet", rest)
	case "job":
		return plannedGroup("job", "run|ls|inspect|logs|rm", "specified for v1 but not built yet", rest)
	case "cron":
		return plannedGroup("cron", "add|ls|inspect|pause|resume|rm", "specified for v1 but not built yet", rest)
	case "port":
		return plannedGroup("port", "ls|list|expose|unexpose|check", "specified for v1 but not built yet", rest)
	case "registry":
		return plannedGroup("registry", "serve|ls|gc", "specified for v1 but not built yet", rest)
	case "metrics":
		return notBuilt("koto metrics", "Usage history (--window 1h). koto stats works today.")
	case "diff":
		return notBuilt("koto diff", "Files changed since boot.")
	case "debug":
		return notBuilt("koto debug", "Toolbox shell without changing the image. koto exec works today.")
	case "commit":
		return notBuilt("koto commit", "Save a VM as an image.")
	case "ssh":
		return notBuilt("koto ssh", "SSH-style shell over vsock. koto exec NAME COMMAND works today.")
	case "attach":
		return notBuilt("koto attach", "Attach to the workload stdin/stdout. koto logs -f works today.")
	case "tunnel":
		return notBuilt("koto tunnel", "Forward a local port without publishing it. koto run -p works today.")
	case "login", "logout":
		return notBuilt("koto "+cmd, "koto token REGISTRY stores registry credentials today and stays as an alias.")
	case "completion":
		return notBuilt("koto completion", "bash, zsh and fish completion.")
	case "install", "uninstall", "upgrade":
		return notBuilt("koto "+cmd, "Host setup is manual for now: koto doctor lists what is missing.")
	case "ui":
		return notBuilt("koto ui", "Optional web UI on the same commands.")

	// reserved from pre-v1; not part of the v1 reference
	case "guest":
		return notBuilt("koto guest", "The guest group was reserved before v1 and is not part of the v1 surface; use koto exec, logs, stats and stop.")

	// after v1, with more machines — named so the v1 surface does not change
	case "node":
		return plannedGroup("node", "add|ls|drain", "planned after v1 (more machines)", rest)
	case "context":
		return plannedGroup("context", "use|ls|inspect", "planned after v1 (more machines)", rest)
	case "project":
		return plannedGroup("project", "create|ls|inspect|rm", "planned after v1 (quotas per environment)", rest)
	}
	return fail(exitUsage, "unknown command %q. Run koto help.", cmd)
}

func main() {
	if filepath.Base(os.Args[0]) == "koto-init" {
		os.Exit(runInit())
	}
	elevate()
	err := dispatch(os.Args[1:])
	if err == nil {
		return
	}
	var he helpError
	if errors.As(err, &he) {
		fmt.Print(he.usage)
		return
	}
	var ee exitError
	if errors.As(err, &ee) {
		if ee.msg != "" {
			logf("%s", ee.msg)
		}
		os.Exit(ee.code)
	}
	logf("%v", err)
	os.Exit(exitFailed)
}

// ---------------------------------------------------------------------------
// block-style YAML subset (koto.yml and compose files use block style, no {}
// maps). Supports nested maps, lists of scalars, lists of maps, inline
// [a, b] lists, quoted strings and comments.

type yline struct {
	indent int
	text   string
}

func yamlLines(data []byte) ([]yline, error) {
	var out []yline
	for n, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimRight(raw, " \t\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := 0
		for indent < len(line) && line[indent] == ' ' {
			indent++
		}
		if indent < len(line) && line[indent] == '\t' {
			return nil, fail(exitUsage, "yaml line %d: tabs are not allowed for indentation (use spaces)", n+1)
		}
		// strip trailing comments outside quotes
		text := line[indent:]
		inS, inD := false, false
		for i := 0; i < len(text); i++ {
			switch text[i] {
			case '\'':
				if !inD {
					inS = !inS
				}
			case '"':
				if !inS {
					inD = !inD
				}
			case '#':
				if !inS && !inD && (i == 0 || text[i-1] == ' ') {
					text = strings.TrimRight(text[:i], " ")
				}
			}
		}
		if text == "" {
			continue
		}
		out = append(out, yline{indent: indent, text: text})
	}
	return out, nil
}

func parseYAML(data []byte) (map[string]any, error) {
	lines, err := yamlLines(data)
	if err != nil {
		return nil, err
	}
	if len(lines) == 0 {
		return map[string]any{}, nil
	}
	v, rest, err := parseYBlock(lines, lines[0].indent)
	if err != nil {
		return nil, err
	}
	if len(rest) > 0 {
		return nil, fail(exitUsage, "yaml: unexpected indentation near %q", rest[0].text)
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fail(exitUsage, "yaml: top level must be a map")
	}
	return m, nil
}

func parseYBlock(lines []yline, indent int) (any, []yline, error) {
	if len(lines) == 0 {
		return nil, lines, nil
	}
	if lines[0].text == "-" || strings.HasPrefix(lines[0].text, "- ") {
		return parseYList(lines, indent)
	}
	return parseYMap(lines, indent)
}

func parseYMap(lines []yline, indent int) (map[string]any, []yline, error) {
	m := map[string]any{}
	for len(lines) > 0 && lines[0].indent == indent && lines[0].text != "-" && !strings.HasPrefix(lines[0].text, "- ") {
		line := lines[0]
		lines = lines[1:]
		k, v, ok := strings.Cut(line.text, ":")
		if !ok {
			return nil, nil, fail(exitUsage, "yaml: expected key: value, got %q", line.text)
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if v != "" {
			m[k] = parseYScalar(v)
			continue
		}
		if len(lines) > 0 && lines[0].indent > indent {
			child, rest, err := parseYBlock(lines, lines[0].indent)
			if err != nil {
				return nil, nil, err
			}
			m[k] = child
			lines = rest
		} else if len(lines) > 0 && lines[0].indent == indent && (lines[0].text == "-" || strings.HasPrefix(lines[0].text, "- ")) {
			child, rest, err := parseYList(lines, indent)
			if err != nil {
				return nil, nil, err
			}
			m[k] = child
			lines = rest
		} else {
			m[k] = ""
		}
	}
	return m, lines, nil
}

func parseYList(lines []yline, indent int) ([]any, []yline, error) {
	var out []any
	for len(lines) > 0 && lines[0].indent == indent && (lines[0].text == "-" || strings.HasPrefix(lines[0].text, "- ")) {
		item := strings.TrimSpace(strings.TrimPrefix(lines[0].text, "-"))
		lines = lines[1:]
		if item == "" {
			if len(lines) > 0 && lines[0].indent > indent {
				child, rest, err := parseYBlock(lines, lines[0].indent)
				if err != nil {
					return nil, nil, err
				}
				out = append(out, child)
				lines = rest
			} else {
				out = append(out, "")
			}
			continue
		}
		isMapItem := (strings.Contains(item, ": ") || strings.HasSuffix(item, ":")) &&
			!strings.HasPrefix(item, "'") && !strings.HasPrefix(item, "\"")
		if isMapItem {
			m := map[string]any{}
			k, v, _ := strings.Cut(item, ":")
			k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			if v != "" {
				m[k] = parseYScalar(v)
			} else if len(lines) > 0 && lines[0].indent > indent {
				child, rest, err := parseYBlock(lines, lines[0].indent)
				if err != nil {
					return nil, nil, err
				}
				m[k] = child
				lines = rest
			} else {
				m[k] = ""
			}
			if len(lines) > 0 && lines[0].indent > indent {
				child, rest, err := parseYMap(lines, lines[0].indent)
				if err != nil {
					return nil, nil, err
				}
				for kk, vv := range child {
					m[kk] = vv
				}
				lines = rest
			}
			out = append(out, m)
			continue
		}
		out = append(out, parseYScalar(item))
	}
	return out, lines, nil
}

func parseYScalar(s string) any {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		inner := strings.TrimSpace(s[1 : len(s)-1])
		var out []any
		if inner != "" {
			for _, part := range strings.Split(inner, ",") {
				out = append(out, parseYScalar(part))
			}
		}
		return out
	}
	if len(s) >= 2 && (s[0] == '\'' && s[len(s)-1] == '\'' || s[0] == '"' && s[len(s)-1] == '"') {
		body := s[1 : len(s)-1]
		if s[0] == '"' {
			body = strings.ReplaceAll(body, `\"`, `"`)
			body = strings.ReplaceAll(body, `\\`, `\`)
		}
		return body
	}
	return s
}

func yMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

func yStr(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func yInt(v any) int {
	n, _ := strconv.Atoi(yStr(v))
	return n
}

func yList(v any) []any {
	switch t := v.(type) {
	case []any:
		return t
	case nil:
		return nil
	case string:
		if t == "" {
			return nil
		}
		return []any{t}
	}
	return []any{v}
}

func yStrList(v any) []string {
	var out []string
	for _, item := range yList(v) {
		out = append(out, yStr(item))
	}
	return out
}

// ---------------------------------------------------------------------------
// koto.yml

type ymlVolume struct{ Name, Mount, Size, Seed string }

type kotoYML struct {
	Version         int
	Name, Tag       string
	SourceImage     string
	BuildContext    string
	BuildDockerfile string
	BuildTarget     string
	FilterRemove    []string
	FilterKeep      []string
	Volumes         []ymlVolume
	User            string
	Command         []string
	Entrypoint      []string
	WorkingDir      string
	Environment     map[string]string
	Expose          []string
	StopSignal      string
	CPUs            int
	Memory          string
	Restart         string
	NetworkName     string
	Ports           []string
	Unused          []string // sections only used by not-built features
}

func loadKotoYML(path string) (*kotoYML, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fail(exitUsage, "cannot read %s: %v", path, err)
	}
	m, err := parseYAML(data)
	if err != nil {
		return nil, err
	}
	y := &kotoYML{
		Version: yInt(m["version"]),
		Name:    yStr(m["name"]),
		Tag:     yStr(m["tag"]),
	}
	src := yMap(m["source"])
	y.SourceImage = yStr(src["image"])
	b := yMap(src["build"])
	y.BuildContext = yStr(b["context"])
	y.BuildDockerfile = yStr(b["dockerfile"])
	y.BuildTarget = yStr(b["target"])
	filter := yMap(m["filter"])
	y.FilterRemove = yStrList(filter["remove"])
	y.FilterKeep = yStrList(filter["keep"])
	for _, item := range yList(m["volumes"]) {
		vm := yMap(item)
		y.Volumes = append(y.Volumes, ymlVolume{
			Name: yStr(vm["name"]), Mount: yStr(vm["mount"]),
			Size: yStr(vm["size"]), Seed: yStr(vm["seed"]),
		})
	}
	rt := yMap(m["runtime"])
	y.User = yStr(rt["user"])
	y.Command = yStrList(rt["command"])
	y.Entrypoint = yStrList(rt["entrypoint"])
	y.WorkingDir = yStr(rt["working_dir"])
	y.Expose = yStrList(rt["expose"])
	y.StopSignal = yStr(rt["stop_signal"])
	y.Environment = map[string]string{}
	for k, v := range yMap(rt["environment"]) {
		y.Environment[k] = yStr(v)
	}
	vm := yMap(m["vm"])
	y.CPUs = yInt(vm["cpus"])
	y.Memory = yStr(vm["memory"])
	y.Restart = yStr(vm["restart"])
	net := yMap(m["network"])
	y.NetworkName = yStr(net["name"])
	y.Ports = yStrList(net["ports"])
	for _, section := range []string{"probes", "secrets", "replicas", "service"} {
		if _, ok := m[section]; ok {
			y.Unused = append(y.Unused, section)
		}
	}
	return y, nil
}

// ---------------------------------------------------------------------------
// tar helpers (cp, vm export/import, push/pull)

func tarDir(w io.Writer, srcDir string) error {
	tw := tar.NewWriter(w)
	defer tw.Close()
	return filepath.WalkDir(srcDir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcDir, p)
		if err != nil || rel == "." {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = rel
		if d.IsDir() {
			hdr.Name += "/"
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if d.Type().IsRegular() {
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			defer f.Close()
			if _, err := io.Copy(tw, f); err != nil {
				return err
			}
		}
		return nil
	})
}

func extractTar(r io.Reader, dest string) error {
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.Clean(hdr.Name)
		if filepath.IsAbs(name) || strings.HasPrefix(name, "..") {
			return fail(exitFailed, "refusing unsafe path in archive: %q", hdr.Name)
		}
		target := filepath.Join(dest, name)
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode)&0o777)
			if err != nil {
				return err
			}
			if _, err := io.Copy(f, tr); err != nil {
				f.Close()
				return err
			}
			f.Close()
		case tar.TypeSymlink:
			if filepath.IsAbs(hdr.Linkname) || strings.Contains(hdr.Linkname, "..") {
				continue // skip unsafe links
			}
			_ = os.MkdirAll(filepath.Dir(target), 0o755)
			_ = os.Symlink(hdr.Linkname, target)
		}
	}
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		return copyFile(p, target, info.Mode().Perm())
	})
}

func ago(stamp string) string {
	t, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return stamp
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d seconds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d minutes ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d hours ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%d days ago", int(d.Hours()/24))
	}
}

// ---------------------------------------------------------------------------
// images commands

func cmdImages(rest []string) error {
	var digests bool
	var lf listFlags
	fs := newFlags()
	fs.Bool("digests", &digests)
	addListFlags(fs, &lf)
	args, err := fs.parse(rest, usageByCmd["images"])
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return fail(exitUsage, "images takes no arguments")
	}
	var rows []map[string]any
	cols := []column{{"Repository", "REPOSITORY"}, {"Tag", "TAG"}, {"ImageID", "IMAGE ID"}, {"Size", "SIZE"}, {"Created", "CREATED"}}
	if digests {
		cols = append(cols[:2], append([]column{{"Digest", "DIGEST"}}, cols[2:]...)...)
	}
	for _, img := range listImages() {
		row := map[string]any{
			"Repository": img.Name,
			"Tag":        img.Tag,
			"ImageID":    img.ID,
			"Digest":     img.Digest,
			"Size":       humanSize(img.Size),
			"Created":    ago(img.Created),
			"Labels":     img.Config.Labels,
		}
		rows = append(rows, row)
	}
	return renderRows(rows, cols, lf, "ImageID")
}

func cmdImageGroup(rest []string) error {
	if len(rest) == 0 {
		fmt.Print(usageByCmd["image"])
		return nil
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "inspect":
		if len(args) == 0 {
			return fail(exitUsage, "usage: koto image inspect IMAGE...")
		}
		var objs []any
		for _, a := range args {
			img, err := resolveImage(a)
			if err != nil {
				return err
			}
			objs = append(objs, img)
		}
		return inspectObjects(objs, "")
	case "verify":
		if len(args) != 1 {
			return fail(exitUsage, "usage: koto image verify IMAGE")
		}
		img, err := resolveImage(args[0])
		if err != nil {
			return err
		}
		ok := true
		digest, err := sha256File(img.rootfs())
		if err != nil || digest != img.Digest {
			logf("FAIL  rootfs sha256 does not match the recorded digest")
			ok = false
		} else {
			outf("ok  rootfs sha256 matches")
		}
		if fileExists(kernelPath()) {
			outf("ok  kernel present")
		} else {
			logf("FAIL  kernel missing (%s); run koto kernel install", kernelPath())
			ok = false
		}
		if _, err := lookTool("unsquashfs"); err != nil {
			return err
		}
		out, err := runToolOut("unsquashfs", "-l", img.rootfs())
		if err != nil {
			return err
		}
		hasInit := false
		for _, line := range strings.Split(out, "\n") {
			if strings.HasSuffix(strings.TrimSpace(line), "/koto-init") {
				hasInit = true
			}
		}
		if hasInit {
			outf("ok  /koto-init present")
		} else {
			logf("FAIL  /koto-init missing from the rootfs")
			ok = false
		}
		if !ok {
			return fail(exitFailed, "image %s failed verification", img.ref().String())
		}
		return nil
	case "prune":
		var force bool
		fs := newFlags()
		fs.Bool("f,force", &force)
		args, err := fs.parse(args, "usage: koto image prune [-f]\n")
		if err != nil {
			return err
		}
		if len(args) > 0 {
			return fail(exitUsage, "image prune takes no arguments")
		}
		used := map[string]bool{}
		for _, v := range listVMs() {
			used[v.Image] = true
			if ref, err := parseImageRef(v.Image); err == nil {
				used[ref.Repo+":"+ref.Tag] = true
				used[ref.String()] = true
			}
		}
		var unused []*kotoImage
		var reclaimed int64
		for _, img := range listImages() {
			if !used[img.ref().String()] && !used[img.Name+":"+img.Tag] {
				unused = append(unused, img)
				reclaimed += img.Size
			}
		}
		if len(unused) == 0 {
			outf("nothing to prune")
			return nil
		}
		if err := confirm(force, fmt.Sprintf("remove %d unused images (%s)", len(unused), humanSize(reclaimed))); err != nil {
			return err
		}
		for _, img := range unused {
			if err := os.RemoveAll(img.dir()); err != nil {
				return fail(exitFailed, "remove %s: %v", img.ref().String(), err)
			}
			emitEvent("image", img.ref().String(), "prune", "")
			outf("%s", img.ref().String())
		}
		outf("reclaimed %s", humanSize(reclaimed))
		return nil
	case "history":
		return notBuilt("koto image history", "")
	case "diff":
		return notBuilt("koto image diff", "")
	case "export":
		return notBuilt("koto image export", "")
	case "import":
		return notBuilt("koto image import", "")
	case "-h", "--help", "help":
		fmt.Print(usageByCmd["image"])
		return nil
	}
	return fail(exitUsage, "unknown image command %q. usage: koto image <inspect|verify|prune>", verb)
}

func cmdTag(rest []string) error {
	if len(rest) != 2 {
		return fail(exitUsage, "usage: koto tag SRC DST")
	}
	src, err := resolveImage(rest[0])
	if err != nil {
		return err
	}
	dstRef, err := parseImageRef(rest[1])
	if err != nil {
		return err
	}
	if _, err := loadImage(dstRef); err == nil {
		return fail(exitFailed, "image %s already exists", dstRef.String())
	}
	dst := &kotoImage{}
	*dst = *src
	dst.Name, dst.Registry, dst.Tag = dstRef.Repo, dstRef.Registry, dstRef.Tag
	if err := copyTree(src.dir(), dst.dir()); err != nil {
		return fail(exitFailed, "tag: %v", err)
	}
	if err := saveImage(dst); err != nil {
		return fail(exitFailed, "tag: %v", err)
	}
	emitEvent("image", dst.ref().String(), "tag", "from "+src.ref().String())
	outf("%s", dst.ref().String())
	return nil
}

func cmdRmi(rest []string) error {
	var force bool
	fs := newFlags()
	fs.Bool("f,force", &force)
	args, err := fs.parse(rest, usageByCmd["rmi"])
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return fail(exitUsage, "usage: koto rmi [-f] IMAGE...")
	}
	for _, a := range args {
		img, err := resolveImage(a)
		if err != nil {
			return err
		}
		for _, v := range listVMs() {
			if v.Image == img.ref().String() || v.Image == img.Name+":"+img.Tag {
				if !force {
					return fail(exitFailed, "image %s is used by vm %s (use -f to force)", img.ref().String(), v.Name)
				}
			}
		}
		if err := confirm(force, "remove image "+img.ref().String()); err != nil {
			return err
		}
		if err := os.RemoveAll(img.dir()); err != nil {
			return fail(exitFailed, "rmi: %v", err)
		}
		emitEvent("image", img.ref().String(), "delete", "")
		outf("%s", img.ref().String())
	}
	return nil
}

// ---------------------------------------------------------------------------
// build

func removeInRootfs(root string, remove, keep []string) {
	for _, pattern := range remove {
		pattern = strings.TrimPrefix(pattern, "/")
		matches, _ := filepath.Glob(filepath.Join(root, pattern))
		for _, m := range matches {
			rel, err := filepath.Rel(root, m)
			if err != nil || strings.HasPrefix(rel, "..") {
				continue
			}
			protected := false
			for _, k := range keep {
				k = strings.TrimPrefix(k, "/")
				if rel == k || strings.HasPrefix(rel, k+"/") || strings.HasPrefix(k, rel+"/") {
					protected = true
					break
				}
			}
			if !protected {
				_ = os.RemoveAll(m)
			}
		}
	}
}

func ensureGuestDirs(root string) {
	for _, d := range []string{"proc", "sys", "dev", "tmp", "run", "etc", "root"} {
		_ = os.MkdirAll(filepath.Join(root, d), 0o755)
	}
	_ = os.Chmod(filepath.Join(root, "tmp"), 0o1777)
}

// packRootfs installs /koto-init and packs the read-only squashfs (zstd).
func packRootfs(rootDir, outFile string) (string, int64, error) {
	if err := copyFile(selfPath(), filepath.Join(rootDir, "koto-init"), 0o755); err != nil {
		return "", 0, fail(exitBuild, "install /koto-init: %v", err)
	}
	if _, err := lookTool("mksquashfs"); err != nil {
		return "", 0, err
	}
	cmd := exec.Command("mksquashfs", rootDir, outFile, "-comp", "zstd", "-noappend", "-no-progress", "-quiet")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", 0, fail(exitBuild, "mksquashfs: %v\n%s", err, strings.TrimSpace(string(out)))
	}
	digest, err := sha256File(outFile)
	if err != nil {
		return "", 0, fail(exitBuild, "digest: %v", err)
	}
	st, err := os.Stat(outFile)
	if err != nil {
		return "", 0, fail(exitBuild, "stat rootfs: %v", err)
	}
	return digest, st.Size(), nil
}

// ociConfig is the subset of the Docker/OCI image config koto maps.
type ociConfig struct {
	Config struct {
		Env          []string          `json:"Env"`
		Cmd          []string          `json:"Cmd"`
		Entrypoint   []string          `json:"Entrypoint"`
		User         string            `json:"User"`
		WorkingDir   string            `json:"WorkingDir"`
		ExposedPorts map[string]any    `json:"ExposedPorts"`
		Volumes      map[string]any    `json:"Volumes"`
		Labels       map[string]string `json:"Labels"`
		StopSignal   string            `json:"StopSignal"`
	} `json:"config"`
}

func configFromOCI(c ociConfig) imageConfig {
	ic := imageConfig{
		Env:        c.Config.Env,
		Cmd:        c.Config.Cmd,
		Entrypoint: c.Config.Entrypoint,
		User:       c.Config.User,
		WorkingDir: c.Config.WorkingDir,
		StopSignal: c.Config.StopSignal,
		Labels:     c.Config.Labels,
	}
	for p := range c.Config.ExposedPorts {
		ic.Exposed = append(ic.Exposed, p)
	}
	sort.Strings(ic.Exposed)
	for v := range c.Config.Volumes {
		ic.Volumes = append(ic.Volumes, v)
	}
	sort.Strings(ic.Volumes)
	return ic
}

func applyYMLRuntime(ic *imageConfig, y *kotoYML) {
	if y == nil {
		return
	}
	if len(y.Command) > 0 {
		ic.Cmd = y.Command
	}
	if len(y.Entrypoint) > 0 {
		ic.Entrypoint = y.Entrypoint
	}
	if y.User != "" {
		ic.User = y.User
	}
	if y.WorkingDir != "" {
		ic.WorkingDir = y.WorkingDir
	}
	if y.StopSignal != "" {
		ic.StopSignal = y.StopSignal
	}
	if len(y.Expose) > 0 {
		ic.Exposed = y.Expose
	}
	for k, v := range y.Environment {
		ic.Env = append(ic.Env, k+"="+v)
	}
}

func cmdBuild(rest []string) error {
	var dockerfile, tag, target string
	var buildArgs []string
	var noCache bool
	fs := newFlags()
	fs.Str("f,file", &dockerfile)
	fs.Str("t,tag", &tag)
	fs.Str("target", &target)
	fs.Slice("build-arg", &buildArgs)
	fs.Bool("no-cache", &noCache)
	fs.Plan("railpack", "Building straight from a git URL with Railpack is planned after v1.")
	args, err := fs.parse(rest, usageByCmd["build"])
	if err != nil {
		return err
	}
	contextDir := "."
	if len(args) > 1 {
		return fail(exitUsage, "build takes at most one CONTEXT")
	}
	if len(args) == 1 {
		contextDir = args[0]
	}
	if strings.Contains(contextDir, "://") || strings.HasPrefix(contextDir, "github.com/") {
		return notBuilt("building from a git URL", "koto build github.com/OWNER/REPO --railpack is planned after v1.")
	}
	contextDir, err = filepath.Abs(contextDir)
	if err != nil {
		return fail(exitUsage, "bad context: %v", err)
	}
	var y *kotoYML
	if fileExists(filepath.Join(contextDir, "koto.yml")) {
		y, err = loadKotoYML(filepath.Join(contextDir, "koto.yml"))
		if err != nil {
			return err
		}
		for _, s := range y.Unused {
			logf("warning: koto.yml section %q is used by features that are not built yet; ignoring it", s)
		}
	}
	if dockerfile == "" {
		if y != nil && y.BuildDockerfile != "" {
			dockerfile = filepath.Join(contextDir, y.BuildDockerfile)
		} else {
			dockerfile = filepath.Join(contextDir, "Dockerfile")
		}
	}
	if !fileExists(dockerfile) {
		return fail(exitUsage, "no Dockerfile at %s. koto build needs a Dockerfile; koto convert (prebuilt images) is not built yet.", dockerfile)
	}
	if tag == "" && y != nil && y.Name != "" {
		tag = y.Name
		if y.Tag != "" {
			tag += ":" + y.Tag
		}
	}
	if tag == "" {
		return fail(exitUsage, "no image name: use -t NAME:TAG or set name/tag in koto.yml")
	}
	ref, err := parseImageRef(tag)
	if err != nil {
		return err
	}
	if target == "" && y != nil {
		target = y.BuildTarget
	}

	// host tools
	builder := ""
	for _, b := range []string{"docker", "buildah"} {
		if p, err := exec.LookPath(b); err == nil {
			builder = p
			break
		}
	}
	if builder == "" {
		return fail(exitHost, "missing tool: koto build needs docker or buildah on the host (plus skopeo, umoci, mksquashfs); run koto doctor")
	}
	for _, t := range []string{"skopeo", "umoci", "mksquashfs"} {
		if _, err := lookTool(t); err != nil {
			return err
		}
	}
	if err := ensureHome(); err != nil {
		return err
	}
	tmp := statePath("tmp", "build-"+randSuffix(8))
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return fail(exitFailed, "%v", err)
	}
	buildTag := "koto-build-" + randSuffix(8)
	defer func() {
		_ = os.RemoveAll(tmp)
		if strings.HasSuffix(builder, "docker") {
			_ = exec.Command(builder, "rmi", buildTag).Run()
		}
	}()

	outf("building %s from %s", ref.String(), dockerfile)
	bargs := []string{"build"}
	if strings.HasSuffix(builder, "buildah") {
		bargs = []string{"bud"}
	}
	if noCache {
		bargs = append(bargs, "--no-cache")
	}
	if target != "" {
		bargs = append(bargs, "--target", target)
	}
	for _, ba := range buildArgs {
		bargs = append(bargs, "--build-arg", ba)
	}
	bargs = append(bargs, "-t", buildTag, "-f", dockerfile, contextDir)
	bcmd := exec.Command(builder, bargs...)
	bcmd.Stdout, bcmd.Stderr = os.Stderr, os.Stderr
	if err := bcmd.Run(); err != nil {
		return fail(exitBuild, "build failed: %v", err)
	}

	outf("unpacking layers")
	ociDir := filepath.Join(tmp, "oci")
	srcRef := "docker-daemon:" + buildTag + ":latest"
	if strings.HasSuffix(builder, "buildah") {
		srcRef = "containers-storage:localhost/" + buildTag + ":latest"
	}
	if err := runTool("skopeo", "copy", srcRef, "oci:"+ociDir+":work"); err != nil {
		return err
	}
	cfgOut, err := runToolOut("skopeo", "inspect", "--config", "oci:"+ociDir+":work")
	if err != nil {
		return err
	}
	var oc ociConfig
	if err := json.Unmarshal([]byte(cfgOut), &oc); err != nil {
		return fail(exitBuild, "cannot read image config: %v", err)
	}
	bundle := filepath.Join(tmp, "bundle")
	if err := runTool("umoci", "unpack", "--image", ociDir+":work", bundle); err != nil {
		return err
	}
	rootDir := filepath.Join(bundle, "rootfs")
	if y != nil && len(y.FilterRemove) > 0 {
		outf("stripping %s", strings.Join(y.FilterRemove, " "))
		removeInRootfs(rootDir, y.FilterRemove, y.FilterKeep)
	}
	ensureGuestDirs(rootDir)
	outf("installing /koto-init")
	outf("packing squashfs (zstd)")
	squash := filepath.Join(tmp, "rootfs.squashfs")
	digest, size, err := packRootfs(rootDir, squash)
	if err != nil {
		return err
	}
	ic := configFromOCI(oc)
	applyYMLRuntime(&ic, y)
	img := &kotoImage{
		Name: ref.Repo, Registry: ref.Registry, Tag: ref.Tag,
		ID: shortDigest(digest), Digest: digest, Size: size,
		Created: nowStamp(), Config: ic,
		History: []historyStep{
			{Step: "dockerfile build", Size: dirSize(rootDir)},
			{Step: "filter + /koto-init", Size: 0},
			{Step: "pack squashfs (zstd)", Size: size},
		},
	}
	_ = os.RemoveAll(img.dir())
	if err := os.MkdirAll(img.dir(), 0o700); err != nil {
		return fail(exitFailed, "%v", err)
	}
	if err := copyFile(squash, img.rootfs(), 0o600); err != nil {
		return fail(exitFailed, "%v", err)
	}
	if err := saveImage(img); err != nil {
		return fail(exitFailed, "%v", err)
	}
	emitEvent("image", img.ref().String(), "build", "")
	outf("%s  %s…  %s", img.ref().String(), shortDigest(digest), humanSize(size))
	return nil
}

// ---------------------------------------------------------------------------
// push / pull — koto images travel as OCI artifacts (rootfs + config in one
// tar layer). There is no default registry.

func resolveRegistryRef(s string) (imageRef, error) {
	ref, err := parseImageRef(s)
	if err != nil {
		return imageRef{}, err
	}
	if ref.Registry == "" {
		reg := defaultRegistry()
		if reg == "" {
			return imageRef{}, fail(exitUsage, "no default registry: use REGISTRY/REPO:TAG, or set KOTO_REGISTRY (koto config set is not built yet)")
		}
		ref.Registry = reg
	}
	return ref, nil
}

func ociBlob(dir, digest string) string {
	return filepath.Join(dir, "blobs", "sha256", strings.TrimPrefix(digest, "sha256:"))
}

func writeOCIBlob(dir string, data []byte) (string, int64) {
	sum := sha256.Sum256(data)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	p := ociBlob(dir, digest)
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	_ = os.WriteFile(p, data, 0o600)
	return digest, int64(len(data))
}

func cmdPush(rest []string) error {
	args, err := newFlags().parse(rest, usageByCmd["push"])
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return fail(exitUsage, "usage: koto push REGISTRY/REPO:TAG")
	}
	ref, err := resolveRegistryRef(args[0])
	if err != nil {
		return err
	}
	img, err := loadImage(ref)
	if err != nil {
		// try without the registry part (local name)
		img, err = loadImage(imageRef{Repo: ref.Repo, Tag: ref.Tag})
		if err != nil {
			return notFound("image", args[0])
		}
	}
	if _, err := lookTool("skopeo"); err != nil {
		return err
	}
	if err := ensureHome(); err != nil {
		return err
	}
	tmp := statePath("tmp", "push-"+randSuffix(8))
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return fail(exitFailed, "%v", err)
	}
	defer os.RemoveAll(tmp)

	// one tar layer with image.json + rootfs.squashfs
	var layerBuf bytes.Buffer
	if err := tarDir(&layerBuf, img.dir()); err != nil {
		return fail(exitFailed, "pack image: %v", err)
	}
	layerDigest, layerSize := writeOCIBlob(tmp, layerBuf.Bytes())
	cfgData, err := json.Marshal(img)
	if err != nil {
		return fail(exitFailed, "%v", err)
	}
	cfgDigest, cfgSize := writeOCIBlob(tmp, cfgData)
	manifest := map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.manifest.v1+json",
		"config": map[string]any{
			"mediaType": "application/vnd.oci.image.config.v1+json",
			"digest":    cfgDigest, "size": cfgSize,
		},
		"layers": []any{map[string]any{
			"mediaType": "application/vnd.oci.image.layer.v1.tar",
			"digest":    layerDigest, "size": layerSize,
		}},
		"annotations": map[string]string{"org.koto.image": img.ref().String()},
	}
	mData, _ := json.Marshal(manifest)
	mDigest, mSize := writeOCIBlob(tmp, mData)
	index := map[string]any{
		"schemaVersion": 2,
		"manifests": []any{map[string]any{
			"mediaType": "application/vnd.oci.image.manifest.v1+json",
			"digest":    mDigest, "size": mSize,
			"annotations": map[string]string{"org.opencontainers.image.ref.name": ref.Tag},
		}},
	}
	iData, _ := json.Marshal(index)
	_ = os.WriteFile(filepath.Join(tmp, "index.json"), iData, 0o600)
	_ = os.WriteFile(filepath.Join(tmp, "oci-layout"), []byte(`{"imageLayoutVersion":"1.0.0"}`), 0o600)

	sargs := []string{"copy"}
	if u, t, ok := registryCreds(ref.Registry); ok {
		sargs = append(sargs, "--dest-creds", u+":"+t)
	}
	sargs = append(sargs, "oci:"+tmp+":"+ref.Tag, "docker://"+ref.String())
	if err := runTool("skopeo", sargs...); err != nil {
		return err
	}
	emitEvent("image", ref.String(), "push", "")
	outf("%s  %s", ref.String(), mDigest)
	return nil
}

func cmdPull(rest []string) error {
	args, err := newFlags().parse(rest, usageByCmd["pull"])
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return fail(exitUsage, "usage: koto pull REGISTRY/REPO:TAG")
	}
	ref, err := resolveRegistryRef(args[0])
	if err != nil {
		return err
	}
	if _, err := lookTool("skopeo"); err != nil {
		return err
	}
	if err := ensureHome(); err != nil {
		return err
	}
	tmp := statePath("tmp", "pull-"+randSuffix(8))
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return fail(exitFailed, "%v", err)
	}
	defer os.RemoveAll(tmp)
	outf("pulling %s", ref.String())
	sargs := []string{"copy"}
	if u, t, ok := registryCreds(ref.Registry); ok {
		sargs = append(sargs, "--src-creds", u+":"+t)
	}
	sargs = append(sargs, "docker://"+ref.String(), "oci:"+tmp+":pull")
	if err := runTool("skopeo", sargs...); err != nil {
		return err
	}
	var index struct {
		Manifests []struct {
			Digest string `json:"digest"`
		} `json:"manifests"`
	}
	if err := readJSON(filepath.Join(tmp, "index.json"), &index); err != nil || len(index.Manifests) == 0 {
		return fail(exitFailed, "pulled layout has no manifest")
	}
	var manifest struct {
		Layers []struct {
			Digest string `json:"digest"`
		} `json:"layers"`
	}
	if err := readJSON(ociBlob(tmp, index.Manifests[0].Digest), &manifest); err != nil || len(manifest.Layers) == 0 {
		return fail(exitFailed, "pulled manifest has no layers (is this a koto image?)")
	}
	unpack := filepath.Join(tmp, "unpack")
	if err := os.MkdirAll(unpack, 0o700); err != nil {
		return fail(exitFailed, "%v", err)
	}
	lf, err := os.Open(ociBlob(tmp, manifest.Layers[0].Digest))
	if err != nil {
		return fail(exitFailed, "%v", err)
	}
	defer lf.Close()
	if err := extractTar(lf, unpack); err != nil {
		return fail(exitFailed, "unpack: %v", err)
	}
	var img kotoImage
	if err := readJSON(filepath.Join(unpack, "image.json"), &img); err != nil {
		return fail(exitFailed, "pulled image has no image.json (is this a koto image?)")
	}
	digest, err := sha256File(filepath.Join(unpack, "rootfs.squashfs"))
	if err != nil {
		return fail(exitFailed, "verify: %v", err)
	}
	if digest != img.Digest {
		return fail(exitFailed, "digest mismatch: rootfs is %s, recorded %s", digest, img.Digest)
	}
	img.Name, img.Registry, img.Tag = ref.Repo, ref.Registry, ref.Tag
	_ = os.RemoveAll(img.dir())
	if err := os.MkdirAll(img.dir(), 0o700); err != nil {
		return fail(exitFailed, "%v", err)
	}
	if err := copyFile(filepath.Join(unpack, "rootfs.squashfs"), img.rootfs(), 0o600); err != nil {
		return fail(exitFailed, "%v", err)
	}
	if err := saveImage(&img); err != nil {
		return fail(exitFailed, "%v", err)
	}
	emitEvent("image", img.ref().String(), "pull", "digest verified")
	outf("%s  %s…  %s", img.ref().String(), shortDigest(img.Digest), humanSize(img.Size))
	return nil
}

// ---------------------------------------------------------------------------
// token (login/logout will alias this)

func cmdToken(rest []string) error {
	var username string
	fs := newFlags()
	fs.Str("username,u", &username)
	args, err := fs.parse(rest, usageByCmd["token"])
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return fail(exitUsage, "usage: koto token REGISTRY | ls | rm REGISTRY")
	}
	tokens := loadTokens()
	switch args[0] {
	case "ls":
		var hosts []string
		for h := range tokens {
			hosts = append(hosts, h)
		}
		sort.Strings(hosts)
		for _, h := range hosts {
			outf("%s\t%s", h, tokens[h].Username)
		}
		return nil
	case "rm":
		if len(args) != 2 {
			return fail(exitUsage, "usage: koto token rm REGISTRY")
		}
		delete(tokens, args[1])
		if err := saveTokens(tokens); err != nil {
			return fail(exitFailed, "%v", err)
		}
		outf("%s", args[1])
		return nil
	}
	if len(args) != 1 {
		return fail(exitUsage, "usage: koto token REGISTRY [--username U]")
	}
	registry := args[0]
	fmt.Fprint(os.Stderr, "Token: ")
	r := bufio.NewReader(os.Stdin)
	line, err := r.ReadString('\n')
	if err != nil && line == "" {
		return fail(exitUsage, "no token on stdin (you can also set KOTO_TOKEN)")
	}
	tok := strings.TrimSpace(line)
	if tok == "" {
		return fail(exitUsage, "empty token")
	}
	if username == "" {
		username = "koto"
	}
	tokens[registry] = registryToken{Username: username, Token: tok}
	if err := saveTokens(tokens); err != nil {
		return fail(exitFailed, "%v", err)
	}
	outf("%s", registry)
	return nil
}

// ---------------------------------------------------------------------------
// run / create

func mergeCommand(img *kotoImage, override []string) []string {
	cmd := img.Config.Cmd
	if len(override) > 0 {
		cmd = override
	}
	var out []string
	out = append(out, img.Config.Entrypoint...)
	out = append(out, cmd...)
	return out
}

func mergeEnv(imageEnv, extra []string) []string {
	m := map[string]string{}
	var order []string
	for _, kv := range append(append([]string{}, imageEnv...), extra...) {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if _, seen := m[k]; !seen {
			order = append(order, k)
		}
		m[k] = kv
	}
	var out []string
	for _, k := range order {
		out = append(out, m[k])
	}
	return out
}

func parsePort(s string) (portMap, error) {
	body, proto, _ := strings.Cut(s, "/")
	if proto == "" {
		proto = "tcp"
	}
	if proto != "tcp" && proto != "udp" {
		return portMap{}, fail(exitUsage, "invalid port %q: proto must be tcp or udp", s)
	}
	h, g, ok := strings.Cut(body, ":")
	if !ok {
		return portMap{}, fail(exitUsage, "invalid port %q (want HOST:GUEST[/tcp or /udp])", s)
	}
	hp, err1 := strconv.Atoi(h)
	gp, err2 := strconv.Atoi(g)
	if err1 != nil || err2 != nil || hp < 1 || hp > 65535 || gp < 1 || gp > 65535 {
		return portMap{}, fail(exitUsage, "invalid port %q", s)
	}
	return portMap{Host: hp, Guest: gp, Proto: proto}, nil
}

func parseMount(s string) (vmMount, error) {
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return vmMount{}, fail(exitUsage, "invalid mount %q (want SRC:DST[:ro])", s)
	}
	m := vmMount{Dest: parts[1]}
	if len(parts) == 3 {
		if parts[2] != "ro" && parts[2] != "rw" {
			return vmMount{}, fail(exitUsage, "invalid mount option %q (ro or rw)", parts[2])
		}
		m.RO = parts[2] == "ro"
	}
	src := parts[0]
	if strings.HasPrefix(src, "/") || strings.HasPrefix(src, "./") || strings.HasPrefix(src, "../") || src == "." || strings.HasPrefix(src, "~/") {
		if strings.HasPrefix(src, "~/") {
			src = filepath.Join(os.Getenv("HOME"), src[2:])
		}
		abs, err := filepath.Abs(src)
		if err != nil {
			return vmMount{}, fail(exitUsage, "invalid host path %q", src)
		}
		st, err := os.Stat(abs)
		if err != nil || !st.IsDir() {
			return vmMount{}, fail(exitUsage, "host folder %q does not exist (host mounts are folders, packed into a drive at start)", abs)
		}
		m.HostPath = abs
	} else {
		if _, err := loadVolume(src); err != nil {
			return vmMount{}, err
		}
		m.Volume = src
	}
	if !strings.HasPrefix(m.Dest, "/") {
		return vmMount{}, fail(exitUsage, "mount destination %q must be absolute", m.Dest)
	}
	return m, nil
}

func parseTmpfs(s string) (tmpfsMount, error) {
	path, opts, _ := strings.Cut(s, ":")
	t := tmpfsMount{Path: path}
	if !strings.HasPrefix(path, "/") {
		return t, fail(exitUsage, "tmpfs path %q must be absolute", path)
	}
	if opts != "" {
		for _, o := range strings.Split(opts, ",") {
			k, v, ok := strings.Cut(o, "=")
			if ok && k == "size" {
				b, err := parseSize(v)
				if err != nil {
					return t, err
				}
				t.SizeBytes = b
			}
		}
	}
	return t, nil
}

func readEnvFile(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fail(exitUsage, "cannot read --env-file %s: %v", path, err)
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.Contains(line, "=") {
			return nil, fail(exitUsage, "invalid env line %q (want K=V)", line)
		}
		out = append(out, line)
	}
	return out, nil
}

func ensureDefaultNetwork() (*kotoNetwork, error) {
	if n, err := loadNetwork(defaultNetworkName); err == nil {
		return n, nil
	}
	n := &kotoNetwork{
		Name: defaultNetworkName, Subnet: defaultSubnet, Gateway: defaultGateway,
		Mode: "bridge", Bridge: defaultBridge, Created: nowStamp(),
	}
	if err := saveNetwork(n); err != nil {
		return nil, fail(exitFailed, "%v", err)
	}
	return n, nil
}

func cmdRun(rest []string, start bool) error {
	var detach, autoRemove bool
	var name, hostname, network, ip, restart, envFile, memoryStr string
	var cpus int
	var envs, ports, vols, tmpfsSpecs, labels []string
	fs := newFlags()
	fs.Bool("d,detach", &detach)
	fs.Bool("rm", &autoRemove)
	fs.Str("name", &name)
	fs.Str("hostname", &hostname)
	fs.Int("cpus", &cpus)
	fs.Str("memory", &memoryStr)
	fs.Slice("e,env", &envs)
	fs.Str("env-file", &envFile)
	fs.Slice("p,publish", &ports)
	fs.Slice("v,volume", &vols)
	fs.Slice("tmpfs", &tmpfsSpecs)
	fs.Str("network,net", &network)
	fs.Str("ip", &ip)
	fs.Str("restart", &restart)
	fs.Slice("label,l", &labels)
	fs.Plan("cpu-template,smt,hugepages,balloon,mem-hotplug,disk-size,net-rx-limit,net-tx-limit,disk-iops,disk-bw,entropy,mmds,kernel-arg,user,u,workdir,w,entrypoint,stop-signal,stop-timeout,liveness,readiness,startup,autostart,secret,config,cpuset,cpu-shares,log-max-size,log-keep,egress",
		"This run flag is specified for v1 but not built yet.")
	fs.Plan("spread,require", "Placement across machines is planned after v1.")
	fs.StopAtPositional()
	usage := usageByCmd["run"]
	if !start {
		usage = usageByCmd["create"]
	}
	args, err := fs.parse(rest, usage)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return fail(exitUsage, "usage: koto %s [flags] IMAGE [COMMAND...]", map[bool]string{true: "run", false: "create"}[start])
	}
	img, err := resolveImage(args[0])
	if err != nil {
		return err
	}
	command := mergeCommand(img, args[1:])
	if len(command) == 0 {
		return fail(exitUsage, "no command: the image has no CMD/ENTRYPOINT and no COMMAND was given")
	}
	if name == "" {
		base := img.Name
		if i := strings.LastIndex(base, "/"); i >= 0 {
			base = base[i+1:]
		}
		name = base + "-" + randSuffix(4)
	}
	if err := validName("vm", name); err != nil {
		return err
	}
	if fileExists(vmJSONPath(name)) {
		return fail(exitFailed, "vm %q already exists", name)
	}
	if hostname == "" {
		hostname = name
	}
	if network == "" {
		network = defaultNetworkName
	}
	if restart == "" {
		restart = "no"
	}
	if restart != "no" && restart != "on-failure" && restart != "always" {
		return fail(exitUsage, "invalid --restart %q (no, on-failure or always)", restart)
	}
	// size: flags > profile > defaults (1 vCPU, 256MiB)
	memMiB := 256
	if cpus == 0 {
		cpus = 1
	}
	if pname := loadHostConfig().Profile; pname != "" {
		if p, err := loadProfile(pname); err == nil {
			if cpus == 1 {
				cpus = p.CPUs
			}
			memMiB = p.MemoryMiB
		}
	}
	if memoryStr != "" {
		memMiB, err = parseMemory(memoryStr)
		if err != nil {
			return err
		}
	}
	if cpus < 1 || cpus > 32 {
		return fail(exitUsage, "invalid --cpus %d (1..32)", cpus)
	}
	labelMap := map[string]string{}
	for _, l := range labels {
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			return fail(exitUsage, "invalid --label %q (want K=V)", l)
		}
		labelMap[k] = v
	}
	env := append([]string{}, envs...)
	if envFile != "" {
		fileEnv, err := readEnvFile(envFile)
		if err != nil {
			return err
		}
		env = append(fileEnv, env...)
	}
	var portMaps []portMap
	for _, p := range ports {
		pm, err := parsePort(p)
		if err != nil {
			return err
		}
		portMaps = append(portMaps, pm)
	}
	var mounts []vmMount
	for _, m := range vols {
		vm, err := parseMount(m)
		if err != nil {
			return err
		}
		mounts = append(mounts, vm)
	}
	var tmpfsMounts []tmpfsMount
	for _, t := range tmpfsSpecs {
		tm, err := parseTmpfs(t)
		if err != nil {
			return err
		}
		tmpfsMounts = append(tmpfsMounts, tm)
	}
	v := &kotoVM{
		Name: name, Hostname: hostname, Image: img.ref().String(),
		State: "created", CPUs: cpus, MemoryMiB: memMiB,
		Env: mergeEnv(img.Config.Env, env), Command: args[1:],
		Labels: labelMap, Ports: portMaps, Mounts: mounts, Tmpfs: tmpfsMounts,
		Network: network, Restart: restart, AutoRemove: autoRemove,
		CreatedAt: nowStamp(), MAC: macFor(name),
	}
	if network != "none" {
		var n *kotoNetwork
		if network == defaultNetworkName {
			n, err = ensureDefaultNetwork()
		} else {
			n, err = loadNetwork(network)
		}
		if err != nil {
			return err
		}
		if ip == "" {
			ip, err = nextFreeIP(n)
			if err != nil {
				return err
			}
		} else {
			_, ipnet, err := net.ParseCIDR(n.Subnet)
			if err != nil || !ipnet.Contains(net.ParseIP(ip)) || ip == n.Gateway {
				return fail(exitUsage, "--ip %s is not a free address inside %s (%s)", ip, n.Name, n.Subnet)
			}
			for _, other := range listVMs() {
				if other.Network == n.Name && other.IP == ip {
					return fail(exitFailed, "ip %s is already used by vm %s", ip, other.Name)
				}
			}
		}
		v.IP = ip
		n.Members = appendUnique(n.Members, name)
		_ = saveNetwork(n)
	} else if ip != "" {
		return fail(exitUsage, "--ip needs a network (not none)")
	}
	if err := os.MkdirAll(vmDir(name), 0o700); err != nil {
		return fail(exitFailed, "%v", err)
	}
	if err := saveVM(v); err != nil {
		return fail(exitFailed, "%v", err)
	}
	emitEvent("vm", name, "create", img.ref().String())
	if !start {
		outf("%s", name)
		return nil
	}
	if err := startVM(v, !detach); err != nil {
		return err
	}
	if detach {
		outf("%s", name)
	}
	return nil
}

func appendUnique(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}

func removeString(list []string, s string) []string {
	var out []string
	for _, x := range list {
		if x != s {
			out = append(out, x)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// start / stop / restart / kill / pause / unpause / wait / rm / rename

func cmdStart(rest []string) error {
	args, err := newFlags().parse(rest, usageByCmd["start"])
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return fail(exitUsage, "usage: koto start NAME...")
	}
	for _, name := range args {
		v, err := loadVM(name)
		if err != nil {
			return err
		}
		if v.State == "running" || v.State == "paused" {
			return fail(exitFailed, "vm %s is already running", name)
		}
		if err := startVM(v, false); err != nil {
			return err
		}
		outf("%s", name)
	}
	return nil
}

func stopOne(v *kotoVM, timeout int) error {
	if v.State == "created" || v.State == "exited" {
		return nil
	}
	img, err := resolveImage(v.Image)
	if err != nil {
		return err
	}
	if v.State == "paused" {
		_ = fcSetState(v, "Resumed")
	}
	v.StopRequested = true
	_ = saveVM(v)
	sig := img.Config.StopSignal
	if sig == "" {
		sig = "SIGTERM"
	}
	_ = agentSignal(v, sig)
	deadline := time.Now().Add(time.Duration(timeout) * time.Second)
	for time.Now().Before(deadline) {
		v, err = loadVM(v.Name)
		if err != nil {
			return err
		}
		if v.State == "exited" {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	killFC(v)
	for i := 0; i < 15; i++ {
		v, _ = loadVM(v.Name)
		if v == nil || v.State == "exited" {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return nil
}

func cmdStop(rest []string) error {
	timeout := 10
	fs := newFlags()
	fs.Int("t,time", &timeout)
	args, err := fs.parse(rest, usageByCmd["stop"])
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return fail(exitUsage, "usage: koto stop [-t SECONDS] NAME...")
	}
	for _, name := range args {
		v, err := loadVM(name)
		if err != nil {
			return err
		}
		if err := stopOne(v, timeout); err != nil {
			return err
		}
		emitEvent("vm", name, "stop", "")
		outf("%s", name)
	}
	return nil
}

func cmdRestart(rest []string) error {
	timeout := 10
	fs := newFlags()
	fs.Int("t,time", &timeout)
	args, err := fs.parse(rest, usageByCmd["restart"])
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return fail(exitUsage, "usage: koto restart NAME...")
	}
	for _, name := range args {
		v, err := loadVM(name)
		if err != nil {
			return err
		}
		if err := stopOne(v, timeout); err != nil {
			return err
		}
		v, err = loadVM(name)
		if err != nil {
			return err
		}
		if err := startVM(v, false); err != nil {
			return err
		}
		emitEvent("vm", name, "restart", "")
		outf("%s", name)
	}
	return nil
}

func cmdKill(rest []string) error {
	sig := "KILL"
	fs := newFlags()
	fs.Str("s,signal", &sig)
	args, err := fs.parse(rest, usageByCmd["kill"])
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return fail(exitUsage, "usage: koto kill [-s SIGNAL] NAME...")
	}
	for _, name := range args {
		v, err := loadVM(name)
		if err != nil {
			return err
		}
		if v.State != "running" && v.State != "paused" {
			return fail(exitFailed, "vm %s is not running", name)
		}
		v.StopRequested = true
		_ = saveVM(v)
		if v.State == "paused" {
			_ = fcSetState(v, "Resumed")
		}
		if err := agentSignal(v, sig); err != nil {
			killFC(v)
		}
		emitEvent("vm", name, "kill", sig)
		outf("%s", name)
	}
	return nil
}

func cmdPause(rest []string) error   { return pauseUnpause(rest, true) }
func cmdUnpause(rest []string) error { return pauseUnpause(rest, false) }

func pauseUnpause(rest []string, pause bool) error {
	usage, verb, want, next := usageByCmd["pause"], "pause", "running", "paused"
	if !pause {
		usage, verb, want, next = usageByCmd["unpause"], "unpause", "paused", "running"
	}
	args, err := newFlags().parse(rest, usage)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return fail(exitUsage, "usage: koto %s NAME...", verb)
	}
	for _, name := range args {
		v, err := loadVM(name)
		if err != nil {
			return err
		}
		if v.State != want {
			return fail(exitFailed, "vm %s is %s, not %s", name, v.State, want)
		}
		state := "Resumed"
		if pause {
			state = "Paused"
		}
		if err := fcSetState(v, state); err != nil {
			return err
		}
		v.State = next
		_ = saveVM(v)
		emitEvent("vm", name, verb, "")
		outf("%s", name)
	}
	return nil
}

func cmdWait(rest []string) error {
	args, err := newFlags().parse(rest, usageByCmd["wait"])
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return fail(exitUsage, "usage: koto wait NAME...")
	}
	for _, name := range args {
		for {
			v, err := loadVM(name)
			if err != nil {
				return err
			}
			if v.State == "exited" {
				code := 0
				if v.ExitCode != nil {
					code = *v.ExitCode
				}
				outf("%d", code)
				break
			}
			time.Sleep(300 * time.Millisecond)
		}
	}
	return nil
}

func cleanupVM(v *kotoVM) {
	portsDown(v)
	if v.Network != "none" {
		vmNetDown(v)
		if n, err := loadNetwork(v.Network); err == nil {
			n.Members = removeString(n.Members, v.Name)
			_ = saveNetwork(n)
		}
	}
	_ = os.RemoveAll(vmDir(v.Name))
	emitEvent("vm", v.Name, "rm", "")
}

func cmdRm(rest []string) error {
	var force bool
	fs := newFlags()
	fs.Bool("f,force", &force)
	args, err := fs.parse(rest, usageByCmd["rm"])
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return fail(exitUsage, "usage: koto rm [-f] NAME...")
	}
	for _, name := range args {
		v, err := loadVM(name)
		if err != nil {
			return err
		}
		if v.State == "running" || v.State == "paused" {
			if !force {
				return fail(exitFailed, "vm %s is running; stop it first or use -f", name)
			}
			v.StopRequested = true
			_ = saveVM(v)
			killFC(v)
			time.Sleep(500 * time.Millisecond)
			v, _ = loadVM(name)
		}
		if err := confirm(force, "remove vm "+name); err != nil {
			return err
		}
		cleanupVM(v)
		outf("%s", name)
	}
	return nil
}

func cmdRename(rest []string) error {
	args, err := newFlags().parse(rest, usageByCmd["rename"])
	if err != nil {
		return err
	}
	if len(args) != 2 {
		return fail(exitUsage, "usage: koto rename OLD NEW")
	}
	old, newName := args[0], args[1]
	v, err := loadVM(old)
	if err != nil {
		return err
	}
	if err := validName("vm", newName); err != nil {
		return err
	}
	if v.State == "running" || v.State == "paused" {
		return fail(exitFailed, "stop vm %s before renaming (its sockets and drives live under its name)", old)
	}
	if fileExists(vmJSONPath(newName)) {
		return fail(exitFailed, "vm %q already exists", newName)
	}
	if err := os.Rename(vmDir(old), vmDir(newName)); err != nil {
		return fail(exitFailed, "rename: %v", err)
	}
	v.Name = newName
	if err := saveVM(v); err != nil {
		return fail(exitFailed, "rename: %v", err)
	}
	if n, err := loadNetwork(v.Network); err == nil {
		n.Members = appendUnique(removeString(n.Members, old), newName)
		_ = saveNetwork(n)
	}
	emitEvent("vm", newName, "rename", "from "+old)
	outf("%s", newName)
	return nil
}

// ---------------------------------------------------------------------------
// ps / logs / inspect / events

func cmdPS(rest []string) error {
	var all bool
	var lf listFlags
	fs := newFlags()
	fs.Bool("a,all", &all)
	addListFlags(fs, &lf)
	fs.Plan("selector", "Label selectors are specified for v1 but not built yet; use --filter label=K=V.")
	args, err := fs.parse(rest, usageByCmd["ps"])
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return fail(exitUsage, "ps takes no arguments")
	}
	var rows []map[string]any
	for _, v := range listVMs() {
		if !all && v.State != "running" && v.State != "paused" {
			continue
		}
		rows = append(rows, map[string]any{
			"Name": v.Name, "Image": v.Image, "State": v.State,
			"CPUs": v.CPUs, "Memory": fmt.Sprintf("%dMiB", v.MemoryMiB),
			"Ports": v.portsString(), "IP": v.IP, "Labels": v.Labels,
			"CreatedAt": v.CreatedAt,
		})
	}
	cols := []column{{"Name", "NAME"}, {"Image", "IMAGE"}, {"State", "STATE"}, {"CPUs", "CPUS"}, {"Memory", "MEMORY"}, {"Ports", "PORTS"}, {"IP", "IP"}}
	return renderRows(rows, cols, lf, "Name")
}

// console lines are stored as "<rfc3339nano> <text>"; -t shows the stamp.
func printConsoleLine(line string, timestamps bool) {
	if timestamps {
		outf("%s", line)
		return
	}
	if i := strings.IndexByte(line, ' '); i > 0 && strings.Contains(line[:i], "T") {
		outf("%s", line[i+1:])
		return
	}
	outf("%s", line)
}

func cmdLogs(rest []string) error {
	var follow, timestamps bool
	var tail string
	fs := newFlags()
	fs.Bool("f,follow", &follow)
	fs.Bool("t,timestamps", &timestamps)
	fs.Str("tail", &tail)
	fs.Plan("since,grep,source,export", "Log filtering and export are specified for v1 but not built yet.")
	args, err := fs.parse(rest, usageByCmd["logs"])
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return fail(exitUsage, "usage: koto logs [-f] [-t] [--tail N] NAME")
	}
	name := args[0]
	if _, err := loadVM(name); err != nil {
		return err
	}
	tailN := -1
	if tail != "" && tail != "all" {
		tailN, err = strconv.Atoi(tail)
		if err != nil || tailN < 0 {
			return fail(exitUsage, "invalid --tail %q (a number or all)", tail)
		}
	}
	path := vmConsolePath(name)
	data, _ := os.ReadFile(path)
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}
	if tailN >= 0 && tailN < len(lines) {
		lines = lines[len(lines)-tailN:]
	}
	for _, l := range lines {
		printConsoleLine(l, timestamps)
	}
	if !follow {
		return nil
	}
	offset := int64(len(data))
	buf := ""
	for {
		v, err := loadVM(name)
		if err != nil {
			return err
		}
		f, err := os.Open(path)
		if err == nil {
			_, _ = f.Seek(offset, io.SeekStart)
			chunk, _ := io.ReadAll(f)
			f.Close()
			if len(chunk) > 0 {
				offset += int64(len(chunk))
				buf += string(chunk)
				for {
					i := strings.IndexByte(buf, '\n')
					if i < 0 {
						break
					}
					printConsoleLine(buf[:i], timestamps)
					buf = buf[i+1:]
				}
			}
		}
		if v.State == "exited" && buf == "" {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func cmdInspect(rest []string) error {
	var format string
	fs := newFlags()
	fs.Str("f,format", &format)
	args, err := fs.parse(rest, usageByCmd["inspect"])
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return fail(exitUsage, "usage: koto inspect [-f FORMAT] NAME...")
	}
	var objs []any
	for _, name := range args {
		if v, err := loadVM(name); err == nil {
			objs = append(objs, struct {
				*kotoVM
				GuestIP string `json:"GuestIP"`
			}{v, v.IP})
			continue
		}
		if vol, err := loadVolume(name); err == nil {
			objs = append(objs, vol)
			continue
		}
		if n, err := loadNetwork(name); err == nil {
			objs = append(objs, n)
			continue
		}
		if img, err := resolveImage(name); err == nil {
			objs = append(objs, img)
			continue
		}
		return notFound("object", name)
	}
	return inspectObjects(objs, format)
}

func cmdEvents(rest []string) error {
	var follow bool
	var lf listFlags
	fs := newFlags()
	fs.Bool("f,follow", &follow)
	addListFlags(fs, &lf)
	args, err := fs.parse(rest, usageByCmd["events"])
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return fail(exitUsage, "events takes no arguments")
	}
	path := statePath("events.log")
	readEvents := func(data []byte) []map[string]any {
		var rows []map[string]any
		for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
			if line == "" {
				continue
			}
			var e kotoEvent
			if json.Unmarshal([]byte(line), &e) != nil {
				continue
			}
			rows = append(rows, map[string]any{
				"Time": e.Time, "Type": e.Type, "Object": e.Object,
				"Action": e.Action, "Message": e.Message,
			})
		}
		return rows
	}
	data, _ := os.ReadFile(path)
	rows := readEvents(data)
	if !follow {
		cols := []column{{"Time", "TIME"}, {"Type", "TYPE"}, {"Object", "OBJECT"}, {"Action", "ACTION"}, {"Message", "MESSAGE"}}
		return renderRows(rows, cols, lf, "Object")
	}
	filtered, err := applyFilters(rows, lf.Filters)
	if err != nil {
		return err
	}
	printEventRow := func(row map[string]any) {
		if lf.JSON {
			b, _ := json.Marshal(row)
			fmt.Println(string(b))
		} else {
			outf("%s  %s  %s  %s  %s", rowString(row, "Time"), rowString(row, "Type"), rowString(row, "Object"), rowString(row, "Action"), rowString(row, "Message"))
		}
	}
	for _, row := range filtered {
		printEventRow(row)
	}
	offset := int64(len(data))
	for {
		f, err := os.Open(path)
		if err == nil {
			_, _ = f.Seek(offset, io.SeekStart)
			chunk, _ := io.ReadAll(f)
			f.Close()
			if len(chunk) > 0 {
				offset += int64(len(chunk))
				for _, row := range readEvents(chunk) {
					ok, err := applyFilters([]map[string]any{row}, lf.Filters)
					if err != nil {
						return err
					}
					if len(ok) > 0 {
						printEventRow(row)
					}
				}
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// ---------------------------------------------------------------------------
// firecracker API client (HTTP over the per-VM unix socket)

type fcClient struct {
	sock string
	hc   *http.Client
}

func newFCClient(sock string) *fcClient {
	return &fcClient{
		sock: sock,
		hc: &http.Client{
			Timeout: 30 * time.Second,
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					var d net.Dialer
					return d.DialContext(ctx, "unix", sock)
				},
			},
		},
	}
}

func (c *fcClient) do(method, path string, body any) error {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fail(exitFailed, "%v", err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, "http://localhost"+path, rdr)
	if err != nil {
		return fail(exitFailed, "%v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return fail(exitHost, "firecracker api %s: %v", path, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return fail(exitFailed, "firecracker %s: %s", path, strings.TrimSpace(string(b)))
	}
	return nil
}

func (c *fcClient) waitReady(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fileExists(c.sock) {
			if err := c.do("GET", "/", nil); err == nil {
				return nil
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fail(exitHost, "firecracker api socket %s did not come up", c.sock)
}

func fcSetState(v *kotoVM, state string) error {
	return newFCClient(vmAPIPath(v.Name)).do("PATCH", "/vm", map[string]any{"state": state})
}

func killFC(v *kotoVM) {
	var cur kotoVM
	if readJSON(vmJSONPath(v.Name), &cur) == nil && cur.FCPID > 0 {
		_ = syscall.Kill(cur.FCPID, syscall.SIGKILL)
	}
}

// ---------------------------------------------------------------------------
// host networking: bridge, tap, nftables NAT

func linkExists(name string) bool {
	_, err := runToolOut("ip", "link", "show", name)
	return err == nil
}

func hostSetupNetwork(n *kotoNetwork) error {
	if err := requireRoot("network setup"); err != nil {
		return err
	}
	if _, err := lookTool("ip"); err != nil {
		return err
	}
	if _, err := lookTool("nft"); err != nil {
		return err
	}
	if !linkExists(n.Bridge) {
		if err := runTool("ip", "link", "add", n.Bridge, "type", "bridge"); err != nil {
			return err
		}
	}
	_, prefix, _ := strings.Cut(n.Subnet, "/")
	out, _ := runToolOut("ip", "-o", "addr", "show", "dev", n.Bridge)
	if !strings.Contains(out, n.Gateway+"/"+prefix) {
		if err := runTool("ip", "addr", "add", n.Gateway+"/"+prefix, "dev", n.Bridge); err != nil {
			return err
		}
	}
	if err := runTool("ip", "link", "set", n.Bridge, "up"); err != nil {
		return err
	}

	// Allow forwarding between the host and the VMs.
	_ = os.WriteFile("/proc/sys/net/ipv4/ip_forward", []byte("1"), 0o644)

	// Allow the host to reach forwarded ports on 127.0.0.1.
	_ = os.WriteFile("/proc/sys/net/ipv4/conf/all/route_localnet", []byte("1"), 0o644)

	base := `add table ip koto
add chain ip koto prerouting { type nat hook prerouting priority dstnat; policy accept; }
add chain ip koto output { type nat hook output priority dstnat; policy accept; }
add chain ip koto postrouting { type nat hook postrouting priority srcnat; policy accept; }
add table inet koto
add chain inet koto forward { type filter hook forward priority -1; policy accept; }
`
	if err := runToolIn(base, "nft", "-f", "-"); err != nil {
		return err
	}

	fwd, _ := runToolOut("nft", "list", "table", "inet", "koto")
	if !strings.Contains(fwd, n.Subnet) {
		rules := fmt.Sprintf("add rule inet koto forward ip saddr %s accept\nadd rule inet koto forward ip daddr %s accept\n", n.Subnet, n.Subnet)
		if err := runToolIn(rules, "nft", "-f", "-"); err != nil {
			return err
		}
	}

	nat, _ := runToolOut("nft", "list", "table", "ip", "koto")
	if !strings.Contains(nat, n.Subnet) {
		rule := fmt.Sprintf("add rule ip koto postrouting ip saddr %s oifname != \"%s\" masquerade\n", n.Subnet, n.Bridge)
		if err := runToolIn(rule, "nft", "-f", "-"); err != nil {
			return err
		}
	}

	// Traffic from the host's 127.0.0.1 must also be masqueraded,
	// or the VM replies to an address the host cannot route back to.
	if !strings.Contains(nat, "127.0.0.0/8") {
		rule := fmt.Sprintf("add rule ip koto postrouting ip saddr 127.0.0.0/8 oifname \"%s\" masquerade\n", n.Bridge)
		if err := runToolIn(rule, "nft", "-f", "-"); err != nil {
			return err
		}
	}
	return nil
}


func vmNetUp(v *kotoVM, n *kotoNetwork) error {
	tap := v.tapName()
	if !linkExists(tap) {
		if err := runTool("ip", "tuntap", "add", "dev", tap, "mode", "tap"); err != nil {
			return err
		}
	}
	if err := runTool("ip", "link", "set", tap, "master", n.Bridge); err != nil {
		return err
	}
	return runTool("ip", "link", "set", tap, "up")
}

func vmNetDown(v *kotoVM) {
	if linkExists(v.tapName()) {
		_ = runTool("ip", "link", "del", v.tapName())
	}
}

var nftHandleRe = regexp.MustCompile(`handle (\d+)`)

func nftAddRule(chain, comment string, args ...string) (string, error) {
	full := append([]string{"add", "rule", "ip", "koto", chain}, args...)
	full = append(full, "comment", `"`+comment+`"`)
	if _, err := runToolOut("nft", full...); err != nil {
		return "", err
	}
	out, err := runToolOut("nft", "-a", "list", "chain", "ip", "koto", chain)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, `comment "`+comment+`"`) {
			if m := nftHandleRe.FindStringSubmatch(line); m != nil {
				return chain + ":" + m[1], nil
			}
		}
	}
	return "", fail(exitHost, "nft rule %s was added but its handle was not found", comment)
}

func portsUp(v *kotoVM, n *kotoNetwork) error {
	if len(v.Ports) == 0 || v.IP == "" {
		return nil
	}
	for i := range v.Ports {
		p := &v.Ports[i]
		dst := fmt.Sprintf("%s:%d", v.IP, p.Guest)
		base := fmt.Sprintf("koto-%s-%d-%s", v.Name, p.Host, p.Proto)
		h1, err := nftAddRule("prerouting", base+"-pre",
			"iifname", "!=", n.Bridge, p.Proto, "dport", strconv.Itoa(p.Host), "dnat", "to", dst)
		if err != nil {
			return err
		}
		h2, err := nftAddRule("output", base+"-out",
			"ip", "daddr", "127.0.0.1", p.Proto, "dport", strconv.Itoa(p.Host), "dnat", "to", dst)
		if err != nil {
			return err
		}
		p.Handles = []string{h1, h2}
	}
	return saveVM(v)
}

func portsDown(v *kotoVM) {
	// keep the port specs, drop only the live nft handles
	for i := range v.Ports {
		for _, h := range v.Ports[i].Handles {
			chain, handle, ok := strings.Cut(h, ":")
			if ok {
				_ = runTool("nft", "delete", "rule", "ip", "koto", chain, "handle", handle)
			}
		}
		v.Ports[i].Handles = nil
	}
}

// ---------------------------------------------------------------------------
// guest config drive (/dev/vdb carries koto.json)

type guestMount struct {
	Device    string `json:"Device"` // /dev/vdc... or "tmpfs"
	Path      string `json:"Path"`
	RO        bool   `json:"RO,omitempty"`
	FSType    string `json:"FSType"` // ext4 | tmpfs
	SizeBytes int64  `json:"SizeBytes,omitempty"`
}

type guestConfig struct {
	Hostname   string       `json:"Hostname"`
	Command    []string     `json:"Command"`
	User       string       `json:"User,omitempty"`
	WorkingDir string       `json:"WorkingDir,omitempty"`
	Env        []string     `json:"Env,omitempty"`
	Mounts     []guestMount `json:"Mounts,omitempty"`
	DNS        []string     `json:"DNS,omitempty"`
	StopSignal string       `json:"StopSignal,omitempty"`
}

type fcDrive struct {
	ID         string `json:"drive_id"`
	Path       string `json:"path_on_host"`
	IsRoot     bool   `json:"is_root_device"`
	IsReadOnly bool   `json:"is_read_only"`
}

func buildConfigDrive(v *kotoVM, img *kotoImage) ([]fcDrive, error) {
	if _, err := lookTool("mkfs.ext4"); err != nil {
		return nil, err
	}
	drives := []fcDrive{
		{ID: "rootfs", Path: img.rootfs(), IsRoot: true, IsReadOnly: true},
		{ID: "config", Path: vmConfigDrive(v.Name), IsReadOnly: true},
	}
	gc := guestConfig{
		Hostname:   v.Hostname,
		Command:    mergeCommand(img, v.Command),
		User:       img.Config.User,
		WorkingDir: img.Config.WorkingDir,
		Env:        v.Env,
		DNS:        []string{"1.1.1.1", "8.8.8.8"},
		StopSignal: img.Config.StopSignal,
	}
	for i, m := range v.Mounts {
		if i > 23 {
			return nil, fail(exitUsage, "too many drives: v1 supports up to 24 volumes per vm")
		}
		dev := fmt.Sprintf("/dev/vd%c", 'c'+i)
		path := ""
		if m.Volume != "" {
			path = volumePath(m.Volume)
		} else {
			// host folders are packed into a fresh ext4 drive at start;
			// guest writes do not propagate back to the host folder.
			path = filepath.Join(vmDir(v.Name), fmt.Sprintf("host-%d.ext4", i))
			mib := (dirSize(m.HostPath) >> 20) + 33
			if err := runTool("mkfs.ext4", "-q", "-F", "-d", m.HostPath, path, fmt.Sprintf("%dM", mib)); err != nil {
				return nil, err
			}
		}
		drives = append(drives, fcDrive{ID: fmt.Sprintf("vol%d", i), Path: path, IsReadOnly: m.RO})
		gc.Mounts = append(gc.Mounts, guestMount{Device: dev, Path: m.Dest, RO: m.RO, FSType: "ext4"})
	}
	for _, t := range v.Tmpfs {
		gc.Mounts = append(gc.Mounts, guestMount{Device: "tmpfs", Path: t.Path, FSType: "tmpfs", SizeBytes: t.SizeBytes})
	}
	seed := filepath.Join(vmDir(v.Name), "config-seed")
	_ = os.RemoveAll(seed)
	if err := os.MkdirAll(seed, 0o700); err != nil {
		return nil, fail(exitFailed, "%v", err)
	}
	if err := writeJSON(filepath.Join(seed, "koto.json"), &gc); err != nil {
		return nil, fail(exitFailed, "%v", err)
	}
	err := runTool("mkfs.ext4", "-q", "-F", "-O", "^has_journal", "-d", seed, vmConfigDrive(v.Name), "8M")
	_ = os.RemoveAll(seed)
	if err != nil {
		return nil, err
	}
	return drives, nil
}

func bootArgs(v *kotoVM) string {
	args := "console=ttyS0 reboot=k panic=1 pci=off i8042.noaux i8042.nomux i8042.nopnp i8042.dumbkbd ro root=/dev/vda rootfstype=squashfs init=/koto-init"
	if v.Network != "none" && v.IP != "" {
		if n, err := loadNetwork(v.Network); err == nil {
			_, ipnet, err := net.ParseCIDR(n.Subnet)
			if err == nil {
				mask := net.IP(ipnet.Mask).String()
				args += fmt.Sprintf(" ip=%s::%s:%s:%s:eth0:off", v.IP, n.Gateway, mask, v.Hostname)
			}
		}
	}
	return args
}

// ---------------------------------------------------------------------------
// start and supervise

func startVM(v *kotoVM, foreground bool) error {
	if v.State == "running" || v.State == "paused" {
		return fail(exitFailed, "vm %s is already running", v.Name)
	}
	img, err := resolveImage(v.Image)
	if err != nil {
		return err
	}
	if err := requireRoot("starting a vm"); err != nil {
		return err
	}
	for _, t := range []string{"firecracker", "ip", "nft", "mkfs.ext4"} {
		if _, err := lookTool(t); err != nil {
			return err
		}
	}
	if !fileExists(kernelPath()) {
		return fail(exitHost, "no guest kernel at %s; install one with koto kernel install NAME --file vmlinux", kernelPath())
	}
	if !fileExists(img.rootfs()) {
		return fail(exitHost, "rootfs missing for image %s", v.Image)
	}
	for _, m := range v.Mounts {
		if m.Volume == "" {
			continue
		}
		for _, other := range volumeAttachments(m.Volume) {
			if other.Name != v.Name && (other.State == "running" || other.State == "paused") {
				return fail(exitFailed, "volume %s is already attached to running vm %s (ext4 is single-writer)", m.Volume, other.Name)
			}
		}
	}
	if v.Network != "none" {
		var n *kotoNetwork
		if v.Network == defaultNetworkName {
			n, err = ensureDefaultNetwork()
		} else {
			n, err = loadNetwork(v.Network)
		}
		if err != nil {
			return err
		}
		if err := hostSetupNetwork(n); err != nil {
			return err
		}
		if err := vmNetUp(v, n); err != nil {
			return err
		}
		if err := portsUp(v, n); err != nil {
			return err
		}
	}
	v.StopRequested = false
	v.ExitCode = nil
	if err := saveVM(v); err != nil {
		return fail(exitFailed, "%v", err)
	}
	if foreground {
		return supervise(v.Name, "", true)
	}
	log, err := os.OpenFile(vmSupLogPath(v.Name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fail(exitFailed, "%v", err)
	}
	defer log.Close()
	cmd := exec.Command(selfPath(), "supervisor", v.Name)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fail(exitHost, "cannot start supervisor: %v", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func timestampCopy(r io.Reader, w io.Writer) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		fmt.Fprintf(w, "%s %s\n", time.Now().UTC().Format(time.RFC3339Nano), sc.Text())
	}
}

func tailConsoleToStdout(path string, offset int64, done chan struct{}) {
	for {
		f, err := os.Open(path)
		if err == nil {
			_, _ = f.Seek(offset, io.SeekStart)
			chunk, _ := io.ReadAll(f)
			f.Close()
			if len(chunk) > 0 {
				offset += int64(len(chunk))
				for _, line := range strings.Split(strings.TrimRight(string(chunk), "\n"), "\n") {
					if line != "" {
						printConsoleLine(line, false)
					}
				}
			}
		}
		select {
		case <-done:
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func consoleExitCode(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		return 137
	}
	lines := strings.Split(string(data), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if j := strings.Index(lines[i], "koto-init: workload exited code="); j >= 0 {
			if n, err := strconv.Atoi(strings.TrimSpace(lines[i][j+len("koto-init: workload exited code="):])); err == nil {
				return n
			}
		}
	}
	return 137
}

// supervise owns one VM: it launches Firecracker, records state, applies the
// restart policy and (with --rm) cleans up on exit. Spawned detached by
// run -d / start, or inline for a foreground run.
func supervise(name, restoreLabel string, foreground bool) error {
	v, err := loadVM(name)
	if err != nil {
		return err
	}
	img, err := resolveImage(v.Image)
	if err != nil {
		return err
	}
	fcPath, err := lookTool("firecracker")
	if err != nil {
		return err
	}
	v.PID = os.Getpid()
	_ = saveVM(v)

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-sigCh
		var cur kotoVM
		if readJSON(vmJSONPath(name), &cur) != nil {
			return
		}
		cur.StopRequested = true
		_ = writeJSON(vmJSONPath(name), &cur)
		sig := img.Config.StopSignal
		if sig == "" {
			sig = "SIGTERM"
		}
		_ = agentSignal(&cur, sig)
		time.AfterFunc(10*time.Second, func() { killFC(&cur) })
	}()

	for {
		v, err = loadVM(name)
		if err != nil {
			return err
		}
		v.PID = os.Getpid()
		v.StopRequested = false
		_ = saveVM(v)
		_ = os.Remove(vmAPIPath(name))
		_ = os.Remove(vmVsockPath(name))
		var consoleOffset int64
		if st, err := os.Stat(vmConsolePath(name)); err == nil {
			consoleOffset = st.Size()
		}
		console, err := os.OpenFile(vmConsolePath(name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return fail(exitFailed, "%v", err)
		}
		pr, pw := io.Pipe()
		copyDone := make(chan struct{})
		go func() { timestampCopy(pr, console); close(copyDone) }()
		fc := exec.Command(fcPath, "--api-sock", vmAPIPath(name))
		fc.Stdout, fc.Stderr = pw, pw
		if err := fc.Start(); err != nil {
			pw.Close()
			<-copyDone
			console.Close()
			return fail(exitHost, "firecracker: %v", err)
		}
		v.FCPID = fc.Process.Pid
		_ = saveVM(v)
		client := newFCClient(vmAPIPath(name))
		err = client.waitReady(5 * time.Second)
		if err == nil {
			if restoreLabel != "" {
				snap := vmSnapDir(name, restoreLabel)
				err = client.do("PUT", "/snapshot/load", map[string]any{
					"snapshot_path": filepath.Join(snap, "vmstate"),
					"mem_backend": map[string]any{
						"backend_type": "File",
						"backend_path": filepath.Join(snap, "mem"),
					},
					"resume_vm": true,
				})
				restoreLabel = ""
			} else {
				var drives []fcDrive
				drives, err = buildConfigDrive(v, img)
				if err == nil {
					err = client.do("PUT", "/machine-config", map[string]any{
						"vcpu_count": v.CPUs, "mem_size_mib": v.MemoryMiB, "smt": false,
					})
				}
				if err == nil {
					err = client.do("PUT", "/boot-source", map[string]any{
						"kernel_image_path": kernelPath(), "boot_args": bootArgs(v),
					})
				}
				for _, d := range drives {
					if err != nil {
						break
					}
					err = client.do("PUT", "/drives/"+d.ID, d)
				}
				if err == nil && v.Network != "none" {
					err = client.do("PUT", "/network-interfaces/eth0", map[string]any{
						"iface_id": "eth0", "host_dev_name": v.tapName(), "guest_mac": v.MAC,
					})
				}
				if err == nil {
					err = client.do("PUT", "/vsock", map[string]any{
						"vsock_id": "vsock0", "guest_cid": guestCID, "uds_path": vmVsockPath(name),
					})
				}
				if err == nil {
					err = client.do("PUT", "/actions", map[string]any{"action_type": "InstanceStart"})
				}
			}
		}
		if err != nil {
			_ = fc.Process.Kill()
			_ = fc.Wait()
			pw.Close()
			<-copyDone
			console.Close()
			v.State = "exited"
			c := 1
			v.ExitCode = &c
			v.FinishedAt = nowStamp()
			_ = saveVM(v)
			return err
		}
		v.State = "running"
		v.StartedAt = nowStamp()
		v.FinishedAt = ""
		v.ExitCode = nil
		_ = saveVM(v)
		emitEvent("vm", name, "start", "")
		var tailDone chan struct{}
		if foreground {
			tailDone = make(chan struct{})
			go tailConsoleToStdout(vmConsolePath(name), consoleOffset, tailDone)
		}
		_ = fc.Wait()
		pw.Close()
		<-copyDone
		console.Close()
		if foreground {
			close(tailDone)
			time.Sleep(250 * time.Millisecond)
		}
		code := consoleExitCode(vmConsolePath(name))
		var disk kotoVM
		stopRequested := false
		if readJSON(vmJSONPath(name), &disk) == nil {
			stopRequested = disk.StopRequested
		}
		v.FCPID = 0
		v.ExitCode = &code
		v.FinishedAt = nowStamp()
		v.StopRequested = stopRequested
		restart := false
		if !stopRequested {
			switch v.Restart {
			case "always":
				restart = true
			case "on-failure":
				restart = code != 0
			}
		}
		if restart {
			v.State = "created"
			_ = saveVM(v)
			emitEvent("vm", name, "restart", fmt.Sprintf("exit %d", code))
			time.Sleep(1 * time.Second)
			continue
		}
		v.State = "exited"
		_ = saveVM(v)
		emitEvent("vm", name, "exit", fmt.Sprintf("code=%d", code))
		if v.AutoRemove {
			cleanupVM(v)
		}
		if foreground && code != 0 {
			return exitError{code: code}
		}
		return nil
	}
}

// ---------------------------------------------------------------------------
// host side of the vsock agent (exec, cp, stats, top, signals)
//
// Firecracker hybrid vsock: connect to the unix socket, send "CONNECT 5000\n",
// read "OK <port>\n", then speak JSON messages with the guest agent.

type guestStats struct {
	CPUPercent float64 `json:"CPUPercent"`
	MemUsed    uint64  `json:"MemUsed"`
	MemTotal   uint64  `json:"MemTotal"`
	DiskRead   uint64  `json:"DiskRead"`
	DiskWrite  uint64  `json:"DiskWrite"`
	NetRX      uint64  `json:"NetRX"`
	NetTX      uint64  `json:"NetTX"`
}

type guestProc struct {
	PID     int    `json:"PID"`
	PPID    int    `json:"PPID"`
	User    string `json:"User"`
	Time    string `json:"Time"`
	Command string `json:"Command"`
}

type agentMsg struct {
	Op      string      `json:"Op,omitempty"`
	Argv    []string    `json:"Argv,omitempty"`
	Env     []string    `json:"Env,omitempty"`
	Dir     string      `json:"Dir,omitempty"`
	Path    string      `json:"Path,omitempty"`
	Signal  string      `json:"Signal,omitempty"`
	Type    string      `json:"Type,omitempty"`
	Data    string      `json:"Data,omitempty"` // base64
	Code    int         `json:"Code,omitempty"`
	Message string      `json:"Message,omitempty"`
	Stats   *guestStats `json:"Stats,omitempty"`
	Procs   []guestProc `json:"Procs,omitempty"`
}

func dialAgent(v *kotoVM) (net.Conn, *json.Decoder, *json.Encoder, error) {
	if v.State != "running" {
		return nil, nil, nil, fail(exitFailed, "vm %s is not running", v.Name)
	}
	var lastErr error
	for attempt := 0; attempt < 20; attempt++ {
		conn, err := net.DialTimeout("unix", vmVsockPath(v.Name), 2*time.Second)
		if err != nil {
			lastErr = err
			time.Sleep(250 * time.Millisecond)
			continue
		}
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		if _, err := fmt.Fprintf(conn, "CONNECT %d\n", agentVsockPort); err != nil {
			conn.Close()
			lastErr = err
			time.Sleep(250 * time.Millisecond)
			continue
		}
		br := bufio.NewReader(conn)
		line, err := br.ReadString('\n')
		if err != nil || !strings.HasPrefix(line, "OK ") {
			conn.Close()
			lastErr = fmt.Errorf("vsock handshake: %q %v", line, err)
			time.Sleep(250 * time.Millisecond)
			continue
		}
		_ = conn.SetDeadline(time.Time{})
		return conn, json.NewDecoder(br), json.NewEncoder(conn), nil
	}
	return nil, nil, nil, fail(exitFailed, "cannot reach the guest agent in %s (is it fully booted?): %v", v.Name, lastErr)
}

func agentSimple(v *kotoVM, req agentMsg) (agentMsg, error) {
	conn, dec, enc, err := dialAgent(v)
	if err != nil {
		return agentMsg{}, err
	}
	defer conn.Close()
	if err := enc.Encode(req); err != nil {
		return agentMsg{}, fail(exitFailed, "agent: %v", err)
	}
	var resp agentMsg
	if err := dec.Decode(&resp); err != nil {
		return agentMsg{}, fail(exitFailed, "agent: %v", err)
	}
	if resp.Type == "error" {
		return agentMsg{}, fail(exitFailed, "guest: %s", resp.Message)
	}
	return resp, nil
}

func agentSignal(v *kotoVM, sig string) error {
	_, err := agentSimple(v, agentMsg{Op: "signal", Signal: sig})
	return err
}

func agentExec(v *kotoVM, argv, env []string, dir string) (int, error) {
	conn, dec, enc, err := dialAgent(v)
	if err != nil {
		return 1, err
	}
	defer conn.Close()
	if err := enc.Encode(agentMsg{Op: "exec", Argv: argv, Env: env, Dir: dir}); err != nil {
		return 1, fail(exitFailed, "agent: %v", err)
	}
	for {
		var m agentMsg
		if err := dec.Decode(&m); err != nil {
			return 1, fail(exitFailed, "agent stream ended: %v", err)
		}
		switch m.Type {
		case "stdout", "stderr":
			data, _ := base64.StdEncoding.DecodeString(m.Data)
			if m.Type == "stdout" {
				os.Stdout.Write(data)
			} else {
				os.Stderr.Write(data)
			}
		case "exit":
			return m.Code, nil
		case "error":
			return 1, fail(exitFailed, "guest: %s", m.Message)
		}
	}
}

func cmdExec(rest []string) error {
	var workdir string
	var envs []string
	fs := newFlags()
	fs.Str("w,workdir", &workdir)
	fs.Slice("e,env", &envs)
	fs.Plan("i,t,interactive,tty,u,user", "Interactive exec (-it) and --user are specified for v1 but not built yet; koto exec NAME COMMAND works.")
	fs.StopAtPositional()
	args, err := fs.parse(rest, usageByCmd["exec"])
	if err != nil {
		return err
	}
	if len(args) < 2 {
		return fail(exitUsage, "usage: koto exec [-w DIR] [-e K=V] NAME COMMAND...")
	}
	v, err := loadVM(args[0])
	if err != nil {
		return err
	}
	code, err := agentExec(v, args[1:], envs, workdir)
	if err != nil {
		return err
	}
	if code != 0 {
		return exitError{code: code}
	}
	return nil
}

func cmdStats(rest []string) error {
	var lf listFlags
	fs := newFlags()
	addListFlags(fs, &lf)
	args, err := fs.parse(rest, usageByCmd["stats"])
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return fail(exitUsage, "usage: koto stats NAME...")
	}
	var rows []map[string]any
	for _, name := range args {
		v, err := loadVM(name)
		if err != nil {
			return err
		}
		resp, err := agentSimple(v, agentMsg{Op: "stats"})
		if err != nil {
			return err
		}
		s := resp.Stats
		if s == nil {
			return fail(exitFailed, "guest returned no stats")
		}
		rows = append(rows, map[string]any{
			"Name": v.Name,
			"CPU":  fmt.Sprintf("%.1f%%", s.CPUPercent),
			"Mem":  fmt.Sprintf("%s / %s", humanSize(int64(s.MemUsed)), humanSize(int64(s.MemTotal))),
			"Disk": fmt.Sprintf("%s / %s", humanSize(int64(s.DiskRead)), humanSize(int64(s.DiskWrite))),
			"Net":  fmt.Sprintf("%s / %s", humanSize(int64(s.NetRX)), humanSize(int64(s.NetTX))),
		})
	}
	cols := []column{{"Name", "NAME"}, {"CPU", "CPU"}, {"Mem", "MEM"}, {"Disk", "DISK R/W"}, {"Net", "NET RX/TX"}}
	return renderRows(rows, cols, lf, "Name")
}

func cmdTop(rest []string) error {
	args, err := newFlags().parse(rest, usageByCmd["top"])
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return fail(exitUsage, "usage: koto top NAME...")
	}
	for _, name := range args {
		v, err := loadVM(name)
		if err != nil {
			return err
		}
		resp, err := agentSimple(v, agentMsg{Op: "top"})
		if err != nil {
			return err
		}
		if len(args) > 1 {
			outf("%s:", name)
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 3, ' ', 0)
		fmt.Fprintln(w, "PID\tPPID\tUSER\tTIME\tCOMMAND")
		for _, p := range resp.Procs {
			fmt.Fprintf(w, "%d\t%d\t%s\t%s\t%s\n", p.PID, p.PPID, p.User, p.Time, p.Command)
		}
		_ = w.Flush()
	}
	return nil
}

// ---------------------------------------------------------------------------
// cp (tar streams over the agent)

func splitCPSide(s string) (name, path string, guest bool) {
	i := strings.Index(s, ":")
	if i <= 0 {
		return "", s, false
	}
	name, path = s[:i], s[i+1:]
	if !strings.HasPrefix(path, "/") {
		return "", s, false
	}
	return name, path, true
}

func tarSource(src string) (*bytes.Buffer, error) {
	st, err := os.Stat(src)
	if err != nil {
		return nil, fail(exitUsage, "cp: %v", err)
	}
	buf := &bytes.Buffer{}
	if st.IsDir() {
		if err := tarDir(buf, src); err != nil {
			return nil, fail(exitFailed, "cp: %v", err)
		}
		return buf, nil
	}
	tw := tar.NewWriter(buf)
	hdr, err := tar.FileInfoHeader(st, "")
	if err != nil {
		return nil, fail(exitFailed, "cp: %v", err)
	}
	hdr.Name = filepath.Base(src)
	if err := tw.WriteHeader(hdr); err != nil {
		return nil, fail(exitFailed, "cp: %v", err)
	}
	f, err := os.Open(src)
	if err != nil {
		return nil, fail(exitUsage, "cp: %v", err)
	}
	defer f.Close()
	if _, err := io.Copy(tw, f); err != nil {
		return nil, fail(exitFailed, "cp: %v", err)
	}
	tw.Close()
	return buf, nil
}

func extractTarTo(data []byte, dst string) error {
	st, err := os.Stat(dst)
	if err == nil && st.IsDir() || strings.HasSuffix(dst, "/") {
		return extractTar(bytes.NewReader(data), dst)
	}
	// single file to a named destination
	tr := tar.NewReader(bytes.NewReader(data))
	hdr, err := tr.Next()
	if err != nil {
		return fail(exitFailed, "cp: empty archive")
	}
	if hdr.Typeflag != tar.TypeReg {
		return fail(exitFailed, "cp: source is a directory; destination %s must be a directory", dst)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return fail(exitFailed, "cp: %v", err)
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode)&0o777)
	if err != nil {
		return fail(exitFailed, "cp: %v", err)
	}
	defer f.Close()
	_, err = io.Copy(f, tr)
	return err
}

func cmdCP(rest []string) error {
	args, err := newFlags().parse(rest, usageByCmd["cp"])
	if err != nil {
		return err
	}
	if len(args) != 2 {
		return fail(exitUsage, "usage: koto cp SRC DST (guest side is NAME:/path)")
	}
	srcName, srcPath, srcGuest := splitCPSide(args[0])
	dstName, dstPath, dstGuest := splitCPSide(args[1])
	if srcGuest == dstGuest {
		return fail(exitUsage, "exactly one side must be a guest path NAME:/path")
	}
	if srcGuest {
		v, err := loadVM(srcName)
		if err != nil {
			return err
		}
		conn, dec, enc, err := dialAgent(v)
		if err != nil {
			return err
		}
		defer conn.Close()
		if err := enc.Encode(agentMsg{Op: "cp-out", Path: srcPath}); err != nil {
			return fail(exitFailed, "cp: %v", err)
		}
		var buf bytes.Buffer
		for {
			var m agentMsg
			if err := dec.Decode(&m); err != nil {
				return fail(exitFailed, "cp: stream ended: %v", err)
			}
			switch m.Type {
			case "data":
				data, _ := base64.StdEncoding.DecodeString(m.Data)
				buf.Write(data)
			case "eof":
				return extractTarTo(buf.Bytes(), dstPath)
			case "error":
				return fail(exitFailed, "guest: %s", m.Message)
			}
		}
	}
	v, err := loadVM(dstName)
	if err != nil {
		return err
	}
	buf, err := tarSource(srcPath)
	if err != nil {
		return err
	}
	conn, dec, enc, err := dialAgent(v)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := enc.Encode(agentMsg{Op: "cp-in", Path: dstPath}); err != nil {
		return fail(exitFailed, "cp: %v", err)
	}
	data := buf.Bytes()
	for len(data) > 0 {
		n := 256 * 1024
		if n > len(data) {
			n = len(data)
		}
		if err := enc.Encode(agentMsg{Type: "data", Data: base64.StdEncoding.EncodeToString(data[:n])}); err != nil {
			return fail(exitFailed, "cp: %v", err)
		}
		data = data[n:]
	}
	if err := enc.Encode(agentMsg{Type: "eof"}); err != nil {
		return fail(exitFailed, "cp: %v", err)
	}
	var m agentMsg
	if err := dec.Decode(&m); err != nil {
		return fail(exitFailed, "cp: %v", err)
	}
	if m.Type == "error" {
		return fail(exitFailed, "guest: %s", m.Message)
	}
	return nil
}

// ---------------------------------------------------------------------------
// guest init (argv[0] == "koto-init"): PID 1 inside the microVM.
//
// The rootfs is a read-only squashfs. /koto-init mounts the volumes listed in
// koto.json on the config drive (/dev/vdb), writes resolv.conf, starts the
// vsock agent on port 5000 (exec, cp, stats, top), then starts the workload
// and stops the VM with the image's stop signal when it exits.

const afVsock = 40

type sockaddrVM struct {
	Family    uint16
	Reserved1 uint16
	Port      uint32
	CID       uint32
	Zero      [4]byte
}

func vsockListen(port uint32) (int, error) {
	fd, err := syscall.Socket(afVsock, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	sa := sockaddrVM{Family: afVsock, Port: port, CID: 0xFFFFFFFF} // VMADDR_CID_ANY
	_, _, errno := syscall.Syscall(syscall.SYS_BIND, uintptr(fd), uintptr(unsafe.Pointer(&sa)), unsafe.Sizeof(sa))
	if errno != 0 {
		syscall.Close(fd)
		return -1, errno
	}
	if err := syscall.Listen(fd, 16); err != nil {
		syscall.Close(fd)
		return -1, err
	}
	return fd, nil
}

func vsockAccept(fd int) (int, error) {
	nfd, _, errno := syscall.Syscall6(syscall.SYS_ACCEPT4, uintptr(fd), 0, 0, uintptr(syscall.SOCK_CLOEXEC), 0, 0)
	if errno != 0 {
		return -1, errno
	}
	return int(nfd), nil
}

var signalNumbers = map[string]syscall.Signal{
	"SIGHUP": syscall.SIGHUP, "SIGINT": syscall.SIGINT, "SIGQUIT": syscall.SIGQUIT,
	"SIGKILL": syscall.SIGKILL, "SIGTERM": syscall.SIGTERM, "SIGUSR1": syscall.SIGUSR1,
	"SIGUSR2": syscall.SIGUSR2, "SIGSTOP": syscall.SIGSTOP, "SIGCONT": syscall.SIGCONT,
	"SIGWINCH": syscall.SIGWINCH, "SIGALRM": syscall.SIGALRM,
}

func parseSignal(s string) (syscall.Signal, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if n, err := strconv.Atoi(s); err == nil && n > 0 && n < 65 {
		return syscall.Signal(n), nil
	}
	if !strings.HasPrefix(s, "SIG") {
		s = "SIG" + s
	}
	if sig, ok := signalNumbers[s]; ok {
		return sig, nil
	}
	return 0, fail(exitUsage, "unknown signal %q", s)
}

// execWaiters lets the single PID-1 reaper deliver exit codes to agent execs.
var execWaiters = struct {
	sync.Mutex
	m map[int]chan int
}{m: map[int]chan int{}}

func registerWaiter(pid int) chan int {
	ch := make(chan int, 1)
	execWaiters.Lock()
	execWaiters.m[pid] = ch
	execWaiters.Unlock()
	return ch
}

func exitCodeFromStatus(ws syscall.WaitStatus) int {
	if ws.Exited() {
		return ws.ExitStatus()
	}
	if ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return 1
}

func reapLoop(workloadPID int) int {
	for {
		var ws syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &ws, 0, nil)
		if err != nil {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		code := exitCodeFromStatus(ws)
		if pid == workloadPID {
			return code
		}
		execWaiters.Lock()
		ch := execWaiters.m[pid]
		delete(execWaiters.m, pid)
		execWaiters.Unlock()
		if ch != nil {
			ch <- code
		}
	}
}

type workloadState struct {
	sync.Mutex
	pid        int
	stopSignal string
}

func (w *workloadState) setPID(pid int) {
	w.Lock()
	w.pid = pid
	w.Unlock()
}

func (w *workloadState) signal(sig string) error {
	if sig == "" {
		sig = w.stopSignal
	}
	if sig == "" {
		sig = "SIGTERM"
	}
	s, err := parseSignal(sig)
	if err != nil {
		return err
	}
	w.Lock()
	pid := w.pid
	w.Unlock()
	if pid <= 0 {
		return fail(exitFailed, "no workload running")
	}
	return syscall.Kill(pid, s)
}

func resolveGuestUser(user string) (uint32, uint32, bool) {
	if user == "" {
		return 0, 0, false
	}
	uidStr, gidStr, _ := strings.Cut(user, ":")
	uid, err1 := strconv.Atoi(uidStr)
	gid, err2 := strconv.Atoi(gidStr)
	if err1 == nil {
		if err2 != nil {
			gid = uid
		}
		return uint32(uid), uint32(gid), true
	}
	// name lookup in /etc/passwd
	data, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return 0, 0, false
	}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Split(line, ":")
		if len(f) >= 4 && f[0] == uidStr {
			u, _ := strconv.Atoi(f[2])
			g, _ := strconv.Atoi(f[3])
			return uint32(u), uint32(g), true
		}
	}
	return 0, 0, false
}

// powerOff ends the microVM. It asks for a restart, not a power-off, because
// with reboot=k Firecracker sees the reset and exits. A plain halt leaves the
// VMM running, and koto would then show the VM as running.
func powerOff() {
	_ = syscall.Reboot(syscall.LINUX_REBOOT_CMD_RESTART)
}

func runInit() int {
	log := func(format string, a ...any) {
		fmt.Fprintf(os.Stdout, "koto-init: "+format+"\n", a...)
	}
	_ = syscall.Mount("proc", "/proc", "proc", 0, "")
	_ = syscall.Mount("sysfs", "/sys", "sysfs", 0, "")
	_ = syscall.Mount("devtmpfs", "/dev", "devtmpfs", 0, "")
	_ = syscall.Mount("tmpfs", "/run", "tmpfs", 0, "mode=0755")
	_ = syscall.Mount("tmpfs", "/tmp", "tmpfs", 0, "mode=1777")
	makeDevLinks()
	// writable /etc: copy the image's /etc to tmpfs, then bind over it
	if err := copyTree("/etc", "/run/etc"); err == nil {
		_ = syscall.Mount("/run/etc", "/etc", "", syscall.MS_BIND, "")
	}
	cfg := guestConfig{Hostname: "koto", DNS: []string{"1.1.1.1"}}
	_ = os.MkdirAll("/run/koto", 0o700)
	if err := syscall.Mount("/dev/vdb", "/run/koto", "ext4", syscall.MS_RDONLY, ""); err == nil {
		if err := readJSON("/run/koto/koto.json", &cfg); err != nil {
			log("bad koto.json on the config drive: %v", err)
		}
	} else {
		log("no config drive (/dev/vdb): %v", err)
	}
	if cfg.Hostname != "" {
		_ = syscall.Sethostname([]byte(cfg.Hostname))
	}
	var rc strings.Builder
	for _, d := range cfg.DNS {
		fmt.Fprintf(&rc, "nameserver %s\n", d)
	}
	_ = os.WriteFile("/etc/resolv.conf", []byte(rc.String()), 0o644)
	for _, m := range cfg.Mounts {
		if err := os.MkdirAll(m.Path, 0o755); err != nil && !fileExists(m.Path) {
			log("cannot create mountpoint %s on the read-only rootfs: %v", m.Path, err)
			continue
		}
		var err error
		if m.FSType == "tmpfs" {
			opts := "mode=0755"
			if m.SizeBytes > 0 {
				opts += fmt.Sprintf(",size=%d", m.SizeBytes)
			}
			err = syscall.Mount("tmpfs", m.Path, "tmpfs", 0, opts)
		} else {
			flags := uintptr(0)
			if m.RO {
				flags |= syscall.MS_RDONLY
			}
			err = syscall.Mount(m.Device, m.Path, "ext4", flags, "")
		}
		if err != nil {
			log("mount %s at %s failed: %v", m.Device, m.Path, err)
		} else {
			log("mounted %s at %s (ro=%v)", m.Device, m.Path, m.RO)
		}
	}
	wl := &workloadState{stopSignal: cfg.StopSignal}
	go runVsockAgent(cfg, wl, log)
	if len(cfg.Command) == 0 {
		log("no command configured; nothing to run")
		fmt.Fprintln(os.Stdout, "koto-init: workload exited code=0")
		syscall.Sync()
		powerOff()
		return 0
	}

	// PID 1 starts with an empty PATH, so set the PATH of the workload first.
	pathVal := "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	for _, kv := range cfg.Env {
		if strings.HasPrefix(kv, "PATH=") {
			pathVal = strings.TrimPrefix(kv, "PATH=")
		}
	}
	os.Setenv("PATH", pathVal)
	guestLogf("PATH=%s", pathVal)

	// Find the program file ourselves, and report where we looked.
	program := resolveWorkload(cfg.Command[0], pathVal)
	cmd := exec.Command(program, cfg.Command[1:]...)

	cmd.Env = cfg.Env
	cmd.Dir = cfg.WorkingDir
	if cmd.Dir == "" {
		cmd.Dir = "/"
	}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if uid, gid, ok := resolveGuestUser(cfg.User); ok {
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uid, Gid: gid}}
	}
	if err := cmd.Start(); err != nil {
		log("cannot start command %v: %v", cfg.Command, err)
		fmt.Fprintln(os.Stdout, "koto-init: workload exited code=127")
		syscall.Sync()
		powerOff()
		return 127
	}
	wl.setPID(cmd.Process.Pid)
	log("started %s pid=%d cwd=%s", cfg.Command[0], cmd.Process.Pid, cmd.Dir)
	code := reapLoop(cmd.Process.Pid)
	log("workload exited code=%d", code)
	syscall.Sync()
	powerOff()
	return code
}

func resolveWorkload(name, pathVal string) string {
	if strings.Contains(name, "/") {
		return name
	}
	for _, dir := range strings.Split(pathVal, ":") {
		p := filepath.Join(dir, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return name
}

// guestLogf writes a log line with the koto-init prefix.
func guestLogf(format string, a ...any) {
	fmt.Fprintf(os.Stdout, "koto-init: "+format+"\n", a...)
}

// makeDevLinks creates the /dev links that shell scripts expect.
func makeDevLinks() {
	links := map[string]string{
		"/dev/fd":     "/proc/self/fd",
		"/dev/stdin":  "/proc/self/fd/0",
		"/dev/stdout": "/proc/self/fd/1",
		"/dev/stderr": "/proc/self/fd/2",
	}
	for name, target := range links {
		_ = os.Symlink(target, name)
	}
	_ = os.MkdirAll("/dev/pts", 0o755)
	_ = syscall.Mount("devpts", "/dev/pts", "devpts", 0, "")
}

// ---------------------------------------------------------------------------
// guest vsock agent

func runVsockAgent(cfg guestConfig, wl *workloadState, log func(string, ...any)) {
	fd, err := vsockListen(agentVsockPort)
	if err != nil {
		log("vsock agent unavailable: %v", err)
		return
	}
	log("vsock agent listening on port %d", agentVsockPort)
	for {
		cfd, err := vsockAccept(fd)
		if err != nil {
			continue
		}
		go handleAgentConn(os.NewFile(uintptr(cfd), "vsock"), cfg, wl)
	}
}

func handleAgentConn(f *os.File, cfg guestConfig, wl *workloadState) {
	defer f.Close()
	dec := json.NewDecoder(f)
	var encMu sync.Mutex
	enc := json.NewEncoder(f)
	send := func(m agentMsg) {
		encMu.Lock()
		_ = enc.Encode(m)
		encMu.Unlock()
	}
	var req agentMsg
	if err := dec.Decode(&req); err != nil {
		return
	}
	switch req.Op {
	case "ping":
		send(agentMsg{Type: "ok", Message: kotoVersion})
	case "signal":
		if err := wl.signal(req.Signal); err != nil {
			send(agentMsg{Type: "error", Message: err.Error()})
		} else {
			send(agentMsg{Type: "ok"})
		}
	case "shutdown":
		if err := wl.signal(""); err != nil {
			send(agentMsg{Type: "error", Message: err.Error()})
		} else {
			send(agentMsg{Type: "ok"})
		}
	case "exec":
		agentHandleExec(dec, send, req, cfg)
	case "stats":
		send(agentMsg{Type: "result", Stats: collectGuestStats()})
	case "top":
		send(agentMsg{Type: "result", Procs: collectGuestProcs()})
	case "cp-in":
		var buf bytes.Buffer
		for {
			var m agentMsg
			if err := dec.Decode(&m); err != nil {
				return
			}
			if m.Type == "eof" {
				break
			}
			if m.Type != "data" {
				continue
			}
			data, _ := base64.StdEncoding.DecodeString(m.Data)
			buf.Write(data)
		}
		if err := extractTarTo(buf.Bytes(), req.Path); err != nil {
			send(agentMsg{Type: "error", Message: err.Error()})
		} else {
			send(agentMsg{Type: "ok"})
		}
	case "cp-out":
		buf, err := tarSource(req.Path)
		if err != nil {
			send(agentMsg{Type: "error", Message: err.Error()})
			return
		}
		data := buf.Bytes()
		for len(data) > 0 {
			n := 256 * 1024
			if n > len(data) {
				n = len(data)
			}
			send(agentMsg{Type: "data", Data: base64.StdEncoding.EncodeToString(data[:n])})
			data = data[n:]
		}
		send(agentMsg{Type: "eof"})
	default:
		send(agentMsg{Type: "error", Message: "unknown op " + req.Op})
	}
}

func agentHandleExec(dec *json.Decoder, send func(agentMsg), req agentMsg, cfg guestConfig) {
	if len(req.Argv) == 0 {
		send(agentMsg{Type: "error", Message: "empty command"})
		return
	}
	cmd := exec.Command(req.Argv[0], req.Argv[1:]...)
	cmd.Env = append(append([]string{}, cfg.Env...), req.Env...)
	cmd.Dir = req.Dir
	if cmd.Dir == "" {
		cmd.Dir = cfg.WorkingDir
	}
	if cmd.Dir == "" {
		cmd.Dir = "/"
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		send(agentMsg{Type: "error", Message: err.Error()})
		return
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		send(agentMsg{Type: "error", Message: err.Error()})
		return
	}
	if err := cmd.Start(); err != nil {
		send(agentMsg{Type: "error", Message: err.Error()})
		return
	}
	ch := registerWaiter(cmd.Process.Pid)
	var wg sync.WaitGroup
	pump := func(r io.Reader, kind string) {
		defer wg.Done()
		buf := make([]byte, 32*1024)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				send(agentMsg{Type: kind, Data: base64.StdEncoding.EncodeToString(buf[:n])})
			}
			if err != nil {
				return
			}
		}
	}
	wg.Add(2)
	go pump(stdout, "stdout")
	go pump(stderr, "stderr")
	code := <-ch
	wg.Wait()
	send(agentMsg{Type: "exit", Code: code})
}

func procFileLines(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return strings.Split(string(data), "\n")
}

func cpuJiffies() (total, idle uint64) {
	for _, line := range procFileLines("/proc/stat") {
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		f := strings.Fields(line)[1:]
		var vals []uint64
		for _, s := range f {
			n, _ := strconv.ParseUint(s, 10, 64)
			vals = append(vals, n)
		}
		for i, n := range vals {
			total += n
			if i == 3 || i == 4 { // idle + iowait
				idle += n
			}
		}
		return
	}
	return
}

func memInfo() (total, available uint64) {
	for _, line := range procFileLines("/proc/meminfo") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		n, _ := strconv.ParseUint(f[1], 10, 64)
		switch f[0] {
		case "MemTotal:":
			total = n * 1024
		case "MemAvailable:":
			available = n * 1024
		}
	}
	return
}

func netCounters() (rx, tx uint64) {
	for _, line := range procFileLines("/proc/net/dev") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(name) == "lo" {
			continue
		}
		f := strings.Fields(rest)
		if len(f) >= 9 {
			r, _ := strconv.ParseUint(f[0], 10, 64)
			t, _ := strconv.ParseUint(f[8], 10, 64)
			rx += r
			tx += t
		}
	}
	return
}

func diskCounters() (read, write uint64) {
	for _, line := range procFileLines("/proc/diskstats") {
		f := strings.Fields(line)
		if len(f) < 10 || !strings.HasPrefix(f[2], "vd") {
			continue
		}
		r, _ := strconv.ParseUint(f[5], 10, 64)
		w, _ := strconv.ParseUint(f[9], 10, 64)
		read += r * 512
		write += w * 512
	}
	return
}

func collectGuestStats() *guestStats {
	t1, i1 := cpuJiffies()
	time.Sleep(500 * time.Millisecond)
	t2, i2 := cpuJiffies()
	pct := 0.0
	if t2 > t1 {
		pct = 100 * float64((t2-t1)-(i2-i1)) / float64(t2-t1)
	}
	total, avail := memInfo()
	rx, tx := netCounters()
	dr, dw := diskCounters()
	return &guestStats{
		CPUPercent: pct,
		MemUsed:    total - avail,
		MemTotal:   total,
		DiskRead:   dr,
		DiskWrite:  dw,
		NetRX:      rx,
		NetTX:      tx,
	}
}

func userName(uid string) string {
	for _, line := range procFileLines("/etc/passwd") {
		f := strings.Split(line, ":")
		if len(f) >= 3 && f[2] == uid {
			return f[0]
		}
	}
	return uid
}

func collectGuestProcs() []guestProc {
	var out []guestProc
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		statBytes, err := os.ReadFile(filepath.Join("/proc", e.Name(), "stat"))
		if err != nil {
			continue
		}
		stat := string(statBytes)
		openIdx := strings.IndexByte(stat, '(')
		closeIdx := strings.LastIndexByte(stat, ')')
		if openIdx < 0 || closeIdx < 0 || closeIdx < openIdx {
			continue
		}
		comm := stat[openIdx+1 : closeIdx]
		f := strings.Fields(stat[closeIdx+1:])
		if len(f) < 13 {
			continue
		}
		ppid, _ := strconv.Atoi(f[1])
		utime, _ := strconv.ParseUint(f[11], 10, 64)
		stime, _ := strconv.ParseUint(f[12], 10, 64)
		secs := (utime + stime) / 100
		uid := ""
		for _, line := range procFileLines(filepath.Join("/proc", e.Name(), "status")) {
			if strings.HasPrefix(line, "Uid:") {
				uid = strings.Fields(line)[1]
				break
			}
		}
		cmdline := comm
		if raw, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline")); err == nil && len(raw) > 0 {
			cmdline = strings.Join(strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00"), " ")
		}
		out = append(out, guestProc{
			PID: pid, PPID: ppid, User: userName(uid),
			Time:    fmt.Sprintf("%d:%02d", secs/60, secs%60),
			Command: cmdline,
		})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].PID < out[b].PID })
	return out
}

// ---------------------------------------------------------------------------
// vm group: export / import (in koto), update / console / clone (to add)

func tarAddFile(tw *tar.Writer, name, path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	hdr, err := tar.FileInfoHeader(st, "")
	if err != nil {
		return err
	}
	hdr.Name = name
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(tw, f)
	return err
}

func cmdVMGroup(rest []string) error {
	if len(rest) == 0 {
		fmt.Print(usageByCmd["vm"])
		return nil
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "export":
		var output string
		fs := newFlags()
		fs.Str("o,output", &output)
		args, err := fs.parse(args, "usage: koto vm export NAME -o FILE\n")
		if err != nil {
			return err
		}
		if len(args) != 1 || output == "" {
			return fail(exitUsage, "usage: koto vm export NAME -o FILE")
		}
		v, err := loadVM(args[0])
		if err != nil {
			return err
		}
		if v.State == "running" || v.State == "paused" {
			return fail(exitFailed, "stop vm %s before exporting", v.Name)
		}
		img, err := resolveImage(v.Image)
		if err != nil {
			return err
		}
		out, err := os.Create(output)
		if err != nil {
			return fail(exitFailed, "%v", err)
		}
		defer out.Close()
		tw := tar.NewWriter(out)
		if err := tarAddFile(tw, "vm.json", vmJSONPath(v.Name)); err != nil {
			return fail(exitFailed, "export: %v", err)
		}
		for _, m := range v.Mounts {
			if m.Volume != "" {
				if err := tarAddFile(tw, "volumes/"+m.Volume+".ext4", volumePath(m.Volume)); err != nil {
					return fail(exitFailed, "export volume %s: %v", m.Volume, err)
				}
			}
		}
		err = filepath.WalkDir(img.dir(), func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(img.dir(), p)
			if err != nil {
				return err
			}
			return tarAddFile(tw, "image/"+rel, p)
		})
		if err != nil {
			return fail(exitFailed, "export image: %v", err)
		}
		if err := tw.Close(); err != nil {
			return fail(exitFailed, "export: %v", err)
		}
		emitEvent("vm", v.Name, "export", output)
		outf("%s", output)
		return nil
	case "import":
		var newName string
		fs := newFlags()
		fs.Str("name", &newName)
		args, err := fs.parse(args, "usage: koto vm import FILE [--name NEW]\n")
		if err != nil {
			return err
		}
		if len(args) != 1 {
			return fail(exitUsage, "usage: koto vm import FILE [--name NEW]")
		}
		f, err := os.Open(args[0])
		if err != nil {
			return fail(exitUsage, "import: %v", err)
		}
		defer f.Close()
		tmp := statePath("tmp", "import-"+randSuffix(8))
		if err := os.MkdirAll(tmp, 0o700); err != nil {
			return fail(exitFailed, "%v", err)
		}
		defer os.RemoveAll(tmp)
		if err := extractTar(f, tmp); err != nil {
			return fail(exitFailed, "import: %v", err)
		}
		var v kotoVM
		if err := readJSON(filepath.Join(tmp, "vm.json"), &v); err != nil {
			return fail(exitFailed, "import: archive has no vm.json")
		}
		if newName != "" {
			if err := validName("vm", newName); err != nil {
				return err
			}
			v.Name = newName
		}
		if fileExists(vmJSONPath(v.Name)) {
			return fail(exitFailed, "vm %q already exists (use --name)", v.Name)
		}
		v.State = "exited"
		v.PID, v.FCPID = 0, 0
		v.StopRequested = false
		if err := os.MkdirAll(vmDir(v.Name), 0o700); err != nil {
			return fail(exitFailed, "%v", err)
		}
		if err := saveVM(&v); err != nil {
			return fail(exitFailed, "%v", err)
		}
		volEntries, _ := os.ReadDir(filepath.Join(tmp, "volumes"))
		for _, e := range volEntries {
			name := strings.TrimSuffix(e.Name(), ".ext4")
			if fileExists(volumePath(name)) {
				return fail(exitFailed, "volume %q already exists on this host", name)
			}
			if err := copyFile(filepath.Join(tmp, "volumes", e.Name()), volumePath(name), 0o600); err != nil {
				return fail(exitFailed, "import volume: %v", err)
			}
			st, _ := os.Stat(volumePath(name))
			saveVolume(&kotoVolume{Name: name, Size: st.Size(), Created: nowStamp()})
		}
		imgDir := filepath.Join(tmp, "image")
		if fileExists(filepath.Join(imgDir, "image.json")) {
			var img kotoImage
			if err := readJSON(filepath.Join(imgDir, "image.json"), &img); err == nil {
				if _, err := loadImage(img.ref()); err != nil {
					if err := copyTree(imgDir, img.dir()); err != nil {
						return fail(exitFailed, "import image: %v", err)
					}
				}
			}
		}
		emitEvent("vm", v.Name, "import", args[0])
		outf("%s", v.Name)
		return nil
	case "update":
		return notBuilt("koto vm update", "It will change cpus/memory/limits and say when a restart is needed.")
	case "console":
		return notBuilt("koto vm console", "Serial console attach. koto logs -f streams the console today.")
	case "clone":
		return notBuilt("koto vm clone", "It will copy a VM with its volumes. koto vm export + import works today.")
	case "migrate":
		return notBuilt("koto vm migrate", "Live migration is planned after v1 (more machines).")
	case "-h", "--help", "help":
		fmt.Print(usageByCmd["vm"])
		return nil
	}
	return fail(exitUsage, "unknown vm command %q. Run koto help vm.", verb)
}

// ---------------------------------------------------------------------------
// snapshots (Firecracker full snapshots: pause, save state+mem, resume)

type snapshotMeta struct {
	Label     string `json:"Label"`
	Created   string `json:"Created"`
	Image     string `json:"Image"`
	CPUs      int    `json:"CPUs"`
	MemoryMiB int    `json:"MemoryMiB"`
	Size      int64  `json:"Size"`
}

func listSnapshots(vmName string) []snapshotMeta {
	var out []snapshotMeta
	entries, _ := os.ReadDir(filepath.Join(vmDir(vmName), "snapshots"))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		var m snapshotMeta
		if readJSON(filepath.Join(vmSnapDir(vmName, e.Name()), "snapshot.json"), &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

func cmdSnapshotGroup(rest []string) error {
	if len(rest) == 0 {
		fmt.Print(usageByCmd["snapshot"])
		return nil
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "create":
		var label string
		fs := newFlags()
		fs.Str("label,name", &label)
		args, err := fs.parse(args, "usage: koto snapshot create NAME [--label L]\n")
		if err != nil {
			return err
		}
		if len(args) != 1 {
			return fail(exitUsage, "usage: koto snapshot create NAME [--label L]")
		}
		v, err := loadVM(args[0])
		if err != nil {
			return err
		}
		if v.State != "running" {
			return fail(exitFailed, "vm %s is not running", v.Name)
		}
		if label == "" {
			label = "snap-" + time.Now().UTC().Format("20060102-150405")
		}
		if err := validName("snapshot", label); err != nil {
			return err
		}
		snap := vmSnapDir(v.Name, label)
		if fileExists(snap) {
			return fail(exitFailed, "snapshot %q already exists for vm %s", label, v.Name)
		}
		if err := os.MkdirAll(snap, 0o700); err != nil {
			return fail(exitFailed, "%v", err)
		}
		client := newFCClient(vmAPIPath(v.Name))
		if err := client.do("PATCH", "/vm", map[string]any{"state": "Paused"}); err != nil {
			return err
		}
		err = client.do("PUT", "/snapshot/create", map[string]any{
			"snapshot_type": "Full",
			"snapshot_path": filepath.Join(snap, "vmstate"),
			"mem_file_path": filepath.Join(snap, "mem"),
		})
		resumeErr := client.do("PATCH", "/vm", map[string]any{"state": "Resumed"})
		if err != nil {
			_ = os.RemoveAll(snap)
			return err
		}
		if resumeErr != nil {
			return resumeErr
		}
		meta := snapshotMeta{Label: label, Created: nowStamp(), Image: v.Image, CPUs: v.CPUs, MemoryMiB: v.MemoryMiB, Size: dirSize(snap)}
		if err := writeJSON(filepath.Join(snap, "snapshot.json"), &meta); err != nil {
			return fail(exitFailed, "%v", err)
		}
		emitEvent("snapshot", v.Name+"/"+label, "create", "")
		outf("%s", label)
		return nil
	case "ls":
		var lf listFlags
		fs := newFlags()
		addListFlags(fs, &lf)
		args, err := fs.parse(args, "usage: koto snapshot ls [NAME]\n")
		if err != nil {
			return err
		}
		var names []string
		if len(args) == 1 {
			if _, err := loadVM(args[0]); err != nil {
				return err
			}
			names = []string{args[0]}
		} else {
			for _, v := range listVMs() {
				names = append(names, v.Name)
			}
		}
		var rows []map[string]any
		for _, n := range names {
			for _, m := range listSnapshots(n) {
				rows = append(rows, map[string]any{
					"VM": n, "Label": m.Label, "Created": ago(m.Created),
					"Image": m.Image, "Size": humanSize(m.Size),
				})
			}
		}
		cols := []column{{"VM", "VM"}, {"Label", "LABEL"}, {"Image", "IMAGE"}, {"Size", "SIZE"}, {"Created", "CREATED"}}
		return renderRows(rows, cols, lf, "Label")
	case "restore":
		var label string
		fs := newFlags()
		fs.Str("label,name", &label)
		args, err := fs.parse(args, "usage: koto snapshot restore NAME --label L\n")
		if err != nil {
			return err
		}
		if len(args) != 1 || label == "" {
			return fail(exitUsage, "usage: koto snapshot restore NAME --label L")
		}
		v, err := loadVM(args[0])
		if err != nil {
			return err
		}
		if v.State == "running" || v.State == "paused" {
			return fail(exitFailed, "stop vm %s before restoring a snapshot", v.Name)
		}
		snap := vmSnapDir(v.Name, label)
		if !fileExists(filepath.Join(snap, "vmstate")) {
			return notFound("snapshot", v.Name+"/"+label)
		}
		if err := requireRoot("snapshot restore"); err != nil {
			return err
		}
		if v.Network != "none" {
			n, err := loadNetwork(v.Network)
			if err != nil {
				return err
			}
			if err := hostSetupNetwork(n); err != nil {
				return err
			}
			if err := vmNetUp(v, n); err != nil {
				return err
			}
			if err := portsUp(v, n); err != nil {
				return err
			}
		}
		log, err := os.OpenFile(vmSupLogPath(v.Name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return fail(exitFailed, "%v", err)
		}
		defer log.Close()
		cmd := exec.Command(selfPath(), "supervisor", v.Name, "restore", label)
		cmd.Stdout, cmd.Stderr = log, log
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			return fail(exitHost, "cannot start supervisor: %v", err)
		}
		go func() { _ = cmd.Wait() }()
		emitEvent("snapshot", v.Name+"/"+label, "restore", "")
		outf("%s", v.Name)
		return nil
	case "rm":
		var label string
		var force bool
		fs := newFlags()
		fs.Str("label,name", &label)
		fs.Bool("f,force", &force)
		args, err := fs.parse(args, "usage: koto snapshot rm NAME --label L [-f]\n")
		if err != nil {
			return err
		}
		if len(args) != 1 || label == "" {
			return fail(exitUsage, "usage: koto snapshot rm NAME --label L")
		}
		if _, err := loadVM(args[0]); err != nil {
			return err
		}
		snap := vmSnapDir(args[0], label)
		if !fileExists(snap) {
			return notFound("snapshot", args[0]+"/"+label)
		}
		if err := confirm(force, "remove snapshot "+args[0]+"/"+label); err != nil {
			return err
		}
		if err := os.RemoveAll(snap); err != nil {
			return fail(exitFailed, "%v", err)
		}
		emitEvent("snapshot", args[0]+"/"+label, "rm", "")
		outf("%s", label)
		return nil
	case "-h", "--help", "help":
		fmt.Print(usageByCmd["snapshot"])
		return nil
	}
	return fail(exitUsage, "unknown snapshot command %q. usage: koto snapshot <create|ls|restore|rm>", verb)
}

// ---------------------------------------------------------------------------
// volumes

func cmdVolumeGroup(rest []string) error {
	if len(rest) == 0 {
		fmt.Print(usageByCmd["volume"])
		return nil
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "create":
		var size string
		fs := newFlags()
		fs.Str("size", &size)
		args, err := fs.parse(args, "usage: koto volume create [--size 1g] NAME\n")
		if err != nil {
			return err
		}
		if len(args) != 1 {
			return fail(exitUsage, "usage: koto volume create [--size 1g] NAME")
		}
		name := args[0]
		if err := validName("volume", name); err != nil {
			return err
		}
		if fileExists(volumePath(name)) {
			return fail(exitFailed, "volume %q already exists", name)
		}
		if size == "" {
			size = "1g"
		}
		bytesN, err := parseSize(size)
		if err != nil {
			return err
		}
		if bytesN < 16<<20 {
			return fail(exitUsage, "volume size must be at least 16MiB")
		}
		if _, err := lookTool("mkfs.ext4"); err != nil {
			return err
		}
		if err := ensureHome(); err != nil {
			return err
		}
		f, err := os.Create(volumePath(name))
		if err != nil {
			return fail(exitFailed, "%v", err)
		}
		if err := f.Truncate(bytesN); err != nil {
			f.Close()
			return fail(exitFailed, "%v", err)
		}
		f.Close()
		if err := runTool("mkfs.ext4", "-q", "-F", volumePath(name)); err != nil {
			_ = os.Remove(volumePath(name))
			return err
		}
		if err := saveVolume(&kotoVolume{Name: name, Size: bytesN, Created: nowStamp()}); err != nil {
			return fail(exitFailed, "%v", err)
		}
		emitEvent("volume", name, "create", humanSize(bytesN))
		outf("%s", name)
		return nil
	case "ls":
		var lf listFlags
		fs := newFlags()
		addListFlags(fs, &lf)
		args, err := fs.parse(args, "usage: koto volume ls\n")
		if err != nil {
			return err
		}
		if len(args) > 0 {
			return fail(exitUsage, "volume ls takes no arguments")
		}
		var rows []map[string]any
		for _, vol := range listVolumes() {
			attached, mount := "", ""
			for _, v := range volumeAttachments(vol.Name) {
				attached = v.Name
				for _, m := range v.Mounts {
					if m.Volume == vol.Name {
						mount = m.Dest
					}
				}
				break
			}
			rows = append(rows, map[string]any{
				"Name": vol.Name, "Size": humanSize(vol.Size),
				"Used": humanSize(volumeUsedBytes(vol.Name)), "AttachedTo": attached, "Mount": mount,
			})
		}
		cols := []column{{"Name", "NAME"}, {"Size", "SIZE"}, {"Used", "USED"}, {"AttachedTo", "ATTACHED TO"}, {"Mount", "MOUNT"}}
		return renderRows(rows, cols, lf, "Name")
	case "inspect":
		if len(args) == 0 {
			return fail(exitUsage, "usage: koto volume inspect NAME...")
		}
		var objs []any
		for _, name := range args {
			vol, err := loadVolume(name)
			if err != nil {
				return err
			}
			free, ok := volumeFreeBytes(name)
			freeStr := "unknown (dumpe2fs missing)"
			if ok {
				freeStr = humanSize(free)
			}
			var attached []string
			for _, v := range volumeAttachments(name) {
				attached = append(attached, v.Name)
			}
			objs = append(objs, struct {
				*kotoVolume
				Used        string   `json:"Used"`
				Free        string   `json:"Free"`
				AttachedVMs []string `json:"AttachedVMs"`
				Path        string   `json:"Path"`
			}{vol, humanSize(volumeUsedBytes(name)), freeStr, attached, volumePath(name)})
		}
		return inspectObjects(objs, "")
	case "attach":
		var mount string
		var readOnly bool
		fs := newFlags()
		fs.Str("mount", &mount)
		fs.Bool("read-only,ro", &readOnly)
		args, err := fs.parse(args, "usage: koto volume attach NAME VM --mount /PATH [--read-only]\n")
		if err != nil {
			return err
		}
		if len(args) != 2 || mount == "" || !strings.HasPrefix(mount, "/") {
			return fail(exitUsage, "usage: koto volume attach NAME VM --mount /PATH [--read-only]")
		}
		if _, err := loadVolume(args[0]); err != nil {
			return err
		}
		v, err := loadVM(args[1])
		if err != nil {
			return err
		}
		for _, m := range v.Mounts {
			if m.Volume == args[0] {
				return fail(exitFailed, "volume %s is already attached to %s at %s", args[0], v.Name, m.Dest)
			}
			if m.Dest == mount {
				return fail(exitFailed, "something is already mounted at %s in %s", mount, v.Name)
			}
		}
		if !readOnly {
			for _, other := range volumeAttachments(args[0]) {
				if other.Name != v.Name && (other.State == "running" || other.State == "paused") {
					return fail(exitFailed, "volume %s is attached to running vm %s (ext4 is single-writer; use --read-only to share)", args[0], other.Name)
				}
			}
		}
		v.Mounts = append(v.Mounts, vmMount{Volume: args[0], Dest: mount, RO: readOnly})
		if err := saveVM(v); err != nil {
			return fail(exitFailed, "%v", err)
		}
		emitEvent("volume", args[0], "attach", v.Name+":"+mount)
		outf("%s", args[0])
		if v.State == "running" || v.State == "paused" {
			logf("note: restart vm %s to apply (Firecracker cannot hot-plug drives)", v.Name)
		}
		return nil
	case "detach":
		args, err := newFlags().parse(args, "usage: koto volume detach NAME VM\n")
		if err != nil {
			return err
		}
		if len(args) != 2 {
			return fail(exitUsage, "usage: koto volume detach NAME VM")
		}
		v, err := loadVM(args[1])
		if err != nil {
			return err
		}
		found := false
		var kept []vmMount
		for _, m := range v.Mounts {
			if m.Volume == args[0] {
				found = true
				continue
			}
			kept = append(kept, m)
		}
		if !found {
			return fail(exitFailed, "volume %s is not attached to %s", args[0], v.Name)
		}
		v.Mounts = kept
		if err := saveVM(v); err != nil {
			return fail(exitFailed, "%v", err)
		}
		emitEvent("volume", args[0], "detach", v.Name)
		outf("%s", args[0])
		if v.State == "running" || v.State == "paused" {
			logf("note: restart vm %s to apply", v.Name)
		}
		return nil
	case "resize":
		var size string
		fs := newFlags()
		fs.Str("size", &size)
		args, err := fs.parse(args, "usage: koto volume resize NAME --size SIZE\n")
		if err != nil {
			return err
		}
		if len(args) != 1 || size == "" {
			return fail(exitUsage, "usage: koto volume resize NAME --size SIZE")
		}
		vol, err := loadVolume(args[0])
		if err != nil {
			return err
		}
		newSize, err := parseSize(size)
		if err != nil {
			return err
		}
		if newSize <= vol.Size {
			return fail(exitUsage, "volumes only grow, never shrink (%s -> %s requested)", humanSize(vol.Size), humanSize(newSize))
		}
		for _, other := range volumeAttachments(vol.Name) {
			if other.State == "running" || other.State == "paused" {
				return fail(exitFailed, "volume %s is attached to running vm %s; stop it first", vol.Name, other.Name)
			}
		}
		for _, t := range []string{"e2fsck", "resize2fs"} {
			if _, err := lookTool(t); err != nil {
				return err
			}
		}
		if err := runTool("e2fsck", "-fy", volumePath(vol.Name)); err != nil {
			return err
		}
		if err := os.Truncate(volumePath(vol.Name), newSize); err != nil {
			return fail(exitFailed, "%v", err)
		}
		if err := runTool("resize2fs", volumePath(vol.Name)); err != nil {
			return err
		}
		old := vol.Size
		vol.Size = newSize
		if err := saveVolume(vol); err != nil {
			return fail(exitFailed, "%v", err)
		}
		emitEvent("volume", vol.Name, "resize", humanSize(newSize))
		outf("%s  %s -> %s  (ext4 checked)", vol.Name, humanSize(old), humanSize(newSize))
		return nil
	case "clone":
		args, err := newFlags().parse(args, "usage: koto volume clone SOURCE DEST\n")
		if err != nil {
			return err
		}
		if len(args) != 2 {
			return fail(exitUsage, "usage: koto volume clone SOURCE DEST")
		}
		src, err := loadVolume(args[0])
		if err != nil {
			return err
		}
		if err := validName("volume", args[1]); err != nil {
			return err
		}
		if fileExists(volumePath(args[1])) {
			return fail(exitFailed, "volume %q already exists", args[1])
		}
		for _, other := range volumeAttachments(src.Name) {
			if other.State == "running" || other.State == "paused" {
				return fail(exitFailed, "volume %s is attached to running vm %s; stop it first for a consistent clone", src.Name, other.Name)
			}
		}
		if err := copyFile(volumePath(src.Name), volumePath(args[1]), 0o600); err != nil {
			return fail(exitFailed, "clone: %v", err)
		}
		if err := saveVolume(&kotoVolume{Name: args[1], Size: src.Size, Created: nowStamp()}); err != nil {
			return fail(exitFailed, "%v", err)
		}
		emitEvent("volume", args[1], "clone", "from "+src.Name)
		outf("%s", args[1])
		return nil
	case "check":
		args, err := newFlags().parse(args, "usage: koto volume check NAME\n")
		if err != nil {
			return err
		}
		if len(args) != 1 {
			return fail(exitUsage, "usage: koto volume check NAME")
		}
		if _, err := loadVolume(args[0]); err != nil {
			return err
		}
		p, err := lookTool("e2fsck")
		if err != nil {
			return err
		}
		out, err := exec.Command(p, "-fn", volumePath(args[0])).CombinedOutput()
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 1 {
				outf("%s: clean (minor issues noted)\n%s", args[0], strings.TrimSpace(string(out)))
				return nil
			}
			return fail(exitFailed, "%s: filesystem check failed\n%s", args[0], strings.TrimSpace(string(out)))
		}
		outf("%s: clean", args[0])
		return nil
	case "format":
		var force bool
		fs := newFlags()
		fs.Bool("force,f", &force)
		args, err := fs.parse(args, "usage: koto volume format NAME [--force]\n")
		if err != nil {
			return err
		}
		if len(args) != 1 {
			return fail(exitUsage, "usage: koto volume format NAME [--force]")
		}
		vol, err := loadVolume(args[0])
		if err != nil {
			return err
		}
		if att := volumeAttachments(vol.Name); len(att) > 0 {
			return fail(exitFailed, "volume %s is attached to %s; detach it first", vol.Name, att[0].Name)
		}
		if err := confirm(force, "format volume "+vol.Name+" (destroys all data)"); err != nil {
			return err
		}
		if err := runTool("mkfs.ext4", "-q", "-F", volumePath(vol.Name)); err != nil {
			return err
		}
		emitEvent("volume", vol.Name, "format", "")
		outf("%s", vol.Name)
		return nil
	case "rm":
		var force bool
		fs := newFlags()
		fs.Bool("f,force", &force)
		args, err := fs.parse(args, "usage: koto volume rm [-f] NAME...\n")
		if err != nil {
			return err
		}
		if len(args) == 0 {
			return fail(exitUsage, "usage: koto volume rm NAME...")
		}
		for _, name := range args {
			if _, err := loadVolume(name); err != nil {
				return err
			}
			if att := volumeAttachments(name); len(att) > 0 {
				return fail(exitFailed, "volume %s is attached to %s; detach it first", name, att[0].Name)
			}
			if err := confirm(force, "remove volume "+name); err != nil {
				return err
			}
			if err := os.Remove(volumePath(name)); err != nil {
				return fail(exitFailed, "%v", err)
			}
			_ = os.Remove(statePath("volumes", name+".json"))
			emitEvent("volume", name, "rm", "")
			outf("%s", name)
		}
		return nil
	case "backup":
		return notBuilt("koto volume backup", "Compressed backups. koto volume clone works today.")
	case "restore":
		return notBuilt("koto volume restore", "")
	case "snapshot":
		return notBuilt("koto volume snapshot", "Point-in-time copies. koto volume clone works today.")
	case "cp":
		return notBuilt("koto volume cp", "Copy files without a running VM. koto cp NAME:/path works with a running VM.")
	case "prune":
		return notBuilt("koto volume prune", "Remove unattached volumes. koto system prune cleans exited VMs and unused images today.")
	case "-h", "--help", "help":
		fmt.Print(usageByCmd["volume"])
		return nil
	}
	return fail(exitUsage, "unknown volume command %q. Run koto help volume.", verb)
}

// ---------------------------------------------------------------------------
// networks

func removeSubnetRules(subnet string) {
	for _, table := range []string{"inet", "ip"} {
		out, err := runToolOut("nft", "-a", "list", "table", table, "koto")
		if err != nil {
			continue
		}
		chain := ""
		for _, line := range strings.Split(out, "\n") {
			t := strings.TrimSpace(line)
			if strings.HasPrefix(t, "chain ") {
				chain = strings.Fields(t)[1]
			}
			if strings.Contains(line, subnet) {
				if m := nftHandleRe.FindStringSubmatch(line); m != nil && chain != "" {
					_ = runTool("nft", "delete", "rule", table, "koto", chain, "handle", m[1])
				}
			}
		}
	}
}

func cmdNetworkGroup(rest []string) error {
	if len(rest) == 0 {
		fmt.Print(usageByCmd["network"])
		return nil
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "create":
		var subnet, mode string
		fs := newFlags()
		fs.Str("subnet", &subnet)
		fs.Str("mode", &mode)
		args, err := fs.parse(args, "usage: koto network create [--subnet CIDR] [--mode bridge] NAME\n")
		if err != nil {
			return err
		}
		if len(args) != 1 {
			return fail(exitUsage, "usage: koto network create [--subnet CIDR] NAME")
		}
		name := args[0]
		if err := validName("network", name); err != nil {
			return err
		}
		if _, err := loadNetwork(name); err == nil {
			return fail(exitFailed, "network %q already exists", name)
		}
		if mode == "user" {
			return notBuilt("koto network create --mode user", "Userspace networking for cloud hosts without bridge permission.")
		}
		if mode != "" && mode != "bridge" {
			return fail(exitUsage, "invalid --mode %q (bridge; user is not built yet)", mode)
		}
		if subnet == "" {
			if name == defaultNetworkName {
				subnet = defaultSubnet
			} else {
				return fail(exitUsage, "--subnet is required for new networks (e.g. --subnet 10.50.0.0/24)")
			}
		}
		ip, ipnet, err := net.ParseCIDR(subnet)
		if err != nil || ip.To4() == nil {
			return fail(exitUsage, "invalid --subnet %q (want an IPv4 CIDR like 10.50.0.0/24)", subnet)
		}
		ones, bits := ipnet.Mask.Size()
		if ones > 30 {
			return fail(exitUsage, "subnet %s is too small (need at least a /30)", subnet)
		}
		_ = bits
		gw := make(net.IP, 4)
		copy(gw, ipnet.IP.To4())
		gw[3]++
		n := &kotoNetwork{
			Name: name, Subnet: ipnet.String(), Gateway: gw.String(),
			Mode: "bridge", Bridge: bridgeNameFor(name), Created: nowStamp(),
		}
		if err := hostSetupNetwork(n); err != nil {
			return err
		}
		if err := saveNetwork(n); err != nil {
			return fail(exitFailed, "%v", err)
		}
		emitEvent("network", name, "create", n.Subnet)
		outf("%s", name)
		return nil
	case "ls":
		var lf listFlags
		fs := newFlags()
		addListFlags(fs, &lf)
		args, err := fs.parse(args, "usage: koto network ls\n")
		if err != nil {
			return err
		}
		if len(args) > 0 {
			return fail(exitUsage, "network ls takes no arguments")
		}
		var rows []map[string]any
		for _, n := range listNetworks() {
			rows = append(rows, map[string]any{
				"Name": n.Name, "Subnet": n.Subnet, "Gateway": n.Gateway,
				"Mode": n.Mode, "Bridge": n.Bridge, "Members": len(n.Members),
			})
		}
		cols := []column{{"Name", "NAME"}, {"Subnet", "SUBNET"}, {"Gateway", "GATEWAY"}, {"Mode", "MODE"}, {"Bridge", "BRIDGE"}, {"Members", "MEMBERS"}}
		return renderRows(rows, cols, lf, "Name")
	case "inspect":
		if len(args) != 1 {
			return fail(exitUsage, "usage: koto network inspect NAME")
		}
		n, err := loadNetwork(args[0])
		if err != nil {
			return err
		}
		members := []map[string]any{}
		for _, v := range listVMs() {
			if v.Network == n.Name {
				members = append(members, map[string]any{"Name": v.Name, "IP": v.IP, "State": v.State})
			}
		}
		return inspectObjects([]any{struct {
			*kotoNetwork
			MemberDetail []map[string]any `json:"MemberDetail"`
		}{n, members}}, "")
	case "connect", "disconnect":
		args, err := newFlags().parse(args, "usage: koto network "+verb+" NETWORK VM\n")
		if err != nil {
			return err
		}
		if len(args) != 2 {
			return fail(exitUsage, "usage: koto network %s NETWORK VM", verb)
		}
		n, err := loadNetwork(args[0])
		if err != nil {
			return err
		}
		v, err := loadVM(args[1])
		if err != nil {
			return err
		}
		if verb == "connect" {
			if v.Network == n.Name {
				return fail(exitFailed, "vm %s is already on network %s", v.Name, n.Name)
			}
			if v.Network != "none" && v.Network != "" {
				if old, err := loadNetwork(v.Network); err == nil {
					old.Members = removeString(old.Members, v.Name)
					_ = saveNetwork(old)
				}
			}
			ip, err := nextFreeIP(n)
			if err != nil {
				return err
			}
			v.Network, v.IP = n.Name, ip
			n.Members = appendUnique(n.Members, v.Name)
		} else {
			if v.Network != n.Name {
				return fail(exitFailed, "vm %s is not on network %s", v.Name, n.Name)
			}
			v.Network, v.IP = "none", ""
			n.Members = removeString(n.Members, v.Name)
		}
		if err := saveVM(v); err != nil {
			return fail(exitFailed, "%v", err)
		}
		if err := saveNetwork(n); err != nil {
			return fail(exitFailed, "%v", err)
		}
		emitEvent("network", n.Name, verb, v.Name)
		outf("%s", v.Name)
		if v.State == "running" || v.State == "paused" {
			logf("note: restart vm %s to apply the network change", v.Name)
		}
		return nil
	case "rm":
		var force bool
		fs := newFlags()
		fs.Bool("f,force", &force)
		args, err := fs.parse(args, "usage: koto network rm [-f] NAME\n")
		if err != nil {
			return err
		}
		if len(args) != 1 {
			return fail(exitUsage, "usage: koto network rm NAME")
		}
		n, err := loadNetwork(args[0])
		if err != nil {
			return err
		}
		for _, v := range listVMs() {
			if v.Network == n.Name {
				return fail(exitFailed, "network %s still has member %s; disconnect or rm it first", n.Name, v.Name)
			}
		}
		if err := confirm(force, "remove network "+n.Name); err != nil {
			return err
		}
		if linkExists(n.Bridge) {
			if err := requireRoot("network rm"); err != nil {
				return err
			}
			_ = runTool("ip", "link", "del", n.Bridge)
		}
		removeSubnetRules(n.Subnet)
		_ = os.Remove(statePath("networks", n.Name+".json"))
		emitEvent("network", n.Name, "rm", "")
		outf("%s", n.Name)
		return nil
	case "policy":
		return notBuilt("koto network policy", "Egress and VM-to-VM rules.")
	case "dns":
		return notBuilt("koto network dns", "Name resolution (name.koto) on a network.")
	case "-h", "--help", "help":
		fmt.Print(usageByCmd["network"])
		return nil
	}
	return fail(exitUsage, "unknown network command %q. Run koto help network.", verb)
}

// ---------------------------------------------------------------------------
// kernels

func cmdKernelGroup(rest []string) error {
	if len(rest) == 0 {
		fmt.Print(usageByCmd["kernel"])
		return nil
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "ls":
		var lf listFlags
		fs := newFlags()
		addListFlags(fs, &lf)
		args, err := fs.parse(args, "usage: koto kernel ls\n")
		if err != nil {
			return err
		}
		if len(args) > 0 {
			return fail(exitUsage, "kernel ls takes no arguments")
		}
		current := kernelPath()
		var rows []map[string]any
		for _, k := range listKernels() {
			rows = append(rows, map[string]any{
				"Name": k.Name, "Version": k.Version, "InUse": k.Path == current,
				"Created": ago(k.Created), "Path": k.Path,
			})
		}
		cols := []column{{"Name", "NAME"}, {"Version", "VERSION"}, {"InUse", "IN USE"}, {"Created", "CREATED"}}
		return renderRows(rows, cols, lf, "Name")
	case "install":
		var file, version string
		fs := newFlags()
		fs.Str("file", &file)
		fs.Str("version", &version)
		args, err := fs.parse(args, "usage: koto kernel install NAME --file PATH [--version V]\n")
		if err != nil {
			return err
		}
		if len(args) != 1 || file == "" {
			return fail(exitUsage, "usage: koto kernel install NAME --file PATH [--version V]")
		}
		name := args[0]
		if err := validName("kernel", name); err != nil {
			return err
		}
		if !fileExists(file) {
			return notFound("kernel file", file)
		}
		dst := filepath.Join(kernelDir(name), "vmlinux")
		if err := copyFile(file, dst, 0o600); err != nil {
			return fail(exitFailed, "%v", err)
		}
		digest, err := sha256File(dst)
		if err != nil {
			return fail(exitFailed, "%v", err)
		}
		k := &kotoKernel{Name: name, Version: version, Path: dst, Digest: digest, Created: nowStamp()}
		if err := writeJSON(filepath.Join(kernelDir(name), "kernel.json"), k); err != nil {
			return fail(exitFailed, "%v", err)
		}
		emitEvent("kernel", name, "install", version)
		outf("%s", name)
		return nil
	case "inspect":
		if len(args) == 0 {
			return fail(exitUsage, "usage: koto kernel inspect NAME...")
		}
		var objs []any
		for _, a := range args {
			k, err := loadKernel(a)
			if err != nil {
				return err
			}
			objs = append(objs, k)
		}
		return inspectObjects(objs, "")
	case "verify":
		if len(args) != 1 {
			return fail(exitUsage, "usage: koto kernel verify NAME")
		}
		k, err := loadKernel(args[0])
		if err != nil {
			return err
		}
		digest, err := sha256File(k.Path)
		if err != nil || digest != k.Digest {
			return fail(exitFailed, "kernel %s: sha256 does not match", k.Name)
		}
		outf("ok  sha256 matches")
		f, err := os.Open(k.Path)
		if err != nil {
			return fail(exitFailed, "%v", err)
		}
		magic := make([]byte, 4)
		_, _ = io.ReadFull(f, magic)
		f.Close()
		if string(magic) != "\x7fELF" {
			return fail(exitFailed, "kernel %s: not an ELF file (Firecracker wants an uncompressed vmlinux)", k.Name)
		}
		outf("ok  ELF kernel image")
		return nil
	case "use":
		if len(args) != 1 {
			return fail(exitUsage, "usage: koto kernel use NAME")
		}
		k, err := loadKernel(args[0])
		if err != nil {
			return err
		}
		cfg := loadHostConfig()
		cfg.Kernel = k.Path
		if err := saveHostConfig(cfg); err != nil {
			return fail(exitFailed, "%v", err)
		}
		outf("%s", k.Name)
		return nil
	case "remove":
		var force bool
		fs := newFlags()
		fs.Bool("f,force", &force)
		args, err := fs.parse(args, "usage: koto kernel remove NAME [-f]\n")
		if err != nil {
			return err
		}
		if len(args) != 1 {
			return fail(exitUsage, "usage: koto kernel remove NAME")
		}
		k, err := loadKernel(args[0])
		if err != nil {
			return err
		}
		if k.Path == kernelPath() {
			return fail(exitFailed, "kernel %s is the current default; koto kernel use another one first", k.Name)
		}
		if err := confirm(force, "remove kernel "+k.Name); err != nil {
			return err
		}
		if err := os.RemoveAll(kernelDir(k.Name)); err != nil {
			return fail(exitFailed, "%v", err)
		}
		emitEvent("kernel", k.Name, "remove", "")
		outf("%s", k.Name)
		return nil
	case "-h", "--help", "help":
		fmt.Print(usageByCmd["kernel"])
		return nil
	}
	return fail(exitUsage, "unknown kernel command %q. Run koto help kernel.", verb)
}

// ---------------------------------------------------------------------------
// os: minimal guest bases

func cmdOSGroup(rest []string) error {
	if len(rest) == 0 {
		fmt.Print(usageByCmd["os"])
		return nil
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "pull":
		args, err := newFlags().parse(args, "usage: koto os pull IMAGE (e.g. alpine:3.20)\n")
		if err != nil {
			return err
		}
		if len(args) != 1 {
			return fail(exitUsage, "usage: koto os pull IMAGE")
		}
		ref, err := parseImageRef(args[0])
		if err != nil {
			return err
		}
		for _, t := range []string{"skopeo", "umoci", "mksquashfs"} {
			if _, err := lookTool(t); err != nil {
				return err
			}
		}
		src := ref.String()
		if ref.Registry == "" {
			if strings.Contains(ref.Repo, "/") {
				src = "docker.io/" + ref.Repo + ":" + ref.Tag
			} else {
				src = "docker.io/library/" + ref.Repo + ":" + ref.Tag
			}
		}
		if err := ensureHome(); err != nil {
			return err
		}
		tmp := statePath("tmp", "os-"+randSuffix(8))
		if err := os.MkdirAll(tmp, 0o700); err != nil {
			return fail(exitFailed, "%v", err)
		}
		defer os.RemoveAll(tmp)
		outf("pulling %s", src)
		if err := runTool("skopeo", "copy", "docker://"+src, "oci:"+tmp+":base"); err != nil {
			return err
		}
		outf("unpacking layers")
		bundle := filepath.Join(tmp, "bundle")
		if err := runTool("umoci", "unpack", "--image", tmp+":base", bundle); err != nil {
			return err
		}
		rootDir := filepath.Join(bundle, "rootfs")
		outf("stripping /usr/share/man /usr/share/doc package caches")
		removeInRootfs(rootDir, []string{"/usr/share/man", "/usr/share/doc", "/usr/share/info", "/var/cache/apk", "/var/lib/apt/lists", "/var/cache/apt"}, nil)
		ensureGuestDirs(rootDir)
		outf("installing /koto-init")
		outf("packing squashfs (zstd)")
		squash := filepath.Join(tmp, "rootfs.squashfs")
		digest, size, err := packRootfs(rootDir, squash)
		if err != nil {
			return err
		}
		base := ref.Repo
		if i := strings.LastIndex(base, "/"); i >= 0 {
			base = base[i+1:]
		}
		img := &kotoImage{
			Name: "os/" + base, Tag: ref.Tag,
			ID: shortDigest(digest), Digest: digest, Size: size, Created: nowStamp(),
			Config: imageConfig{Cmd: []string{"/bin/sh"}, Env: []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"}},
		}
		_ = os.RemoveAll(img.dir())
		if err := os.MkdirAll(img.dir(), 0o700); err != nil {
			return fail(exitFailed, "%v", err)
		}
		if err := copyFile(squash, img.rootfs(), 0o600); err != nil {
			return fail(exitFailed, "%v", err)
		}
		if err := saveImage(img); err != nil {
			return fail(exitFailed, "%v", err)
		}
		emitEvent("image", img.ref().String(), "os-pull", src)
		outf("%s  %s…  %s", img.ref().String(), shortDigest(digest), humanSize(size))
		return nil
	case "ls":
		var lf listFlags
		fs := newFlags()
		addListFlags(fs, &lf)
		args, err := fs.parse(args, "usage: koto os ls\n")
		if err != nil {
			return err
		}
		if len(args) > 0 {
			return fail(exitUsage, "os ls takes no arguments")
		}
		var rows []map[string]any
		for _, img := range listImages() {
			if !strings.HasPrefix(img.Name, "os/") {
				continue
			}
			rows = append(rows, map[string]any{
				"Name": img.Name, "Tag": img.Tag, "Size": humanSize(img.Size), "Created": ago(img.Created),
			})
		}
		cols := []column{{"Name", "NAME"}, {"Tag", "TAG"}, {"Size", "SIZE"}, {"Created", "CREATED"}}
		return renderRows(rows, cols, lf, "Name")
	case "-h", "--help", "help":
		fmt.Print(usageByCmd["os"])
		return nil
	}
	return fail(exitUsage, "unknown os command %q. usage: koto os <pull|ls>", verb)
}

// ---------------------------------------------------------------------------
// profiles: named size presets

func cmdProfileGroup(rest []string) error {
	if len(rest) == 0 {
		fmt.Print(usageByCmd["profile"])
		return nil
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "create":
		var cpus int
		var memory string
		fs := newFlags()
		fs.Int("cpus", &cpus)
		fs.Str("memory", &memory)
		args, err := fs.parse(args, "usage: koto profile create NAME --cpus N --memory MiB\n")
		if err != nil {
			return err
		}
		if len(args) != 1 || cpus < 1 || memory == "" {
			return fail(exitUsage, "usage: koto profile create NAME --cpus N --memory MiB")
		}
		if err := validName("profile", args[0]); err != nil {
			return err
		}
		mib, err := parseMemory(memory)
		if err != nil {
			return err
		}
		p := &kotoProfile{Name: args[0], CPUs: cpus, MemoryMiB: mib, Created: nowStamp()}
		if err := writeJSON(statePath("profiles", p.Name+".json"), p); err != nil {
			return fail(exitFailed, "%v", err)
		}
		emitEvent("profile", p.Name, "create", "")
		outf("%s", p.Name)
		return nil
	case "ls":
		var lf listFlags
		fs := newFlags()
		addListFlags(fs, &lf)
		args, err := fs.parse(args, "usage: koto profile ls\n")
		if err != nil {
			return err
		}
		if len(args) > 0 {
			return fail(exitUsage, "profile ls takes no arguments")
		}
		current := loadHostConfig().Profile
		var rows []map[string]any
		for _, p := range listProfiles() {
			rows = append(rows, map[string]any{
				"Name": p.Name, "CPUs": p.CPUs, "Memory": fmt.Sprintf("%dMiB", p.MemoryMiB),
				"InUse": p.Name == current, "Created": ago(p.Created),
			})
		}
		cols := []column{{"Name", "NAME"}, {"CPUs", "CPUS"}, {"Memory", "MEMORY"}, {"InUse", "IN USE"}}
		return renderRows(rows, cols, lf, "Name")
	case "use":
		if len(args) != 1 {
			return fail(exitUsage, "usage: koto profile use NAME")
		}
		p, err := loadProfile(args[0])
		if err != nil {
			return err
		}
		cfg := loadHostConfig()
		cfg.Profile = p.Name
		if err := saveHostConfig(cfg); err != nil {
			return fail(exitFailed, "%v", err)
		}
		outf("%s", p.Name)
		return nil
	case "inspect":
		if len(args) == 0 {
			return fail(exitUsage, "usage: koto profile inspect NAME...")
		}
		var objs []any
		for _, a := range args {
			p, err := loadProfile(a)
			if err != nil {
				return err
			}
			objs = append(objs, p)
		}
		return inspectObjects(objs, "")
	case "-h", "--help", "help":
		fmt.Print(usageByCmd["profile"])
		return nil
	}
	return fail(exitUsage, "unknown profile command %q. usage: koto profile <create|ls|use|inspect>", verb)
}

// ---------------------------------------------------------------------------
// security check

func cmdSecurityGroup(rest []string) error {
	if len(rest) == 0 {
		fmt.Print(usageByCmd["security"])
		return nil
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "check":
		if _, err := newFlags().parse(args, usageByCmd["security"]); err != nil {
			return err
		}
		bad := false
		if st, err := os.Stat(home()); err == nil {
			if st.Mode().Perm()&0o077 != 0 {
				logf("warn  %s is group/other accessible (chmod 700 recommended)", home())
			} else {
				outf("ok    %s permissions", home())
			}
		}
		tp := statePath("tokens.json")
		if st, err := os.Stat(tp); err == nil {
			if st.Mode().Perm()&0o077 != 0 {
				logf("FAIL  %s is group/other readable; it holds registry tokens", tp)
				bad = true
			} else {
				outf("ok    registry token file permissions")
			}
		}
		if os.Getenv("KOTO_TOKEN") != "" {
			logf("warn  KOTO_TOKEN is set in the environment (visible to child processes)")
		}
		if st, err := os.Stat("/dev/kvm"); err == nil {
			outf("ok    /dev/kvm present (mode %s)", st.Mode().Perm())
		} else {
			logf("warn  /dev/kvm missing; VMs cannot start")
		}
		if os.Geteuid() == 0 {
			logf("note  running as root (needed for bridge/tap/nftables)")
		}
		exposed := 0
		for _, v := range listVMs() {
			if v.State != "running" {
				continue
			}
			for _, p := range v.Ports {
				exposed++
				logf("note  exposed port 0.0.0.0:%d -> %s:%d/%s", p.Host, v.Name, p.Guest, p.Proto)
			}
		}
		if exposed == 0 {
			outf("ok    no exposed ports on running VMs")
		}
		if bad {
			return fail(exitFailed, "security check found problems")
		}
		outf("security check passed")
		return nil
	case "profile":
		return notBuilt("koto security profile", "Only security check is in the v1 reference.")
	case "-h", "--help", "help":
		fmt.Print(usageByCmd["security"])
		return nil
	}
	return fail(exitUsage, "unknown security command %q. usage: koto security check", verb)
}

// ---------------------------------------------------------------------------
// system: df / prune (in koto), start / status / install-service (to add)

func cmdSystem(rest []string) error {
	if len(rest) == 0 {
		fmt.Print(usageByCmd["system"])
		return nil
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "df":
		var lf listFlags
		fs := newFlags()
		addListFlags(fs, &lf)
		args, err := fs.parse(args, "usage: koto system df\n")
		if err != nil {
			return err
		}
		if len(args) > 0 {
			return fail(exitUsage, "system df takes no arguments")
		}
		imgs := listImages()
		var imgSize int64
		for _, i := range imgs {
			imgSize += i.Size
		}
		vms := listVMs()
		vmSize := dirSize(statePath("vms"))
		vols := listVolumes()
		var volSize int64
		for _, v := range vols {
			volSize += volumeUsedBytes(v.Name)
		}
		rows := []map[string]any{
			{"Type": "Images", "Count": len(imgs), "Size": humanSize(imgSize)},
			{"Type": "VMs", "Count": len(vms), "Size": humanSize(vmSize)},
			{"Type": "Volumes", "Count": len(vols), "Size": humanSize(volSize)},
			{"Type": "Total", "Count": len(imgs) + len(vms) + len(vols), "Size": humanSize(imgSize + vmSize + volSize)},
		}
		cols := []column{{"Type", "TYPE"}, {"Count", "COUNT"}, {"Size", "SIZE"}}
		return renderRows(rows, cols, lf, "Type")
	case "prune":
		var force bool
		fs := newFlags()
		fs.Bool("f,force", &force)
		args, err := fs.parse(args, "usage: koto system prune [-f]\n")
		if err != nil {
			return err
		}
		if len(args) > 0 {
			return fail(exitUsage, "system prune takes no arguments")
		}
		var exited []*kotoVM
		for _, v := range listVMs() {
			if v.State == "exited" {
				exited = append(exited, v)
			}
		}
		used := map[string]bool{}
		for _, v := range listVMs() {
			used[v.Image] = true
			if ref, err := parseImageRef(v.Image); err == nil {
				used[ref.Repo+":"+ref.Tag] = true
			}
		}
		var unused []*kotoImage
		var reclaimed int64
		for _, img := range listImages() {
			if !used[img.ref().String()] && !used[img.Name+":"+img.Tag] {
				unused = append(unused, img)
				reclaimed += img.Size
			}
		}
		for _, v := range exited {
			reclaimed += dirSize(vmDir(v.Name))
		}
		reclaimed += dirSize(statePath("tmp"))
		if err := confirm(force, fmt.Sprintf("remove %d exited VMs, %d unused images and build tmp (%s)", len(exited), len(unused), humanSize(reclaimed))); err != nil {
			return err
		}
		for _, v := range exited {
			cleanupVM(v)
			outf("vm %s", v.Name)
		}
		for _, img := range unused {
			_ = os.RemoveAll(img.dir())
			emitEvent("image", img.ref().String(), "prune", "")
			outf("image %s", img.ref().String())
		}
		entries, _ := os.ReadDir(statePath("tmp"))
		for _, e := range entries {
			_ = os.RemoveAll(filepath.Join(statePath("tmp"), e.Name()))
		}
		outf("reclaimed %s", humanSize(reclaimed))
		return nil
	case "start":
		return notBuilt("koto system start", "The global supervisor (restart policy across reboots, probes, self-heal, autoscale, cron). Per-VM restart policies already work via koto run --restart.")
	case "status":
		return notBuilt("koto system status", "")
	case "install-service":
		return notBuilt("koto system install-service", "systemd unit so VMs return after a reboot.")
	case "-h", "--help", "help":
		fmt.Print(usageByCmd["system"])
		return nil
	}
	return fail(exitUsage, "unknown system command %q. usage: koto system <df|prune>", verb)
}

// ---------------------------------------------------------------------------
// info / doctor / version

func firecrackerVersion() string {
	p, err := exec.LookPath("firecracker")
	if err != nil {
		return ""
	}
	out, err := exec.Command(p, "--version").CombinedOutput()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.Split(string(out), "\n")[0])
}

func hostMemTotal() uint64 {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "MemTotal:") {
			f := strings.Fields(line)
			if len(f) >= 2 {
				n, _ := strconv.ParseUint(f[1], 10, 64)
				return n * 1024
			}
		}
	}
	return 0
}

func cmdInfo(rest []string) error {
	var asJSON bool
	fs := newFlags()
	fs.Bool("json", &asJSON)
	args, err := fs.parse(rest, usageByCmd["info"])
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return fail(exitUsage, "info takes no arguments")
	}
	fcVer := firecrackerVersion()
	if fcVer == "" {
		fcVer = "not installed"
	}
	info := map[string]any{
		"KotoVersion":     kotoVersion,
		"HostCPUs":        runtime.NumCPU(),
		"HostMemory":      humanSize(int64(hostMemTotal())),
		"KVM":             fileExists("/dev/kvm"),
		"Firecracker":     fcVer,
		"Kernel":          kernelPath(),
		"KernelPresent":   fileExists(kernelPath()),
		"Home":            home(),
		"Images":          len(listImages()),
		"VMs":             len(listVMs()),
		"Volumes":         len(listVolumes()),
		"Networks":        len(listNetworks()),
		"DefaultNetwork":  defaultSubnet,
		"DefaultRegistry": defaultRegistry(),
	}
	if asJSON {
		b, _ := json.MarshalIndent(info, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	keys := make([]string, 0, len(info))
	for k := range info {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(w, "%s:\t%v\n", k, info[k])
	}
	return w.Flush()
}

func cmdDoctor(rest []string) error {
	args, err := newFlags().parse(rest, usageByCmd["doctor"])
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return fail(exitUsage, "doctor takes no arguments")
	}
	failed := false
	check := func(ok bool, label, detail string) {
		if ok {
			outf("ok    %s%s", label, detail)
		} else {
			logf("FAIL  %s%s", label, detail)
			failed = true
		}
	}
	warn := func(ok bool, label, detail string) {
		if ok {
			outf("ok    %s%s", label, detail)
		} else {
			logf("warn  %s%s", label, detail)
		}
	}
	kvm := false
	if f, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0); err == nil {
		f.Close()
		kvm = true
	}
	check(kvm, "/dev/kvm accessible", "")
	fcVer := firecrackerVersion()
	check(fcVer != "", "firecracker", " "+fcVer)
	check(fileExists(kernelPath()), "kernel", " -> "+kernelPath())
	for _, t := range []string{"ip", "nft", "mkfs.ext4"} {
		_, err := exec.LookPath(t)
		check(err == nil, "tool "+t, "")
	}
	for _, t := range []string{"skopeo", "umoci", "mksquashfs", "unsquashfs"} {
		_, err := exec.LookPath(t)
		warn(err == nil, "tool "+t+" (images)", "")
	}
	_, dockerErr := exec.LookPath("docker")
	_, buildahErr := exec.LookPath("buildah")
	warn(dockerErr == nil || buildahErr == nil, "docker or buildah (build)", "")
	for _, t := range []string{"e2fsck", "resize2fs", "dumpe2fs"} {
		_, err := exec.LookPath(t)
		warn(err == nil, "tool "+t+" (volumes)", "")
	}
	warn(os.Geteuid() == 0, "running as root (needed to start VMs)", "")
	warn(linkExists(defaultBridge), "bridge "+defaultBridge+" (created on first run)", "")
	fwd, _ := os.ReadFile("/proc/sys/net/ipv4/ip_forward")
	warn(strings.TrimSpace(string(fwd)) == "1", "ip_forward enabled", "")
	var st syscall.Statfs_t
	if err := syscall.Statfs(home(), &st); err == nil {
		free := int64(st.Bavail) * st.Bsize
		warn(free > 1<<30, "disk space", " "+humanSize(free)+" free in "+home())
	}
	if failed {
		return fail(exitHost, "host check failed")
	}
	outf("all checks passed")
	return nil
}

func cmdVersion(rest []string) error {
	var asJSON bool
	fs := newFlags()
	fs.Bool("json", &asJSON)
	args, err := fs.parse(rest, usageByCmd["version"])
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return fail(exitUsage, "version takes no arguments")
	}
	fcVer := firecrackerVersion()
	if fcVer == "" {
		fcVer = "not installed"
	}
	kernel := "missing"
	if fileExists(kernelPath()) {
		kernel = filepath.Base(kernelPath())
	}
	v := map[string]string{
		"Koto":        kotoVersion,
		"GuestInit":   kotoVersion + " (this binary as /koto-init)",
		"Firecracker": fcVer,
		"Kernel":      kernel,
	}
	if asJSON {
		b, _ := json.MarshalIndent(v, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	outf("koto %s", v["Koto"])
	outf("guest init %s", v["GuestInit"])
	outf("firecracker %s", v["Firecracker"])
	outf("kernel %s", v["Kernel"])
	return nil
}

// ---------------------------------------------------------------------------
// compose (multi-service file, in koto)

type composeService struct {
	Name            string
	Image           string
	BuildContext    string
	BuildDockerfile string
	Command         []string
	Env             []string
	Ports           []string
	Volumes         []string
	CPUs            int
	Memory          string
	Restart         string
	Labels          map[string]string
	DependsOn       []string
}

func loadComposeFile(path string) ([]composeService, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fail(exitUsage, "cannot read %s: %v", path, err)
	}
	m, err := parseYAML(data)
	if err != nil {
		return nil, err
	}
	services := yMap(m["services"])
	if len(services) == 0 {
		return nil, fail(exitUsage, "%s has no services section", path)
	}
	var out []composeService
	for name, raw := range services {
		sm := yMap(raw)
		s := composeService{Name: name, Image: yStr(sm["image"]), Labels: map[string]string{}}
		switch b := sm["build"].(type) {
		case string:
			s.BuildContext = b
		case map[string]any:
			s.BuildContext = yStr(b["context"])
			s.BuildDockerfile = yStr(b["dockerfile"])
		}
		switch c := sm["command"].(type) {
		case string:
			s.Command = strings.Fields(c)
		case []any:
			s.Command = yStrList(c)
		}
		switch e := sm["environment"].(type) {
		case map[string]any:
			for k, v := range e {
				s.Env = append(s.Env, k+"="+yStr(v))
			}
			sort.Strings(s.Env)
		case []any:
			s.Env = yStrList(e)
		}
		s.Ports = yStrList(sm["ports"])
		s.Volumes = yStrList(sm["volumes"])
		s.CPUs = yInt(sm["cpus"])
		s.Memory = yStr(sm["memory"])
		s.Restart = yStr(sm["restart"])
		for k, v := range yMap(sm["labels"]) {
			s.Labels[k] = yStr(v)
		}
		s.DependsOn = yStrList(sm["depends_on"])
		out = append(out, s)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out, nil
}

func composeOrder(services []composeService) ([]composeService, error) {
	byName := map[string]composeService{}
	for _, s := range services {
		byName[s.Name] = s
	}
	var out []composeService
	visited := map[string]int{} // 0 new, 1 in progress, 2 done
	var visit func(string) error
	visit = func(name string) error {
		s, ok := byName[name]
		if !ok {
			return fail(exitUsage, "depends_on references unknown service %q", name)
		}
		switch visited[name] {
		case 1:
			return fail(exitUsage, "depends_on cycle at service %q", name)
		case 2:
			return nil
		}
		visited[name] = 1
		for _, dep := range s.DependsOn {
			if err := visit(dep); err != nil {
				return err
			}
		}
		visited[name] = 2
		out = append(out, s)
		return nil
	}
	for _, s := range services {
		if err := visit(s.Name); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func cmdCompose(rest []string) error {
	if len(rest) == 0 {
		fmt.Print(usageByCmd["compose"])
		return nil
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "up", "down", "ps", "logs":
	default:
		return fail(exitUsage, "unknown compose command %q. usage: koto compose <up|down|ps|logs>", verb)
	}
	var file, project string
	var lf listFlags
	fs := newFlags()
	fs.Str("f,file", &file)
	fs.Str("p,project-name,project", &project)
	addListFlags(fs, &lf)
	args, err := fs.parse(args, usageByCmd["compose"])
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return fail(exitUsage, "compose %s takes no positional arguments", verb)
	}
	if file == "" {
		for _, cand := range []string{"compose.yaml", "compose.yml", "koto-compose.yml"} {
			if fileExists(cand) {
				file = cand
				break
			}
		}
		if file == "" {
			return fail(exitUsage, "no compose file found (compose.yaml, compose.yml or koto-compose.yml); use -f FILE")
		}
	}
	if project == "" {
		cwd, _ := os.Getwd()
		project = strings.ToLower(filepath.Base(cwd))
		if err := validName("project", project); err != nil {
			return fail(exitUsage, "cannot derive a project name from the directory; use -p PROJECT")
		}
	}
	projectVMs := func() []*kotoVM {
		var out []*kotoVM
		for _, v := range listVMs() {
			if v.Labels["com.koto.project"] == project {
				out = append(out, v)
			}
		}
		return out
	}
	switch verb {
	case "up":
		services, err := loadComposeFile(file)
		if err != nil {
			return err
		}
		ordered, err := composeOrder(services)
		if err != nil {
			return err
		}
		for _, s := range ordered {
			vmName := project + "-" + s.Name
			if s.Image == "" {
				if s.BuildContext == "" {
					return fail(exitUsage, "service %s needs image or build", s.Name)
				}
				s.Image = project + "/" + s.Name + ":latest"
				bargs := []string{"-t", s.Image}
				if s.BuildDockerfile != "" {
					bargs = append(bargs, "-f", filepath.Join(s.BuildContext, s.BuildDockerfile))
				}
				bargs = append(bargs, s.BuildContext)
				if err := cmdBuild(bargs); err != nil {
					return err
				}
			}
			if v, err := loadVM(vmName); err == nil {
				if v.State == "running" || v.State == "paused" {
					outf("%s  already running", vmName)
					continue
				}
				if err := startVM(v, false); err != nil {
					return err
				}
				outf("%s  started", vmName)
				continue
			}
			rargs := []string{"-d", "--name", vmName,
				"--label", "com.koto.project=" + project,
				"--label", "com.koto.service=" + s.Name}
			for k, v := range s.Labels {
				rargs = append(rargs, "--label", k+"="+v)
			}
			for _, p := range s.Ports {
				rargs = append(rargs, "-p", p)
			}
			for _, e := range s.Env {
				rargs = append(rargs, "-e", e)
			}
			for _, vol := range s.Volumes {
				rargs = append(rargs, "-v", vol)
			}
			if s.CPUs > 0 {
				rargs = append(rargs, "--cpus", strconv.Itoa(s.CPUs))
			}
			if s.Memory != "" {
				rargs = append(rargs, "--memory", s.Memory)
			}
			if s.Restart != "" {
				rargs = append(rargs, "--restart", s.Restart)
			}
			rargs = append(rargs, s.Image)
			rargs = append(rargs, s.Command...)
			if err := cmdRun(rargs, true); err != nil {
				return err
			}
		}
		return nil
	case "down":
		for _, v := range projectVMs() {
			if err := stopOne(v, 10); err != nil {
				return err
			}
			v, err := loadVM(v.Name)
			if err != nil {
				continue
			}
			cleanupVM(v)
			outf("%s", v.Name)
		}
		return nil
	case "ps":
		var rows []map[string]any
		for _, v := range projectVMs() {
			rows = append(rows, map[string]any{
				"Name": v.Name, "Service": v.Labels["com.koto.service"], "Image": v.Image,
				"State": v.State, "Ports": v.portsString(), "IP": v.IP,
			})
		}
		cols := []column{{"Name", "NAME"}, {"Service", "SERVICE"}, {"Image", "IMAGE"}, {"State", "STATE"}, {"Ports", "PORTS"}, {"IP", "IP"}}
		return renderRows(rows, cols, lf, "Name")
	case "logs":
		for _, v := range projectVMs() {
			outf("== %s ==", v.Name)
			data, _ := os.ReadFile(vmConsolePath(v.Name))
			for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
				if line != "" {
					printConsoleLine(line, false)
				}
			}
		}
		return nil
	}
	return nil
}
