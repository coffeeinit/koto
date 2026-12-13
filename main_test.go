package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseSize(t *testing.T) {
	cases := map[string]int64{
		"1g": 1 << 30, "1GiB": 1 << 30, "512m": 512 << 20, "256MiB": 256 << 20,
		"1024": 1024, "1.5g": 1610612736, "64M": 64 << 20, "256": 256,
	}
	for in, want := range cases {
		got, err := parseSize(in)
		if err != nil || got != want {
			t.Errorf("parseSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "abc", "-1g", "1x"} {
		if _, err := parseSize(bad); err == nil {
			t.Errorf("parseSize(%q) should fail", bad)
		}
	}
}

func TestNetworkRateLimiterPayload(t *testing.T) {
	payload, err := networkRateLimiterPayload("eth0", "2m", "1024", false)
	if err != nil {
		t.Fatal(err)
	}
	if payload["iface_id"] != "eth0" {
		t.Fatalf("iface_id = %v, want eth0", payload["iface_id"])
	}
	rx := payload["rx_rate_limiter"].(map[string]any)["bandwidth"].(map[string]any)
	tx := payload["tx_rate_limiter"].(map[string]any)["bandwidth"].(map[string]any)
	if rx["size"] != int64(2<<20) || rx["refill_time"] != 1000 {
		t.Fatalf("unexpected RX bandwidth bucket: %+v", rx)
	}
	if tx["size"] != int64(1024) || tx["refill_time"] != 1000 {
		t.Fatalf("unexpected TX bandwidth bucket: %+v", tx)
	}

	removed, err := networkRateLimiterPayload("eth0", "", "", true)
	if err != nil {
		t.Fatal(err)
	}
	for _, direction := range []string{"rx", "tx"} {
		limiter := removed[direction+"_rate_limiter"].(map[string]any)
		for _, bucketName := range []string{"bandwidth", "ops"} {
			bucket := limiter[bucketName].(map[string]any)
			if bucket["size"] != 0 || bucket["refill_time"] != 0 {
				t.Fatalf("unexpected removal bucket %s/%s: %+v", direction, bucketName, bucket)
			}
		}
	}

	if _, err := networkRateLimiterPayload("eth0", "0", "", false); err == nil {
		t.Fatal("zero bandwidth should be rejected")
	}
	if _, err := networkRateLimiterPayload("eth0", "", "", false); err == nil {
		t.Fatal("missing bandwidth should be rejected")
	}
}

func TestParseMemory(t *testing.T) {
	if m, err := parseMemory("256"); err != nil || m != 256 {
		t.Errorf("plain number must mean MiB: %d %v", m, err)
	}
	if m, err := parseMemory("1g"); err != nil || m != 1024 {
		t.Errorf("1g = %d %v", m, err)
	}
	if _, err := parseMemory("1m"); err == nil {
		t.Error("1m should be rejected as too small")
	}
}

func TestParseImageRef(t *testing.T) {
	r, err := parseImageRef("web/nginx:v1.0.0")
	if err != nil || r.Repo != "web/nginx" || r.Tag != "v1.0.0" || r.Registry != "" {
		t.Errorf("got %+v %v", r, err)
	}
	r, _ = parseImageRef("web/nginx")
	if r.Tag != "latest" {
		t.Errorf("default tag: %+v", r)
	}
	r, _ = parseImageRef("reg.example.com:5000/web/nginx:v2")
	if r.Registry != "reg.example.com:5000" || r.Repo != "web/nginx" || r.Tag != "v2" {
		t.Errorf("registry ref: %+v", r)
	}
	if _, err := parseImageRef("UPPER/name"); err == nil {
		t.Error("uppercase repo must be rejected")
	}
}

func TestValidName(t *testing.T) {
	for _, ok := range []string{"web", "web-01", "web.content_2"} {
		if err := validName("vm", ok); err != nil {
			t.Errorf("%q should be valid: %v", ok, err)
		}
	}
	for _, bad := range []string{"Web", "-web", "", "a b"} {
		if err := validName("vm", bad); err == nil {
			t.Errorf("%q should be invalid", bad)
		}
	}
}

func TestVMVsockPathFor(t *testing.T) {
	vm := &kotoVM{Name: "web"}
	if got, want := vmVsockPathFor(vm), vmVsockPath("web"); got != want {
		t.Fatalf("default vsock path = %q, want %q", got, want)
	}
	vm.VsockPath = "/run/koto/web-vsock.sock"
	if got := vmVsockPathFor(vm); got != vm.VsockPath {
		t.Fatalf("custom vsock path = %q, want %q", got, vm.VsockPath)
	}
}

func TestPortCommands(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	vm := &kotoVM{
		Name: "web",
		Ports: []portMap{
			{Host: 8080, Guest: 80, Proto: "tcp"},
			{Host: 8080, Guest: 80, Proto: "udp"},
		},
	}
	if err := saveVM(vm); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := findPort("8080"); err == nil {
		t.Fatal("port ID without protocol should be ambiguous")
	}
	if _, port, _, err := findPort("8080/tcp"); err != nil || port.Guest != 80 {
		t.Fatalf("find TCP port = %+v, %v", port, err)
	}
	if err := cmdPortGroup([]string{"update", "8080/tcp", "8081:81/tcp"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdPortGroup([]string{"rm", "8080/udp"}); err != nil {
		t.Fatal(err)
	}
	updated, err := loadVM("web")
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Ports) != 1 || updated.Ports[0].Host != 8081 || updated.Ports[0].Guest != 81 || updated.Ports[0].Proto != "tcp" {
		t.Fatalf("ports after update/rm = %+v", updated.Ports)
	}
}

func TestNetworkSubnetConfig(t *testing.T) {
	subnet, gateway, err := networkSubnetConfig("10.50.0.0/24")
	if err != nil || subnet != "10.50.0.0/24" || gateway != "10.50.0.1" {
		t.Fatalf("networkSubnetConfig = %q, %q, %v", subnet, gateway, err)
	}
	for _, invalid := range []string{"not-a-cidr", "10.0.0.0/31", "2001:db8::/64"} {
		if _, _, err := networkSubnetConfig(invalid); err == nil {
			t.Errorf("networkSubnetConfig(%q) should fail", invalid)
		}
	}
}

func TestNetworkSubnetsOverlap(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"10.50.0.0/16", "10.50.2.0/24", true},
		{"10.50.0.0/24", "10.51.0.0/24", false},
	}
	for _, tt := range tests {
		got, err := networkSubnetsOverlap(tt.a, tt.b)
		if err != nil || got != tt.want {
			t.Errorf("networkSubnetsOverlap(%q, %q) = %t, %v; want %t", tt.a, tt.b, got, err, tt.want)
		}
	}
}

func TestParseNetworkFirewallRule(t *testing.T) {
	rule, err := parseNetworkFirewallRule("allow tcp 443", "10.44.0.0/16")
	if err != nil || rule.Action != "allow" || rule.Protocol != "tcp" || rule.Port != 443 || rule.Source != "" {
		t.Fatalf("default-source rule = %+v, %v", rule, err)
	}
	rule, err = parseNetworkFirewallRule("deny udp 53 from 10.44.2.5/32", "10.44.0.0/16")
	if err != nil || rule.Source != "10.44.2.5/32" {
		t.Fatalf("source-specific rule = %+v, %v", rule, err)
	}
	for _, invalid := range []string{
		"permit tcp 443",
		"allow icmp 443",
		"allow tcp 0",
		"allow udp 53 from 10.45.0.0/16",
		"allow tcp 443 from 10.44.0.0/15",
	} {
		if _, err := parseNetworkFirewallRule(invalid, "10.44.0.0/16"); err == nil {
			t.Errorf("parseNetworkFirewallRule(%q) should fail", invalid)
		}
	}
}

func TestNetworkPolicyCommands(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	if err := cmdNetworkPolicy([]string{"create", "web-egress"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdNetworkPolicy([]string{"rule", "add", "web-egress", "allow tcp 443"}); err != nil {
		t.Fatal(err)
	}
	policy, err := loadNetworkPolicy("web-egress")
	if err != nil {
		t.Fatal(err)
	}
	if policy.Default != "deny" || len(policy.Rules) != 1 || policy.Rules[0].Port != 443 {
		t.Fatalf("created policy = %+v", policy)
	}
	if err := cmdNetworkPolicy([]string{"update", "web-egress", "--default", "allow"}); err != nil {
		t.Fatal(err)
	}
	policy, err = loadNetworkPolicy("web-egress")
	if err != nil || policy.Default != "allow" {
		t.Fatalf("updated policy = %+v, %v", policy, err)
	}
	if err := cmdNetworkPolicy([]string{"rule", "rm", "web-egress", policy.Rules[0].ID}); err != nil {
		t.Fatal(err)
	}
	policy, err = loadNetworkPolicy("web-egress")
	if err != nil || len(policy.Rules) != 0 {
		t.Fatalf("policy after rule removal = %+v, %v", policy, err)
	}
	if err := cmdNetworkPolicy([]string{"rm", "web-egress"}); err != nil {
		t.Fatal(err)
	}
}

func TestRestartableVMNames(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	for _, vm := range []*kotoVM{
		{Name: "always", State: "exited", Restart: "always"},
		{Name: "on-failure", State: "exited", Restart: "on-failure"},
		{Name: "manual-stop", State: "exited", Restart: "always", StopRequested: true},
		{Name: "disabled", State: "exited", Restart: "no"},
		{Name: "running", State: "running", Restart: "always", PID: os.Getpid()},
	} {
		if err := saveVM(vm); err != nil {
			t.Fatal(err)
		}
	}
	got := restartableVMNames()
	if len(got) != 2 || got[0] != "always" || got[1] != "on-failure" {
		t.Fatalf("restartableVMNames() = %v", got)
	}
}

func TestImportSnapshotArchive(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	vm := &kotoVM{Name: "web", State: "exited", Image: "web:v1", CPUs: 2, MemoryMiB: 512}
	if err := saveVM(vm); err != nil {
		t.Fatal(err)
	}
	meta, err := json.Marshal(snapshotMeta{VM: "web", Label: "before-release", Image: "web:v1", CPUs: 2, MemoryMiB: 512})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "snapshot.tar")
	out, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(out)
	for name, data := range map[string][]byte{
		"snapshot.json": meta,
		"vmstate":       []byte("vm-state"),
		"mem":           []byte("memory"),
	} {
		if err := tarAddBytes(tw, name, data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	if err := importSnapshotArchive(file); err != nil {
		t.Fatal(err)
	}
	imported := vmSnapDir("web", "before-release")
	for _, name := range []string{"snapshot.json", "vmstate", "mem"} {
		if !fileExists(filepath.Join(imported, name)) {
			t.Errorf("imported snapshot is missing %s", name)
		}
	}
}

func TestComposeConfigAlias(t *testing.T) {
	file := filepath.Join(t.TempDir(), "compose.yml")
	content := []byte("services:\n  web:\n    image: nginx:latest\n")
	if err := os.WriteFile(file, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cmdCompose([]string{"config", "-f", file}); err != nil {
		t.Fatal(err)
	}
}

const sampleYML = `version: 1
name: web/nginx
tag: v1.0.0

source:
  image: nginx:1.27-alpine

filter:
  remove:
    - /usr/share/man
    - /usr/share/doc

volumes:
  - name: web-content
    mount: /usr/share/nginx/html
    size: 1GiB
    seed: image
  - name: web-logs
    mount: /var/log/nginx
    size: 256MiB

runtime:
  user: '101:101'
  command: [nginx, -g, 'daemon off;']
  stop_signal: SIGQUIT
  environment:
    TZ: UTC

vm:
  cpus: 2
  memory: 256MiB
  restart: on-failure

network:
  name: default
  ports:
    - 8080:80/tcp

probes:
  readiness: 'tcp::80'
  liveness: 'http://:80/'

replicas:
  count: 2
  min: 2
  max: 8
  self_heal: true
  autoscale:
    cpu: 70
    memory: 80
    cooldown: 60s
  rollout:
    strategy: rolling
    max_unavailable: 1

service:
  port: 80
  balance: round-robin
  route: web.example.com
`

func TestYAMLSample(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "koto.yml")
	os.WriteFile(p, []byte(sampleYML), 0o600)
	y, err := loadKotoYML(p)
	if err != nil {
		t.Fatal(err)
	}
	if y.Name != "web/nginx" || y.Tag != "v1.0.0" || y.Version != 1 {
		t.Errorf("top: %+v", y)
	}
	if y.SourceImage != "nginx:1.27-alpine" {
		t.Errorf("source: %q", y.SourceImage)
	}
	if len(y.FilterRemove) != 2 || y.FilterRemove[0] != "/usr/share/man" {
		t.Errorf("filter: %v", y.FilterRemove)
	}
	if len(y.Volumes) != 2 || y.Volumes[0].Name != "web-content" || y.Volumes[0].Mount != "/usr/share/nginx/html" || y.Volumes[0].Size != "1GiB" || y.Volumes[0].Seed != "image" {
		t.Errorf("volumes: %+v", y.Volumes)
	}
	if y.Volumes[1].Name != "web-logs" || y.Volumes[1].Size != "256MiB" {
		t.Errorf("volumes[1]: %+v", y.Volumes[1])
	}
	if y.User != "101:101" || y.StopSignal != "SIGQUIT" {
		t.Errorf("runtime: %+v", y)
	}
	if len(y.Command) != 3 || y.Command[0] != "nginx" || y.Command[2] != "daemon off;" {
		t.Errorf("command: %v", y.Command)
	}
	if y.Environment["TZ"] != "UTC" {
		t.Errorf("env: %v", y.Environment)
	}
	if y.CPUs != 2 || y.Memory != "256MiB" || y.Restart != "on-failure" {
		t.Errorf("vm: %+v", y)
	}
	if y.NetworkName != "default" || len(y.Ports) != 1 || y.Ports[0] != "8080:80/tcp" {
		t.Errorf("network: %+v", y)
	}
	if len(y.Unused) != 3 { // probes, replicas, service (secrets absent)
		t.Errorf("unused sections: %v", y.Unused)
	}
}

func TestFlags(t *testing.T) {
	var d bool
	var name string
	var cpus int
	var env []string
	fs := newFlags()
	fs.Bool("d,detach", &d)
	fs.Str("name", &name)
	fs.Int("cpus", &cpus)
	fs.Slice("e,env", &env)
	fs.Plan("liveness", "not built")
	fs.StopAtPositional() // run/exec style: guest command keeps its own flags
	rest, err := fs.parse([]string{"-d", "--name", "web", "--cpus=2", "-e", "A=1", "-e", "B=2", "img", "cmd", "--flag"}, "usage")
	if err != nil {
		t.Fatal(err)
	}
	if !d || name != "web" || cpus != 2 || len(env) != 2 {
		t.Errorf("flags: d=%v name=%q cpus=%d env=%v", d, name, cpus, env)
	}
	if len(rest) != 3 || rest[0] != "img" || rest[2] != "--flag" {
		t.Errorf("rest: %v", rest)
	}
	if _, err := fs.parse([]string{"--liveness", "x"}, "u"); err == nil {
		t.Error("planned flag must exit 2")
	} else if ee, ok := err.(exitError); !ok || ee.code != exitUsage {
		t.Errorf("planned flag error: %v", err)
	}
	if _, err := fs.parse([]string{"--bogus"}, "u"); err == nil {
		t.Error("unknown flag must fail")
	}
	if _, err := fs.parse([]string{"-h"}, "u"); err == nil {
		t.Error("-h must return helpError")
	} else if _, ok := err.(helpError); !ok {
		t.Errorf("-h error type: %T", err)
	}
	// combined short bools
	var a, b bool
	fs2 := newFlags()
	fs2.Bool("a", &a)
	fs2.Bool("b", &b)
	if _, err := fs2.parse([]string{"-ab"}, "u"); err != nil || !a || !b {
		t.Errorf("-ab: %v %v %v", a, b, err)
	}
	// combined planned shorts (-it)
	fs3 := newFlags()
	fs3.Plan("i,t", "interactive not built")
	if _, err := fs3.parse([]string{"-it"}, "u"); err == nil {
		t.Error("-it must exit 2")
	}
	// -- ends flags
	rest, err = fs.parse([]string{"--", "-d", "x"}, "u")
	if err != nil || len(rest) != 2 || rest[0] != "-d" {
		t.Errorf("--: %v %v", rest, err)
	}
}

func TestFlagsInterspersed(t *testing.T) {
	// noun-verb style: koto volume resize NAME --size 2g
	var size string
	fs := newFlags()
	fs.Str("size", &size)
	rest, err := fs.parse([]string{"web-content", "--size", "2g"}, "u")
	if err != nil || size != "2g" || len(rest) != 1 || rest[0] != "web-content" {
		t.Errorf("interspersed: size=%q rest=%v err=%v", size, rest, err)
	}
	// koto profile create small --cpus 1 --memory 128
	var cpus int
	var memory string
	fs2 := newFlags()
	fs2.Int("cpus", &cpus)
	fs2.Str("memory", &memory)
	rest, err = fs2.parse([]string{"small", "--cpus", "1", "--memory", "128"}, "u")
	if err != nil || cpus != 1 || memory != "128" || len(rest) != 1 || rest[0] != "small" {
		t.Errorf("profile create: %v %v %v %v", cpus, memory, rest, err)
	}
}

func TestNextFreeIP(t *testing.T) {
	os.Setenv("KOTO_HOME", t.TempDir())
	defer os.Unsetenv("KOTO_HOME")
	ensureHome()
	n := &kotoNetwork{Name: "default", Subnet: "10.44.0.0/16", Gateway: "10.44.0.1"}
	saveNetwork(n)
	ip, err := nextFreeIP(n)
	if err != nil || ip != "10.44.0.2" {
		t.Fatalf("first ip: %s %v", ip, err)
	}
	saveVM(&kotoVM{Name: "a", State: "exited", Network: "default", IP: "10.44.0.2", CreatedAt: nowStamp()})
	ip, _ = nextFreeIP(n)
	if ip != "10.44.0.3" {
		t.Errorf("second ip: %s", ip)
	}
	// /30: only .2 usable, .3 is broadcast
	n2 := &kotoNetwork{Name: "tiny", Subnet: "10.50.0.0/30", Gateway: "10.50.0.1"}
	saveNetwork(n2)
	ip, err = nextFreeIP(n2)
	if err != nil || ip != "10.50.0.2" {
		t.Fatalf("/30 ip: %s %v", ip, err)
	}
	saveVM(&kotoVM{Name: "b", State: "exited", Network: "tiny", IP: "10.50.0.2", CreatedAt: nowStamp()})
	if _, err := nextFreeIP(n2); err == nil {
		t.Error("/30 must be exhausted (broadcast skipped)")
	}
}

func TestParsePortMountTmpfs(t *testing.T) {
	p, err := parsePort("8080:80/tcp")
	if err != nil || p.Host != 8080 || p.Guest != 80 || p.Proto != "tcp" {
		t.Errorf("port: %+v %v", p, err)
	}
	p, _ = parsePort("5353:53/udp")
	if p.Proto != "udp" {
		t.Errorf("udp: %+v", p)
	}
	if _, err := parsePort("8080"); err == nil {
		t.Error("port without guest must fail")
	}
	if _, err := parsePort("8080:80/sctp"); err == nil {
		t.Error("bad proto must fail")
	}
	os.Setenv("KOTO_HOME", t.TempDir())
	defer os.Unsetenv("KOTO_HOME")
	ensureHome()
	saveVolume(&kotoVolume{Name: "data", Size: 1 << 30, Created: nowStamp()})
	os.Create(volumePath("data"))
	m, err := parseMount("data:/srv:ro")
	if err != nil || m.Volume != "data" || m.Dest != "/srv" || !m.RO {
		t.Errorf("mount: %+v %v", m, err)
	}
	if _, err := parseMount("missing:/srv"); err == nil {
		t.Error("unknown volume must fail")
	}
	dir := t.TempDir()
	m, err = parseMount(dir + ":/host")
	if err != nil || m.HostPath != dir {
		t.Errorf("host mount: %+v %v", m, err)
	}
	tm, err := parseTmpfs("/tmp:x")
	if err == nil {
		_ = tm
	}
	tm, err = parseTmpfs("/scratch:size=64m")
	if err != nil || tm.Path != "/scratch" || tm.SizeBytes != 64<<20 {
		t.Errorf("tmpfs: %+v %v", tm, err)
	}
}

func TestMergeCommandEnv(t *testing.T) {
	img := &kotoImage{Config: imageConfig{Entrypoint: []string{"/entry"}, Cmd: []string{"default"}}}
	if got := mergeCommand(img, nil); len(got) != 2 || got[1] != "default" {
		t.Errorf("merge default: %v", got)
	}
	if got := mergeCommand(img, []string{"override"}); got[1] != "override" {
		t.Errorf("merge override: %v", got)
	}
	env := mergeEnv([]string{"A=1", "B=2"}, []string{"B=3", "C=4"})
	if len(env) != 3 || env[1] != "B=3" {
		t.Errorf("env merge: %v", env)
	}
}

func TestFiltersAndTemplate(t *testing.T) {
	rows := []map[string]any{
		{"Name": "web", "State": "running", "Labels": map[string]string{"env": "prod"}},
		{"Name": "db", "State": "exited", "Labels": map[string]string{"env": "dev"}},
	}
	got, err := applyFilters(rows, []string{"state=running"})
	if err != nil || len(got) != 1 || got[0]["Name"] != "web" {
		t.Errorf("filter: %v %v", got, err)
	}
	got, _ = applyFilters(rows, []string{"label=env=dev"})
	if len(got) != 1 || got[0]["Name"] != "db" {
		t.Errorf("label filter: %v", got)
	}
	if _, err := applyFilters(rows, []string{"badfilter"}); err == nil {
		t.Error("bad filter must fail")
	}
}

func TestTarRoundTrip(t *testing.T) {
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "a.txt"), []byte("hello"), 0o644)
	os.MkdirAll(filepath.Join(src, "sub"), 0o755)
	os.WriteFile(filepath.Join(src, "sub", "b.txt"), []byte("world"), 0o600)
	var buf bytes.Buffer
	if err := tarDir(&buf, src); err != nil {
		t.Fatal(err)
	}
	dst := t.TempDir()
	if err := extractTar(bytes.NewReader(buf.Bytes()), dst); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dst, "sub", "b.txt"))
	if string(b) != "world" {
		t.Errorf("roundtrip: %q", b)
	}
	// single file to a named destination
	buf2, err := tarSource(filepath.Join(src, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "renamed.txt")
	if err := extractTarTo(buf2.Bytes(), out); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(out)
	if string(b) != "hello" {
		t.Errorf("single-file cp: %q", b)
	}
}

func TestConsoleExitCode(t *testing.T) {
	p := filepath.Join(t.TempDir(), "console.log")
	os.WriteFile(p, []byte("2026-12-12T00:00:00Z koto-init: started nginx pid=260\n2026-12-12T00:00:01Z koto-init: workload exited code=3\n"), 0o600)
	if c := consoleExitCode(p); c != 3 {
		t.Errorf("exit code: %d", c)
	}
	os.WriteFile(p, []byte("nothing useful\n"), 0o600)
	if c := consoleExitCode(p); c != 137 {
		t.Errorf("default exit code: %d", c)
	}
}

func TestBootArgs(t *testing.T) {
	os.Setenv("KOTO_HOME", t.TempDir())
	defer os.Unsetenv("KOTO_HOME")
	ensureHome()
	saveNetwork(&kotoNetwork{Name: "default", Subnet: "10.44.0.0/16", Gateway: "10.44.0.1"})
	v := &kotoVM{Name: "web", Hostname: "web", Network: "default", IP: "10.44.0.2"}
	args := bootArgs(v)
	for _, want := range []string{"root=/dev/vda", "rootfstype=squashfs", "init=/koto-init", "ip=10.44.0.2::10.44.0.1:255.255.0.0:web:eth0:off"} {
		if !strings.Contains(args, want) {
			t.Errorf("boot args missing %q: %s", want, args)
		}
	}
	v.Network = "none"
	if strings.Contains(bootArgs(v), "ip=") {
		t.Error("network none must not set ip=")
	}
}

func TestSplitCPSide(t *testing.T) {
	n, p, g := splitCPSide("web:/usr/share/nginx/html/")
	if !g || n != "web" || p != "/usr/share/nginx/html/" {
		t.Errorf("guest side: %q %q %v", n, p, g)
	}
	_, _, g = splitCPSide("./index.html")
	if g {
		t.Error("host side misdetected")
	}
}

func TestVMRootfsSet(t *testing.T) {
	oldHome := os.Getenv("KOTO_HOME")
	if err := os.Setenv("KOTO_HOME", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if oldHome == "" {
			_ = os.Unsetenv("KOTO_HOME")
		} else {
			_ = os.Setenv("KOTO_HOME", oldHome)
		}
	})
	if err := ensureHome(); err != nil {
		t.Fatal(err)
	}
	if err := saveImage(&kotoImage{Name: "alpine", Tag: "latest", ID: "alpine-id"}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(vmDir("web"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := saveVM(&kotoVM{Name: "web", State: "created", Image: "old:latest"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdVMRootfs([]string{"set", "web", "alpine:latest"}); err != nil {
		t.Fatal(err)
	}
	got, err := loadVM("web")
	if err != nil {
		t.Fatal(err)
	}
	if got.Image != "alpine:latest" {
		t.Fatalf("image = %q; want alpine:latest", got.Image)
	}
}

func TestBackupVolumeFile(t *testing.T) {
	src := filepath.Join(t.TempDir(), "volume.ext4")
	data := bytes.Repeat([]byte("volume-data"), 1024)
	if err := os.WriteFile(src, data, 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "volume.ext4.gz")
	if err := backupVolumeFile(src, dst); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	got, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatal("backup contents differ from source volume")
	}
}
