package compose

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/vm"
)

func writeCompose(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "compose.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadComposeFidelity(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "app.env"), []byte("# comment\nFROM_FILE=1\nSHARED=file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TAG", "1.25")
	t.Setenv("HOST_ONLY", "hostval")
	body := `
name: shop
services:
  web:
    image: nginx:${TAG}
    container_name: shop-web
    hostname: webhost
    working_dir: /srv
    user: "1000"
    entrypoint: ["/bin/sh", "-c"]
    command: nginx -g "daemon off;"
    env_file: app.env
    environment:
      SHARED: compose
      PLAIN: value
      HOST_ONLY:
    ports:
      - "8080:80"
      - target: 443
        published: 8443
        protocol: udp
    volumes:
      - data:/data:ro
      - ./site:/srv/site
      - type: tmpfs
        target: /run/cache
    tmpfs:
      - /tmp:size=64m
    dns: [1.1.1.1, 8.8.8.8]
    labels:
      tier: frontend
    cpus: 1.5
    mem_limit: 512m
    restart: unless-stopped
    stop_signal: SIGQUIT
    stop_grace_period: 45s
    healthcheck:
      test: ["CMD", "curl", "-f", "http://localhost/"]
    depends_on:
      db:
        condition: service_healthy
    networks: [backend]
  db:
    image: postgres:16
    restart: "on-failure:3"
    deploy:
      resources:
        limits:
          cpus: "0.5"
          memory: 1g
volumes:
  data:
networks:
  backend:
`
	p := filepath.Join(dir, "compose.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cf, err := loadComposeFile(p)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cf.Name != "shop" || len(cf.Services) != 2 {
		t.Fatalf("cf: %+v", cf)
	}
	ordered, err := order(cf.Services)
	if err != nil || ordered[0].Name != "db" || ordered[1].Name != "web" {
		t.Fatalf("order: %v %v", ordered, err)
	}
	web := cf.Services[1]
	if web.Image != "nginx:1.25" || web.ContainerName != "shop-web" || web.Hostname != "webhost" ||
		web.WorkingDir != "/srv" || web.User != "1000" {
		t.Fatalf("web identity: %+v", web)
	}
	if strings.Join(web.Command, "|") != "nginx|-g|daemon off;" {
		t.Fatalf("command quoting: %v", web.Command)
	}
	if strings.Join(web.Entrypoint, "|") != "/bin/sh|-c" {
		t.Fatalf("entrypoint: %v", web.Entrypoint)
	}
	env := strings.Join(web.Env, " ")
	for _, want := range []string{"FROM_FILE=1", "SHARED=compose", "PLAIN=value", "HOST_ONLY=hostval"} {
		if !strings.Contains(env, want) {
			t.Fatalf("env %q missing %s", env, want)
		}
	}
	if strings.Join(web.Ports, ",") != "8080:80,8443:443/udp" {
		t.Fatalf("ports: %v", web.Ports)
	}
	if len(web.Volumes) != 2 || web.Volumes[0] != "data:/data:ro" ||
		web.Volumes[1] != filepath.Join(dir, "site")+":/srv/site" {
		t.Fatalf("volumes: %v", web.Volumes)
	}
	if len(web.NamedVolumes) != 1 || web.NamedVolumes[0] != "data" {
		t.Fatalf("named volumes: %v", web.NamedVolumes)
	}
	if strings.Join(web.Tmpfs, ",") != "/run/cache,/tmp:size=64m" {
		t.Fatalf("tmpfs: %v", web.Tmpfs)
	}
	if web.CPUs != 2 || web.Memory != "512m" || web.Restart != "always" ||
		web.StopSignal != "SIGQUIT" || web.StopTimeout != 45 || web.Network != "backend" {
		t.Fatalf("web resources: %+v", web)
	}
	if web.Healthcheck != "curl -f http://localhost/" {
		t.Fatalf("healthcheck: %q", web.Healthcheck)
	}
	if web.DependsCond["db"] != "service_healthy" {
		t.Fatalf("depends_on: %v", web.DependsCond)
	}
	db := cf.Services[0]
	if db.CPUs != 1 || db.Memory != "1g" || db.Restart != "on-failure" {
		t.Fatalf("db deploy/restart: %+v", db)
	}
	// runArgs carries every field into `koto run`.
	args := strings.Join(runArgs("shop", web), " ")
	for _, want := range []string{
		"--name shop-web", "--label com.koto.project=shop", "--label tier=frontend",
		"-p 8080:80", "-v data:/data:ro", "--tmpfs /tmp:size=64m", "--dns 1.1.1.1",
		"--cpus 2", "--memory 512m", "--restart always", "--hostname webhost",
		"-w /srv", "-u 1000", "--entrypoint /bin/sh -c", "--network backend",
		"--stop-signal SIGQUIT", "--stop-timeout 45", "nginx:1.25 nginx -g daemon off;",
	} {
		if !strings.Contains(args, want) {
			t.Fatalf("runArgs %q missing %q", args, want)
		}
	}
}

func TestLoadComposeRejectsUnsupportedAndInvalid(t *testing.T) {
	cases := map[string]string{
		"unknown service key":      "services:\n  a:\n    image: x\n    privileged: true\n",
		"unknown top key":          "bogus: 1\nservices:\n  a:\n    image: x\n",
		"build dockerfile":         "services:\n  a:\n    build:\n      context: .\n      dockerfile: Dockerfile.alt\n",
		"undeclared network":       "services:\n  a:\n    image: x\n    networks: [nope]\nnetworks:\n  other:\n",
		"bad restart":              "services:\n  a:\n    image: x\n    restart: sometimes\n",
		"bad condition":            "services:\n  a:\n    image: x\n    depends_on:\n      b:\n        condition: service_magic\n  b:\n    image: y\n",
		"port no published":        "services:\n  a:\n    image: x\n    ports:\n      - target: 80\n",
		"port guest only":          "services:\n  a:\n    image: x\n    ports: [\"80\"]\n",
		"volume relative dst":      "services:\n  a:\n    image: x\n    volumes: [\"data:relative\"]\n",
		"replicas zero":            "services:\n  a:\n    image: x\n    deploy:\n      replicas: 0\n",
		"healthcheck bad interval": "services:\n  a:\n    image: x\n    healthcheck:\n      test: \"true\"\n      interval: 0s\n",
		"healthcheck bad retries":  "services:\n  a:\n    image: x\n    healthcheck:\n      test: \"true\"\n      retries: 0\n",
		"network ipv4":             "services:\n  a:\n    image: x\n    networks:\n      n1:\n        ipv4_address: 10.0.0.5\n",
		"network dup":              "services:\n  a:\n    image: x\n    networks: [n1, n1]\n",
		"alias invalid":            "services:\n  a:\n    image: x\n    networks:\n      n1:\n        aliases: [\"bad_alias!\"]\n",
		"required var":             "services:\n  a:\n    image: \"x:${DEFINITELY_UNSET_VAR:?need it}\"\n",
		"no services":              "name: empty\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := loadComposeFile(writeCompose(t, body)); err == nil {
				t.Fatalf("expected error for %s", name)
			}
		})
	}
	// x-* extensions are allowed, as in Docker Compose.
	p := writeCompose(t, "x-meta: {a: b}\nservices:\n  a:\n    image: x\n    x-note: hi\n")
	if _, err := loadComposeFile(p); err != nil {
		t.Fatalf("x- keys must be allowed: %v", err)
	}
}

func TestInterpolation(t *testing.T) {
	t.Setenv("SET_VAR", "val")
	t.Setenv("EMPTY_VAR", "")
	for in, want := range map[string]string{
		"$SET_VAR":               "val",
		"${SET_VAR}":             "val",
		"${UNSET_VAR:-fallback}": "fallback",
		"${EMPTY_VAR:-fallback}": "fallback",
		"${EMPTY_VAR-fallback}":  "",
		"${UNSET_VAR-fallback}":  "fallback",
		"$$SET_VAR":              "$SET_VAR",
		"pre-${SET_VAR}-post":    "pre-val-post",
		"no vars":                "no vars",
		"${SET_VAR:?required}":   "val",
	} {
		got, err := interpolateString(in)
		if err != nil || got != want {
			t.Fatalf("interpolate %q = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := interpolateString("${UNSET_VAR:?need it}"); err == nil {
		t.Fatal("required var must error")
	}
}

func TestOrderCycleAndUnknown(t *testing.T) {
	cycle := []service{
		{Name: "a", DependsOn: []string{"b"}},
		{Name: "b", DependsOn: []string{"a"}},
	}
	if _, err := order(cycle); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("cycle: %v", err)
	}
	if _, err := order([]service{{Name: "a", DependsOn: []string{"ghost"}}}); err == nil {
		t.Fatal("unknown dependency must error")
	}
}

func TestGroupConfigAndServiceSelection(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	p := writeCompose(t, "name: proj\nservices:\n  web:\n    image: nginx\n  db:\n    image: postgres\n")
	if err := Group([]string{"config", "-f", p}, vm.Cmds{}); err != nil {
		t.Fatalf("config: %v", err)
	}
	if err := Group([]string{"ps", "-f", p, "web"}, vm.Cmds{}); err != nil {
		t.Fatalf("ps web: %v", err)
	}
	if err := Group([]string{"ps", "-f", p, "nope"}, vm.Cmds{}); err == nil {
		t.Fatal("ps with unknown service must error")
	}
	if err := Group([]string{"down", "-f", p, "web"}, vm.Cmds{}); err == nil {
		t.Fatal("down takes no service arguments")
	}
	// -p alone (no compose file in cwd) still lists project VMs.
	if err := Group([]string{"ps", "-p", "proj"}, vm.Cmds{}); err != nil {
		t.Fatalf("ps -p: %v", err)
	}
}

// Regression (user report): Docker form `koto compose -f FILE ps`
// must not say unknown compose command "-f".
func TestComposeDockerFormFileBeforeVerb(t *testing.T) {
	p := writeCompose(t, "services:\n  web:\n    image: alpine:3.20\n")
	if err := Group([]string{"-f", p, "config"}, vm.Cmds{}); err != nil {
		t.Fatalf("compose -f file config: %v", err)
	}
	if err := Group([]string{"-f", p, "ps"}, vm.Cmds{}); err != nil {
		t.Fatalf("compose -f file ps: %v", err)
	}
}

func TestComposeReplicasExpand(t *testing.T) {
	p := writeCompose(t, "services:\n  agent:\n    image: x\n    deploy:\n      replicas: 3\n")
	cf, err := loadComposeFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if cf.Services[0].Replicas != 3 {
		t.Fatalf("replicas = %d", cf.Services[0].Replicas)
	}
	expanded, err := expandReplicas("pool", cf.Services)
	if err != nil {
		t.Fatal(err)
	}
	if len(expanded) != 3 || expanded[0].ContainerName != "pool-agent-001" || expanded[2].ContainerName != "pool-agent-003" {
		t.Fatalf("expanded = %+v", expanded)
	}
	args := strings.Join(runArgs("pool", expanded[1]), " ")
	if !strings.Contains(args, "koto.replica.index=2") || !strings.Contains(args, "--name pool-agent-002") {
		t.Fatalf("runArgs = %q", args)
	}
	// Published ports + replicas is an error, not a silent clash.
	if _, err := expandReplicas("pool", []service{{Name: "a", Replicas: 2, Ports: []string{"8080:80"}}}); err == nil {
		t.Fatal("ports+replicas accepted")
	}
}
