package image

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeYML(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestJailerFullSection(t *testing.T) {
	for _, body := range []string{"jailer: false\n", "jailer: {uid: 0}\n", "security: {seccomp: advanced}\n"} {
		if _, err := LoadKotoYML(writeYML(t, "firecracker.yml", body)); err == nil {
			t.Errorf("%q accepted, want unknown key", body)
		}
	}
}

func TestFirecrackerProcessFlags(t *testing.T) {
	if _, err := LoadKotoYML(writeYML(t, "firecracker.yml", "firecracker: {level: Debug}\n")); err == nil {
		t.Fatal("firecracker block accepted, want official top keys only")
	}
}

func TestSwaggerFieldNames(t *testing.T) {
	y, err := LoadKotoYML(writeYML(t, "firecracker.yml", `build: {name: app, from: scratch, format: squashfs}
machine-config: {vcpu_count: 2, mem_size_mib: 512}
boot-source: {kernel_image_path: /var/koto/vmlinux, boot_args: "console=ttyS0 root=/dev/vda ro"}
drives:
  - drive_id: data
    path_on_host: /srv/data.img
    is_root_device: false
    is_read_only: true
    num_queues: 2
device-passthrough:
  - id: gpu0
    sbdf: "0000:01:00.0"
networking: {firewall: {mode: deny}}
`))
	if err != nil {
		t.Fatal(err)
	}
	s := y.DefaultRun
	if s.Drives[0].ID != "data" || !s.Drives[0].ReadOnly || s.Passthrough[0].PCIAddress != "0000:01:00.0" {
		t.Fatalf("swagger names: %+v %+v", s.Drives, s.Passthrough)
	}
	if s.Kernel != "/var/koto/vmlinux" || s.CPUs != 2 {
		t.Fatalf("official boot/machine: %+v", s)
	}
	// pmem/enclave swagger names fold in compatible shapes
	// (both conflict with device-passthrough above).
	py, err := LoadKotoYML(writeYML(t, "firecracker.yml", `build: {name: app, from: scratch}
machine-config: {vcpu_count: 2, mem_size_mib: 512, huge_pages: Transparent}
pmem:
  - id: pmem0
    path_on_host: /srv/pmem.img
    read_only: true
    root_device: false
`))
	if err != nil || len(py.DefaultRun.Pmem) != 1 || py.DefaultRun.Pmem[0].ID != "pmem0" {
		t.Fatalf("pmem swagger names: %+v err=%v", py, err)
	}
	ey, err := LoadKotoYML(writeYML(t, "firecracker.yml", `build: {name: app, from: scratch}
machine-config: {vcpu_count: 2, mem_size_mib: 512}
enclave: {cpu_ids: [0, 1], debug_mode: true, hotplug_mode: false}
`))
	if err != nil || ey.DefaultRun.Firecracker == nil || ey.DefaultRun.Firecracker.Enclave == nil {
		t.Fatalf("enclave swagger names: %+v err=%v", ey, err)
	}
}

func TestValidationsCPUsQueuesMemBackend(t *testing.T) {
	for name, body := range map[string]string{
		"cpus 65":        "machine-config: {vcpu_count: 65}\n",
		"vcpu 65":        "machine-config: {vcpu_count: 65, mem_size_mib: 512}\n",
		"num_queues>cpu": "machine-config: {vcpu_count: 2, mem_size_mib: 512}\ndrives:\n  - drive_id: d\n    path_on_host: /x\n    num_queues: 4\n",

		"huge 1G": "machine-config: {vcpu_count: 1, mem_size_mib: 512, huge_pages: 1G}\n",
	} {
		if _, err := LoadKotoYML(writeYML(t, "firecracker.yml", body)); err == nil {
			t.Errorf("%s: accepted, want error", name)
		}
	}
	y, err := LoadKotoYML(writeYML(t, "firecracker.yml",
		"machine-config:\n  vcpu_count: 1\n  mem_size_mib: 512\n  huge_pages: Transparent\n  mem_backend: {backend_type: SharedMemfd, backend_path: /dev/shm/vm}\n"))
	if err != nil {
		t.Fatalf("Transparent/SharedMemfd must parse: %v", err)
	}
	found := false
	for _, w := range y.Warnings {
		if strings.Contains(w, "SharedMemfd") {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing SharedMemfd warning: %v", y.Warnings)
	}
}

func TestRootFirecrackerYMLParses(t *testing.T) {
	if _, err := LoadKotoYML("../../firecracker.yml"); err != nil {
		t.Fatalf("root build file: %v", err)
	}
	y, err := LoadKotoYML("../../firecracker.yml")
	if err != nil {
		t.Fatal(err)
	}
	// Root pair is the full shop example: deny by default.
	if y.DefaultRun.NetworkingMode != "deny" {
		t.Fatalf("root networking mode = %q, want deny", y.DefaultRun.NetworkingMode)
	}
	if len(y.Images) != 1 || y.DefaultRun.Kernel != "/var/koto/vmlinux" {
		t.Fatalf("root firecracker.yml: %+v %+v", y.Images, y.DefaultRun)
	}
}

func TestOldKotoYMLContentUnderFirecrackerName(t *testing.T) {
	old := "name: legacy\nfrom: alpine:3.20\nenv: {A: \"1\"}\nuser: \"1000:1000\"\ncpus: 2\nmemory: 512M\n"
	if _, err := LoadKotoYML(writeYML(t, "firecracker.yml", old)); err == nil {
		t.Fatal("legacy extra keys accepted")
	}
}

func TestBuildArgsHealthcheckVolumes(t *testing.T) {
	y, err := LoadKotoYML(writeYML(t, "firecracker.yml",
		"build:\n  name: x\n  args: {TAG: \"3.20\", APP: myapp}\n  from: alpine:${TAG}\n"+
			"  copy:\n    - src: ./$APP\n      dst: /usr/local/bin/$APP\n      mode: \"0755\"\n      chown: \"1000:1000\"\n"+
			"  run: [\"echo $APP $HOME\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	steps := StepsFromYMLImage(y.Images[0])
	var raws []string
	for _, st := range steps {
		raws = append(raws, st.Raw)
	}
	joined := strings.Join(raws, "\n")
	for _, want := range []string{"FROM alpine:3.20", "COPY --chmod=0755 --chown=1000:1000 ./myapp /usr/local/bin/myapp",
		"RUN echo myapp $HOME"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing step %q in:\n%s", want, joined)
		}
	}
	if issues := ValidateKotoYML(y); len(issues) > 0 {
		t.Errorf("validation: %v", issues)
	}
}

func TestExampleFirecrackerYMLParses(t *testing.T) {
	paths, err := filepath.Glob("../../examples/*/firecracker.yml")
	if err != nil || len(paths) == 0 {
		t.Fatalf("examples glob %v %v", paths, err)
	}
	for _, path := range paths {
		y, err := LoadKotoYML(path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		if y.DefaultRun.Kernel != "/var/koto/vmlinux" {
			t.Errorf("%s kernel %q", path, y.DefaultRun.Kernel)
		}
	}
}
