package apply

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/vm"
)

// Split example: apply --build -f firecracker.yml with the image
// missing builds it from the sibling firecracker-build.yml first.
// Without --build it is a plain error (never auto-build).
// BLOCKED-no-KVM: the VM start itself is stubbed; build is real
// (scratch rootfs, no builder VM needed).
func TestApplySplitExampleBuildsMissingImage(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	build := "name: my-sandbox\ntag: latest\nfrom: scratch\nformat: ext4\ncmd: [\"/bin/sh\"]\nnetworking:\n  firewall:\n    mode: deny\n"
	run := "koto: 1\nname: demo\nservices:\n  app:\n    image: my-sandbox:latest\n    networks: [none]\n    jailer: false\n"
	if err := os.WriteFile(filepath.Join(dir, "firecracker-build.yml"), []byte(build), 0o600); err != nil {
		t.Fatal(err)
	}
	yml := filepath.Join(dir, "firecracker.yml")
	if err := os.WriteFile(yml, []byte(run), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := image.ResolveImage("my-sandbox:latest"); err == nil {
		t.Fatal("image must start missing")
	}
	started := ""
	c := vm.Cmds{StartVM: func(v *vm.KotoVM, foreground bool) error { started = v.Name; return nil }}
	if err := ApplyCmd([]string{"-f", yml}, c); err == nil || !strings.Contains(err.Error(), "never auto-builds") {
		t.Fatalf("apply without --build must plain-error, got %v", err)
	}
	if err := ApplyCmd([]string{"--build", "-f", yml}, c); err != nil {
		t.Fatalf("ApplyCmd --build: %v", err)
	}
	if _, err := image.ResolveImage("my-sandbox:latest"); err != nil {
		t.Fatalf("apply did not build split image: %v", err)
	}
	if started != "demo-app" {
		t.Fatalf("started %q", started)
	}
	// Dry-run plan names the auto-build when missing again is N/A
	// (image now exists); helper-level checks instead:
	if bf := siblingBuildFile(yml); bf == "" || !buildFileDefinesImage(bf, "my-sandbox:latest") {
		t.Fatalf("sibling build detection failed: %q", bf)
	}
	if buildFileDefinesImage(filepath.Join(dir, "firecracker-build.yml"), "other:latest") {
		t.Fatal("build file must not claim other images")
	}
}

func TestReadEnvFilesPrecedenceAndErrors(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.env"), []byte("# c\nA=1\nexport B=\"two\"\nC='three'\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "b.env"), []byte("A=override\n"), 0o600)
	got, err := readEnvFiles(dir, []string{"a.env", "b.env"})
	if err != nil {
		t.Fatal(err)
	}
	if got["A"] != "override" || got["B"] != "two" || got["C"] != "three" {
		t.Fatalf("env_file parse: %v", got)
	}
	if _, err := readEnvFiles(dir, []string{"missing.env"}); err == nil {
		t.Fatal("missing env_file must error, not drop")
	}
	os.WriteFile(filepath.Join(dir, "bad.env"), []byte("NOEQUALS\n"), 0o600)
	if _, err := readEnvFiles(dir, []string{"bad.env"}); err == nil {
		t.Fatal("bad env_file line must error")
	}
}

// env_file + extra networks + egress_deny reach the VM record via apply.
func TestApplyEnvFileExtraNetworksEgressDeny(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	ref, _ := image.ParseImageRef("alpine:3.20")
	img := &image.Image{Name: ref.Repo, Tag: ref.Tag, ID: "x", Digest: "sha256:x", Size: 3,
		Config: image.ImageConfig{Cmd: []string{"sh"}}}
	os.MkdirAll(img.Dir(), 0o755)
	os.WriteFile(filepath.Join(img.Dir(), "rootfs.squashfs"), []byte("abc"), 0o644)
	if err := image.SaveImage(img); err != nil {
		t.Fatal(err)
	}
	// Pre-create network records (no host bridge in this env:
	// BLOCKED-no-KVM/root); apply must reconcile labels onto them.
	for _, n := range []*network.Network{
		{Name: "net-a", Driver: "nat", Subnet: "172.31.0.0/24", Gateway: "172.31.0.1", Bridge: "kbr-net-a"},
		{Name: "net-b", Driver: "nat", Subnet: "172.32.0.0/24", Gateway: "172.32.0.1", Bridge: "kbr-net-b"},
	} {
		if err := network.Save(n); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "app.env"), []byte("FROM_FILE=yes\nSHARED=file\n"), 0o600)
	yml := filepath.Join(dir, "firecracker.yml")
	content := `koto: 1
name: demo
networks:
  net-a: {driver: nat, subnet: 172.31.0.0/24, labels: {team: core}}
  net-b: {driver: nat, subnet: 172.32.0.0/24}
services:
  app:
    image: alpine:3.20
    networks: [net-a, net-b]
    jailer: false
    env_file: [app.env]
    env: {SHARED: service}
`
	os.WriteFile(yml, []byte(content), 0o600)
	c := vm.Cmds{StartVM: func(v *vm.KotoVM, foreground bool) error { return nil }}
	if err := ApplyCmd([]string{"-f", yml}, c); err != nil {
		t.Fatalf("ApplyCmd: %v", err)
	}
	v, err := vm.Load("demo-app")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(v.Env, " ")
	if !strings.Contains(joined, "FROM_FILE=yes") || !strings.Contains(joined, "SHARED=service") {
		t.Fatalf("env_file not applied (service env must win): %v", v.Env)
	}
	n, err := network.Load("net-a")
	if err != nil || n.Labels["team"] != "core" {
		t.Fatalf("network labels dropped: %+v err=%v", n, err)
	}
	if len(v.ExtraInterfaces) != 1 || v.ExtraInterfaces[0].Network != "net-b" {
		t.Fatalf("extra networks dropped: %+v", v.ExtraInterfaces)
	}
}

func TestApplyIPv6CIDRFailsLoud(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	state.EnsureHome()
	dir := t.TempDir()
	yml := filepath.Join(dir, "firecracker.yml")
	os.WriteFile(yml, []byte("koto: 1\nname: demo\nnetworks:\n  n1: {driver: nat, subnet: 172.33.0.0/24, ipv6_cidr: \"fd00::/64\"}\nservices:\n  app: {image: alpine:3.20}\n"), 0o600)
	err := ApplyCmd([]string{"-f", yml}, vm.Cmds{})
	if err == nil || !strings.Contains(err.Error(), "ipv6_cidr") {
		t.Fatalf("ipv6_cidr must fail loud, got %v", err)
	}
}

func TestKernelURLSHA256Arch(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	state.EnsureHome()
	kernelBytes := []byte("fake-vmlinux")
	sum := sha256.Sum256(kernelBytes)
	hexSum := hex.EncodeToString(sum[:])
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(kernelBytes)
	}))
	defer srv.Close()
	dir := t.TempDir()
	yml := filepath.Join(dir, "firecracker.yml")
	content := "koto: 1\nname: demo\nkernels:\n  k1:\n    url: " + srv.URL + "/vmlinux\n    version: \"6.1\"\n    arch: " + runtime.GOARCH + "\n    sha256: " + hexSum + "\nservices:\n  app: {image: alpine:3.20, networks: [none], jailer: false}\n"
	os.WriteFile(yml, []byte(content), 0o600)
	// Image missing + no build file: apply will fail later at run;
	// kernel step must have installed first. Use dry check via
	// pre-seeding image instead:
	ref, _ := image.ParseImageRef("alpine:3.20")
	img := &image.Image{Name: ref.Repo, Tag: ref.Tag, ID: "x", Digest: "sha256:x", Size: 3,
		Config: image.ImageConfig{Cmd: []string{"sh"}}}
	os.MkdirAll(img.Dir(), 0o755)
	os.WriteFile(filepath.Join(img.Dir(), "rootfs.squashfs"), []byte("abc"), 0o644)
	image.SaveImage(img)
	c := vm.Cmds{StartVM: func(v *vm.KotoVM, foreground bool) error { return nil }}
	if err := ApplyCmd([]string{"-f", yml}, c); err != nil {
		t.Fatalf("ApplyCmd kernel url: %v", err)
	}
	// Wrong sha256 must refuse.
	bad := strings.Replace(content, hexSum, strings.Repeat("0", 64), 1)
	bad = strings.Replace(bad, "k1:", "k2:", 1)
	os.WriteFile(yml, []byte(bad), 0o600)
	if err := ApplyCmd([]string{"-f", yml}, c); err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Fatalf("bad sha256 must fail, got %v", err)
	}
	// Wrong arch must refuse.
	if err := checkKernelArch(image.YMLKernel{Name: "k", Arch: "sparc"}); err == nil {
		t.Fatal("invalid arch must error")
	}
	other := "arm64"
	if runtime.GOARCH == "arm64" {
		other = "amd64"
	}
	if err := checkKernelArch(image.YMLKernel{Name: "k", Arch: other}); err == nil {
		t.Fatal("arch mismatch must error")
	}
}

// The shipped split examples must load and pair up.
func TestShippedSplitExamplesLoad(t *testing.T) {
	run := filepath.Join("..", "..", "firecracker.yml")
	y, err := image.LoadKotoYML(run)
	if err != nil {
		t.Fatalf("firecracker.yml: %v", err)
	}
	// Root pair is the full shop example (same as examples/full).
	if len(y.Services) == 0 {
		t.Fatalf("root firecracker.yml: no services")
	}
	bf := siblingBuildFile(run)
	if bf == "" {
		t.Fatalf("sibling firecracker-build.yml missing")
	}
	for _, svc := range y.Services {
		if svc.Image != "" && !buildFileDefinesImage(bf, svc.Image) {
			t.Fatalf("service image %s not defined in sibling build file", svc.Image)
		}
	}
}
