package image

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

func TestFindConfigFileCanonicalFirst(t *testing.T) {
	dir := t.TempDir()
	if got := FindConfigFile(dir); got != "" {
		t.Fatalf("empty dir = %q", got)
	}
	for _, name := range []string{"koto.yml", "firecracker.yml"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("name: x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := FindConfigFile(dir); filepath.Base(got) != "firecracker.yml" {
		t.Fatalf("both present = %q, want firecracker.yml first", got)
	}
	if err := os.Remove(filepath.Join(dir, "firecracker.yml")); err != nil {
		t.Fatal(err)
	}
	if got := FindConfigFile(dir); filepath.Base(got) != "koto.yml" {
		t.Fatalf("legacy only = %q, want koto.yml alias", got)
	}
}

func TestLegacyConfigWarningOnce(t *testing.T) {
	legacyWarnOnce = sync.Once{}
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	WarnLegacyConfigName("firecracker.yml")
	WarnLegacyConfigName("/x/koto.yml")
	WarnLegacyConfigName("/y/koto.yaml")
	_ = w.Close()
	os.Stderr = old
	out, _ := io.ReadAll(r)
	if n := strings.Count(string(out), "deprecated"); n != 1 {
		t.Fatalf("warning count = %d, want exactly 1: %q", n, out)
	}
	if !strings.Contains(string(out), "split it into firecracker-build.yml") {
		t.Fatalf("warning text: %q", out)
	}
}

func TestJailerFullSection(t *testing.T) {
	y, err := LoadKotoYML(writeYML(t, "firecracker.yml", `koto: 1
name: demo
services:
  app:
    image: app:latest
    jailer:
      enabled: true
      id: app-vm
      exec_file: /usr/local/bin/firecracker
      uid: auto
      gid: 10001
      cgroup_version: 2
      cgroups: ["memory.max=536870912", "pids.max=512"]
      parent_cgroup: koto
      chroot_base_dir: /srv/jailer
      netns: /var/run/netns/app
      resource_limits: {nofile: 4096, fsize: 2G}
      daemonize: false
      new_pid_ns: true
      extra_args: ["--cgroup", "cpu.weight=200"]
`))
	if err != nil {
		t.Fatal(err)
	}
	j := y.Services[0].Jailer
	if j == nil || j.ID != "app-vm" || j.ExecFile != "/usr/local/bin/firecracker" ||
		!j.UIDAuto || j.GID != 10001 || j.Cgroups["memory.max"] != "536870912" ||
		j.Cgroups["pids.max"] != "512" || j.ParentCgroup != "koto" ||
		j.ChrootDir != "/srv/jailer" || j.NetNS != "/var/run/netns/app" ||
		j.NoFile != 4096 || j.FSizeBytes != 2<<30 || len(j.ExtraArgs) != 2 {
		t.Fatalf("jailer parsed wrong: %+v", j)
	}
	// Shorthand + firecracker.jailer map form.
	y, err = LoadKotoYML(writeYML(t, "firecracker.yml", "jailer: false\n"))
	if err != nil || y.DefaultRun.Jailer == nil || y.DefaultRun.Jailer.Enabled {
		t.Fatalf("shorthand false: %+v err=%v", y, err)
	}
	for name, body := range map[string]string{
		"uid zero":        "jailer: {uid: 0}\n",
		"gid zero":        "jailer: {gid: 0}\n",
		"relative exec":   "jailer: {exec_file: bin/firecracker}\n",
		"relative chroot": "jailer: {chroot_base_dir: srv/jailer}\n",
		"extra uid":       "jailer: {extra_args: [\"--uid=0\"]}\n",
		"extra dashdash":  "jailer: {extra_args: [\"--\", \"--api-sock\", \"/x\"]}\n",
	} {
		if _, err := LoadKotoYML(writeYML(t, "firecracker.yml", body)); err == nil {
			t.Errorf("%s: accepted, want validation error", name)
		}
	}
}

func TestFirecrackerProcessFlags(t *testing.T) {
	y, err := LoadKotoYML(writeYML(t, "firecracker.yml", `koto: 1
services:
  app:
    image: app:latest
    firecracker:
      api_sock: /run/app/api.sock
      config_file: /etc/app/fc.json
      seccomp_filter: /etc/app/filter.json
      enable_pci: true
      log_path: /var/log/app.log
      metrics_path: /var/log/app.metrics
      level: Debug
      show_level: true
      show_log_origin: true
      boot_timer: true
      http_api_max_payload_size: 1M
      mmds_size_limit: 512K
`))
	if err != nil {
		t.Fatal(err)
	}
	pr := y.Services[0].Firecracker.Process
	if pr == nil || pr.APISock != "/run/app/api.sock" || pr.ConfigFile != "/etc/app/fc.json" ||
		pr.SeccompFilter != "/etc/app/filter.json" || pr.EnablePCI == nil || !*pr.EnablePCI ||
		pr.Level != "Debug" || pr.ShowLevel == nil || !*pr.ShowLevel ||
		pr.ShowLogOrigin == nil || !*pr.ShowLogOrigin || pr.BootTimer == nil || !*pr.BootTimer ||
		pr.HTTPAPIMaxPayloadSize != 1<<20 || pr.MMDSSizeLimit != 512<<10 {
		t.Fatalf("process flags parsed wrong: %+v", pr)
	}
	if _, err := LoadKotoYML(writeYML(t, "firecracker.yml",
		"firecracker: {level: Debug}\n")); err == nil ||
		!strings.Contains(err.Error(), "log_path") {
		t.Fatalf("level without log_path err = %v", err)
	}
}

func TestSwaggerFieldNames(t *testing.T) {
	y, err := LoadKotoYML(writeYML(t, "firecracker.yml", `koto: 1
services:
  app:
    image: app:latest
    cpus: 2
    drives:
      - drive_id: data
        path_on_host: /srv/data.img
        is_root_device: false
        is_read_only: true
        num_queues: 2
    pmem:
      - id: pmem0
        path_on_host: /srv/pmem.img
        read_only: true
        root_device: false
    devices:
      passthrough:
        - id: gpu0
          sbdf: "0000:01:00.0"
    firecracker:
      machine_config: {vcpu_count: 2, mem_size_mib: 512, huge_pages: Transparent}
      enclave: {cpu_ids: [0, 1], debug_mode: true, hotplug_mode: false}
      serial: {serial_out_path: /tmp/serial.log, rate_limiter: {size: 1048576, refill_time: 1000, one_time_burst: 4096}}
`))
	if err != nil {
		t.Fatal(err)
	}
	s := y.Services[0]
	if s.Drives[0].ID != "data" || !s.Drives[0].ReadOnly || s.Drives[0].Path != "/srv/data.img" {
		t.Fatalf("drive swagger names: %+v", s.Drives[0])
	}
	if s.Passthrough[0].PCIAddress != "0000:01:00.0" {
		t.Fatalf("passthrough sbdf: %+v", s.Passthrough[0])
	}
	if s.Firecracker.Enclave.Enabled == nil || !*s.Firecracker.Enclave.Enabled ||
		s.Firecracker.Enclave.Config["debug_mode"] != true {
		t.Fatalf("enclave swagger fields: %+v", s.Firecracker.Enclave)
	}
	rl := s.Firecracker.Serial.RateLimiter
	if rl == nil || rl.Bandwidth == nil || rl.Bandwidth.Size != 1048576 || rl.Bandwidth.OneTimeBurst != 4096 {
		t.Fatalf("serial token bucket: %+v", rl)
	}
	// Passthrough warning is loud.
	found := false
	for _, w := range y.Warnings {
		if strings.Contains(w, "passthrough") {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing passthrough warning: %v", y.Warnings)
	}
}

func TestValidationsCPUsQueuesMemBackend(t *testing.T) {
	for name, body := range map[string]string{
		"cpus 65":        "cpus: 65\n",
		"vcpu 65":        "firecracker: {machine_config: {vcpu_count: 65}}\n",
		"num_queues>cpu": "koto: 1\nservices:\n  app:\n    image: a:latest\n    cpus: 2\n    drives:\n      - drive_id: d\n        path_on_host: /x\n        num_queues: 4\n",

		"huge 1G": "firecracker: {machine_config: {huge_pages: 1G}}\n",
	} {
		if _, err := LoadKotoYML(writeYML(t, "firecracker.yml", body)); err == nil {
			t.Errorf("%s: accepted, want error", name)
		}
	}
	y, err := LoadKotoYML(writeYML(t, "firecracker.yml",
		"firecracker:\n  machine_config:\n    huge_pages: Transparent\n    mem_backend: {backend_type: SharedMemfd, backend_path: /dev/shm/vm}\n"))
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
	if _, err := LoadKotoYML("../../firecracker-build.yml"); err != nil {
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
	if len(y.Services) == 0 {
		t.Fatalf("root firecracker.yml: no services")
	}
}

func TestTwoFileSplitStrict(t *testing.T) {
	// Build file rejects run keys; run file rejects build keys;
	// legacy koto.yml may mix.
	if _, err := LoadKotoYML(writeYML(t, "firecracker-build.yml",
		"name: x\nfrom: alpine:3.20\ncpus: 2\n")); err == nil ||
		!strings.Contains(err.Error(), "move it to firecracker.yml") {
		t.Fatalf("build file with cpus err = %v", err)
	}
	// Carry-over: old mixed koto.yml content under firecracker.yml
	// name still loads (build section included).
	if _, err := LoadKotoYML(writeYML(t, "firecracker.yml",
		"name: x\nimage: x:latest\nfrom: alpine:3.20\n")); err != nil {
		t.Fatalf("run file carry-over build keys: %v", err)
	}
	if _, err := LoadKotoYML(writeYML(t, "koto.yml",
		"name: x\nfrom: alpine:3.20\ncpus: 2\n")); err != nil {
		t.Fatalf("legacy mixed koto.yml must still parse: %v", err)
	}
	// Build discovery: firecracker-build.yml first, koto.yml legacy;
	// run discovery never picks the build file.
	dir := t.TempDir()
	for _, name := range []string{"koto.yml", "firecracker-build.yml", "firecracker.yml"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("name: x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := FindBuildConfigFile(dir); filepath.Base(got) != "firecracker-build.yml" {
		t.Fatalf("build discovery = %q", got)
	}
	if got := FindConfigFile(dir); filepath.Base(got) != "firecracker.yml" {
		t.Fatalf("run discovery = %q", got)
	}
	// Build aliases: raw steps, exposed, stopsignal.
	y, err := LoadKotoYML(writeYML(t, "firecracker-build.yml",
		"name: x\nfrom: alpine:3.20\nraw: [\"RUN echo hi\"]\nexposed: [\"8080/tcp\"]\nstopsignal: SIGTERM\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(y.Images) != 1 || len(y.Images[0].Steps) != 1 ||
		len(y.Images[0].Exposed) != 1 || y.Images[0].StopSignal != "SIGTERM" {
		t.Fatalf("build aliases: %+v", y.Images)
	}
}

// Old-style koto.yml content, moved as-is to firecracker.yml:
// every old field still parses; nothing lost in the rename.
func TestOldKotoYMLContentUnderFirecrackerName(t *testing.T) {
	old := "name: legacy\ntag: v1\nfrom: alpine:3.20\nformat: squashfs\n" +
		"packages: [curl]\ncopy:\n  - src: ./app\n    dst: /app\n    mode: \"0755\"\n" +
		"run: [\"echo hi\"]\nenv: {A: \"1\"}\nlabels: {team: core}\nworkdir: /w\n" +
		"user: \"1000:1000\"\ncmd: [\"/app\"]\ncpus: 2\nmemory: 512M\n" +
		"networking:\n  firewall:\n    mode: deny\n"
	y, err := LoadKotoYML(writeYML(t, "firecracker.yml", old))
	if err != nil {
		t.Fatal(err)
	}
	if len(y.Images) != 1 || y.Images[0].From != "alpine:3.20" ||
		y.Images[0].Copy[0].Mode != "0755" || y.DefaultRun.CPUs != 2 {
		t.Fatalf("carry-over lost fields: %+v", y.Images)
	}
	if _, err := LoadKotoYML(writeYML(t, "koto.yml", old)); err != nil {
		t.Fatalf("legacy alias: %v", err)
	}
}

func TestBuildArgsHealthcheckVolumes(t *testing.T) {
	y, err := LoadKotoYML(writeYML(t, "firecracker-build.yml",
		"name: x\nargs: {TAG: \"3.20\", APP: myapp}\nfrom: alpine:${TAG}\n"+
			"copy:\n  - src: ./$APP\n    dst: /usr/local/bin/$APP\n    mode: \"0755\"\n    chown: \"1000:1000\"\n"+
			"run: [\"echo $APP $HOME\"]\nenv: {APP_NAME: \"${APP}\"}\n"+
			"volumes: [/data]\nhealthcheck:\n  test: [\"CMD\", \"curl\", \"-f\", \"http://localhost/\"]\n  interval: 30s\n  retries: \"3\"\n"+
			"exposed: [\"8080/tcp\"]\nstopsignal: SIGTERM\n"))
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
		"RUN echo myapp $HOME", "ENV APP_NAME=myapp", "VOLUME /data",
		"HEALTHCHECK --interval=30s --retries=3 CMD CMD curl -f http://localhost/",
		"EXPOSE 8080/tcp", "STOPSIGNAL SIGTERM"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing step %q in:\n%s", want, joined)
		}
	}
	if issues := ValidateKotoYML(y); len(issues) > 0 {
		t.Errorf("validation: %v", issues)
	}
}
