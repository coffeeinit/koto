package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/vm"
)

func e2eGzipTar(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for name, body := range files {
		hdr := &tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("tar header: %v", err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatalf("tar write: %v", err)
		}
	}
	_ = tw.Close()
	_ = gw.Close()
	return buf.Bytes()
}

func e2eDigest(b []byte) string {
	s := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(s[:])
}

func installFakeSquashfsTools(t *testing.T, binDir string) {
	t.Helper()
	mkScript := "#!/bin/sh\nset -e\ntar -cf \"$2\" -C \"$1\" .\n"
	unScript := "#!/bin/sh\nset -e\nmkdir -p \"$2\"\ntar -xf \"$4\" -C \"$2\"\n"
	if err := os.WriteFile(filepath.Join(binDir, "mksquashfs"), []byte(mkScript), 0o755); err != nil {
		t.Fatalf("write mksquashfs stub: %v", err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "unsquashfs"), []byte(unScript), 0o755); err != nil {
		t.Fatalf("write unsquashfs stub: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// requireHostNet skips host-network tests where CAP_NET_ADMIN is absent
// (containers, hosted CI). Set KOTO_E2E_HOST=1 on a KVM host to force them.
func requireHostNet(t *testing.T) {
	t.Helper()
	if os.Getenv("KOTO_E2E_HOST") == "1" {
		return
	}
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Skipf("host-network test skipped: %v", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "CapEff:") {
			var capEff uint64
			if _, err := fmt.Sscanf(strings.TrimSpace(line[7:]), "%x", &capEff); err == nil {
				const capNetAdmin = 12
				if capEff&(1<<capNetAdmin) == 0 {
					t.Skip("host-network test skipped: no CAP_NET_ADMIN (set KOTO_E2E_HOST=1 on a KVM host to run)")
				}
			}
		}
	}
}

func TestEndToEndWorkflow(t *testing.T) {
	requireHostNet(t)
	home := filepath.Join(t.TempDir(), "koto-home")
	work := t.TempDir()
	binDir := t.TempDir()
	t.Setenv("KOTO_HOME", home)
	t.Setenv("KOTO_INSECURE_REGISTRY", "1")
	installFakeSquashfsTools(t, binDir)

	// Run file/dir checks inside temp workdir
	origWD, _ := os.Getwd()
	if err := os.Chdir(work); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	// 1. Mock OCI v2 registry serving alpine:3.20
	layerTar := e2eGzipTar(t, map[string]string{
		"bin/sh":    "#!/bin/sh\necho ok\n",
		"sbin/tini": "#!/bin/sh\nexec \"$@\"\n",
	})
	layerDigest := e2eDigest(layerTar)
	cfgBytes, _ := json.Marshal(map[string]any{
		"architecture": "amd64",
		"os":           "linux",
		"config":       map[string]any{"Cmd": []string{"/bin/sh"}, "WorkingDir": "/"},
	})
	cfgDigest := e2eDigest(cfgBytes)
	manifestBytes, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.manifest.v1+json",
		"config":        map[string]any{"digest": cfgDigest, "size": len(cfgBytes)},
		"layers":        []map[string]any{{"digest": layerDigest, "size": len(layerTar)}},
	})

	regSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/":
			w.WriteHeader(http.StatusOK)
		case "/v2/_catalog":
			_, _ = w.Write([]byte(`{"repositories":["library/alpine","sandboxes/py-sandbox"]}`))
		case "/v2/library/alpine/manifests/3.20":
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			_, _ = w.Write(manifestBytes)
		case "/v2/library/alpine/blobs/" + cfgDigest:
			_, _ = w.Write(cfgBytes)
		case "/v2/library/alpine/blobs/" + layerDigest:
			_, _ = w.Write(layerTar)
		default:
			http.NotFound(w, r)
		}
	}))
	defer regSrv.Close()
	regHost := strings.TrimPrefix(regSrv.URL, "http://")

	// 2. Version, Init, Registry Add/LS/Inspect/Search
	if err := dispatch([]string{"version"}); err != nil {
		t.Fatalf("koto version: %v", err)
	}
	if err := dispatch([]string{"registry", "add", "local", regSrv.URL}); err != nil {
		t.Fatalf("koto registry add: %v", err)
	}
	if err := dispatch([]string{"registry", "ls"}); err != nil {
		t.Fatalf("koto registry ls: %v", err)
	}
	if err := dispatch([]string{"registry", "search", "py-sandbox"}); err != nil {
		t.Fatalf("koto registry search: %v", err)
	}

	// 3. Pure-Go OCI Pull (--native)
	if err := dispatch([]string{"pull", "--native", regHost + "/library/alpine:3.20"}); err != nil {
		t.Fatalf("koto pull --native: %v", err)
	}
	// Tag under short name alpine:3.20 so YAML FROM alpine:3.20 resolves cleanly offline
	if err := dispatch([]string{"tag", regHost + "/library/alpine:3.20", "alpine:3.20"}); err != nil {
		t.Fatalf("koto tag: %v", err)
	}

	// 4. Separate YAML-only Image Builder (koto build -f koto.yml)
	if err := os.MkdirAll(filepath.Join(work, "minimal-rootfs"), 0o755); err != nil {
		t.Fatalf("mkdir minimal-rootfs: %v", err)
	}
	if err := os.WriteFile(filepath.Join(work, "minimal-rootfs", "start.sh"), []byte("#!/bin/sh\necho hi\n"), 0o755); err != nil {
		t.Fatalf("write start.sh: %v", err)
	}
	vmlinuxStub := filepath.Join(work, "vmlinux-6.1")
	if err := os.WriteFile(vmlinuxStub, []byte("\x7fELFstub-kernel"), 0o644); err != nil {
		t.Fatalf("write vmlinux stub: %v", err)
	}
	kotoYML := `koto: 1
name: e2e-sandbox

kernels:
  fc-6.1:
    path: ` + vmlinuxStub + `
    version: "6.1"
    default: true

images:
  agent-sandbox-base:
    from: alpine:3.20
    kernel: fc-6.1
    rootfs_format: squashfs
    copy:
      - src: minimal-rootfs/start.sh
        dst: /start.sh
    symlinks:
      /init: /sbin/tini
    labels:
      template.name: base
      template.tools: sh,busybox
  auto-built-worker:
    from: agent-sandbox-base:latest
    kernel: fc-6.1
    rootfs_format: squashfs
    labels:
      template.name: autoworker

services:
  worker:
    image: agent-sandbox-base:latest
    kernel: fc-6.1
    vm:
      cpus: 2
      memory: 512M
      cpu_template: C3
      pcie_hotplug_ports: 4
`
	if err := os.WriteFile(filepath.Join(work, "koto.yml"), []byte(kotoYML), 0o600); err != nil {
		t.Fatalf("write koto.yml: %v", err)
	}

	if err := dispatch([]string{"diff", "-f", "koto.yml"}); err != nil {
		t.Fatalf("koto diff: %v", err)
	}
	if err := dispatch([]string{"apply", "-f", "koto.yml", "--dry-run"}); err != nil {
		t.Fatalf("koto apply --dry-run: %v", err)
	}
	if err := dispatch([]string{"build", "-f", "koto.yml", "-t", "agent-sandbox-base:latest", "."}); err != nil {
		t.Fatalf("koto build -f koto.yml: %v", err)
	}
	builtImg, err := image.ResolveImage("agent-sandbox-base:latest")
	if err != nil {
		t.Fatalf("ResolveImage after YAML build: %v", err)
	}
	if builtImg.Kernel != vmlinuxStub || builtImg.Config.Labels["template.name"] != "base" || len(builtImg.Layers) == 0 {
		t.Fatalf("unexpected built YAML image metadata: %+v", builtImg)
	}

	// 4b. Verify koto create / run checks image availability -> else auto-builds from koto.yml
	if err := dispatch([]string{"create", "--name", "auto-build-vm", "-f", "koto.yml", "auto-built-worker:latest"}); err != nil {
		t.Fatalf("koto create auto-build from koto.yml: %v", err)
	}
	if _, err := image.ResolveImage("auto-built-worker:latest"); err != nil {
		t.Fatalf("expected auto-built-worker:latest in local store after create: %v", err)
	}

	// 4c. Verify koto create / run auto-pulls from OCI registry when missing locally & not in koto.yml
	if err := dispatch([]string{"create", "--name", "auto-pull-vm", regHost + "/library/alpine:3.20"}); err != nil {
		t.Fatalf("koto create auto-pull: %v", err)
	}

	// 5. Mock Firecracker v1.19.0 Unix socket (api.sock) + koto vm config commands
	if err := dispatch([]string{"create", "--name", "e2e-vm", "--cpus", "2", "--memory", "512M", "--cpu-template", "C3", "--pcie-hotplug-ports", "2", "agent-sandbox-base:latest"}); err != nil {
		t.Fatalf("koto create: %v", err)
	}

	vmDir := filepath.Join(home, "vms", "e2e-vm")
	sockPath := filepath.Join(vmDir, "api.sock")
	var mu sync.Mutex
	var fcCalls []string
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen api.sock: %v", err)
	}
	defer ln.Close()
	fcSrv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			fcCalls = append(fcCalls, r.Method+" "+r.URL.Path)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/" && r.Method == http.MethodGet {
				_, _ = w.Write([]byte(`{"id":"e2e-vm","state":"Running","vmm_version":"1.19.0","app_name":"Firecracker"}`))
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}),
	}
	go func() { _ = fcSrv.Serve(ln) }()
	defer fcSrv.Close()

	if err := dispatch([]string{"vm", "vsock", "set", "e2e-vm", "--cid", "3", "--uds-path", "/tmp/v.sock", "--dmb-size", "8"}); err != nil {
		t.Fatalf("dispatch vsock set failed: %v", err)
	}

	// Mark VM running so commands hit api.sock
	vrec, err := vm.Load("e2e-vm")
	if err != nil {
		t.Fatalf("vm.Load: %v", err)
	}
	vrec.State = "running"
	vrec.Balloon = &vm.BalloonConfig{TargetMiB: 128}
	if err := vm.Save(vrec); err != nil {
		t.Fatalf("vm.Save: %v", err)
	}

	for _, cmd := range [][]string{
		{"vm", "instance-info", "e2e-vm"},
		{"vm", "machine-config", "set", "e2e-vm", "--vcpus", "4"},
		{"vm", "pmem", "add", "e2e-vm", "--id", "pmem0", "--path", "/tmp/cache.img", "--ro"},
		{"vm", "device-passthrough", "add", "e2e-vm", "--id", "pt0", "--host-device", "/dev/vfio/0", "--sbdf", "0000:03:00.0"},
		{"vm", "enclave", "set", "e2e-vm", "--enabled"},
		{"vm", "balloon", "set", "e2e-vm", "--target", "256"},
		{"vm", "vsock", "show", "e2e-vm"},
		{"get", "vm", "e2e-vm"},
		{"get", "images"},
		{"registry", "rm", "local"},
	} {
		if err := dispatch(cmd); err != nil {
			t.Fatalf("dispatch %v failed: %v", cmd, err)
		}
	}

	// 6. Test Network Isolation Policies, Security Profiles, Jailer Config, CPU Templates & CLI Parameter Parity
	if err := dispatch([]string{
		"network", "create", "--subnet", "172.29.0.0/24", "--driver", "isolated",
		"--outbound", "restricted", "--outbound-allow", "1.1.1.1/32:443/tcp",
		"--inbound", "deny", "--inbound-allow", "10.0.0.0/8:8080", "e2e-isolated",
	}); err != nil {
		t.Fatalf("network create isolated: %v", err)
	}
	if err := dispatch([]string{
		"create", "--name", "hardened-cli-vm",
		"--cpus", "2", "--memory", "512M", "--cpu-template", "T2",
		"--network", "e2e-isolated",
		"--egress", "restricted", "--egress-allow", "9.9.9.9/32:443",
		"--tmpfs", "/cache:size=32M,mode=0755",
		"--jailer", "--jailer-uid", "1200", "--jailer-gid", "1200", "--cgroup-mem", "512M",
		"--seccomp", "basic",
		"agent-sandbox-base:latest",
	}); err != nil {
		t.Fatalf("create hardened CLI VM: %v", err)
	}
	hvm, err := vm.Load("hardened-cli-vm")
	if err != nil {
		t.Fatalf("vm.Load hardened-cli-vm: %v", err)
	}
	if hvm.Jailer == nil || !hvm.Jailer.Enabled || hvm.Jailer.UID != 1200 || hvm.SeccompMode != "basic" || len(hvm.Tmpfs) != 1 || hvm.Tmpfs[0].Mode != "0755" {
		t.Fatalf("unexpected hardened VM record: %+v", hvm)
	}
	cpuCfgOut := filepath.Join(work, "cpu-config.json")
	for _, cmd := range [][]string{
		{"jailer", "status"},
		{"jailer", "config", "show", "hardened-cli-vm"},
		{"jailer", "limits", "hardened-cli-vm", "--nofile", "4096"},
		{"jailer", "inspect", "hardened-cli-vm"},
		{"security", "profile", "list"},
		{"security", "profile", "show", "advanced"},
		{"security", "check"},
		{"cpu-template", "list"},
		{"cpu-template", "show", "C3"},
		{"cpu-template", "init", "-o", cpuCfgOut},
		{"cpu-template", "validate", cpuCfgOut},
		{"firecracker", "seccomp", "inspect", "hardened-cli-vm"},
	} {
		if err := dispatch(cmd); err != nil {
			t.Fatalf("dispatch %v failed: %v", cmd, err)
		}
	}

	// Ensure Firecracker Unix socket actually received API calls
	mu.Lock()
	defer mu.Unlock()
	if len(fcCalls) < 5 {
		t.Fatalf("expected >=5 Firecracker api.sock calls, got %v", fcCalls)
	}
}
