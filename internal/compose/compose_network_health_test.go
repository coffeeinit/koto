package compose

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
)

func TestMultiNetworkAliasesAndHealthcheckTiming(t *testing.T) {
	p := writeCompose(t, `
services:
  web:
    image: nginx
    networks:
      frontend:
        aliases: [www, web-alias]
      backend:
        aliases: [api]
      default:
    healthcheck:
      test: ["CMD", "curl", "-f", "http://localhost/"]
      interval: 5s
      timeout: 2s
      retries: 4
      start_period: 10s
networks:
  frontend:
  backend:
`)
	cf, err := loadComposeFile(p)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	web := cf.Services[0]
	if len(web.Networks) != 3 {
		t.Fatalf("networks: %+v", web.Networks)
	}
	// Map form is sorted; first non-default (backend) is primary.
	if web.Network != "backend" {
		t.Fatalf("primary network: %q", web.Network)
	}
	byName := map[string][]string{}
	for _, sn := range web.Networks {
		byName[sn.Name] = sn.Aliases
	}
	if strings.Join(byName["frontend"], ",") != "web-alias,www" ||
		strings.Join(byName["backend"], ",") != "api" || len(byName["default"]) != 0 {
		t.Fatalf("aliases: %v", byName)
	}
	if web.HealthInterval != 5*time.Second || web.HealthTimeout != 2*time.Second ||
		web.HealthRetries != 4 || web.HealthStartPeriod != 10*time.Second {
		t.Fatalf("healthcheck timing: %+v", web)
	}
	// Persisted as labels (runArgs + applyServiceRecord share serviceLabels).
	labels := serviceLabels(web)
	for k, want := range map[string]string{
		"com.koto.networks":                 "backend,default,frontend",
		"com.koto.network.frontend.aliases": "web-alias,www",
		"com.koto.network.backend.aliases":  "api",
		"com.koto.healthcheck.interval":     "5s",
		"com.koto.healthcheck.timeout":      "2s",
		"com.koto.healthcheck.retries":      "4",
		"com.koto.healthcheck.start_period": "10s",
	} {
		if labels[k] != want {
			t.Fatalf("label %s = %q, want %q (all %v)", k, labels[k], want, labels)
		}
	}
	args := strings.Join(runArgs("proj", web), " ")
	for _, want := range []string{"--network backend", "--label com.koto.networks=backend,default,frontend"} {
		if !strings.Contains(args, want) {
			t.Fatalf("runArgs %q missing %q", args, want)
		}
	}
	v := &vm.KotoVM{Name: "proj-web", Labels: map[string]string{"com.koto.network.old.aliases": "stale"}}
	applyServiceRecord(v, web)
	if v.HealthCheck != "curl -f http://localhost/" || v.Labels["com.koto.healthcheck.interval"] != "5s" {
		t.Fatalf("persisted record: %+v", v)
	}
	if _, stale := v.Labels["com.koto.network.old.aliases"]; stale {
		t.Fatalf("stale alias label kept: %v", v.Labels)
	}
}

func TestHealthcheckDefaultsAndDisable(t *testing.T) {
	p := writeCompose(t, "services:\n  a:\n    image: x\n    healthcheck:\n      test: \"true\"\n  b:\n    image: y\n    healthcheck:\n      test: [\"NONE\"]\n      interval: 5s\n")
	cf, err := loadComposeFile(p)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	a, b := cf.Services[0], cf.Services[1]
	if a.HealthInterval != 30*time.Second || a.HealthTimeout != 30*time.Second || a.HealthRetries != 3 || a.HealthStartPeriod != 0 {
		t.Fatalf("defaults: %+v", a)
	}
	if b.Healthcheck != "" {
		t.Fatalf("NONE must disable: %+v", b)
	}
	for _, body := range []string{
		"services:\n  a:\n    image: x\n    healthcheck:\n      test: \"true\"\n      timeout: -1s\n",
		"services:\n  a:\n    image: x\n    healthcheck:\n      test: \"true\"\n      start_period: soon\n",
		"services:\n  a:\n    image: x\n    healthcheck:\n      test: \"true\"\n      retries: many\n",
		"services:\n  a:\n    image: x\n    healthcheck:\n      test: \"true\"\n      start_interval: 1s\n",
	} {
		if _, err := loadComposeFile(writeCompose(t, body)); err == nil {
			t.Fatalf("expected error for %q", body)
		}
	}
}

func TestAttachDetachNetworks(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	for _, name := range []string{"frontend", "backend", "default"} {
		if err := network.Save(&network.Network{Name: name, Subnet: "10.99.0.0/24"}); err != nil {
			t.Fatal(err)
		}
	}
	s := service{Name: "web", Network: "backend", Networks: []serviceNetwork{
		{Name: "backend", Aliases: []string{"api"}},
		{Name: "frontend", Aliases: []string{"www"}},
		{Name: "default"},
	}}
	if err := attachNetworks(s, "proj-web"); err != nil {
		t.Fatalf("attach: %v", err)
	}
	for name, alias := range map[string]string{"backend": "api", "frontend": "www", "default": ""} {
		n, err := network.Load(name)
		if err != nil {
			t.Fatal(err)
		}
		if !util.ContainsString(n.Members, "proj-web") {
			t.Fatalf("%s members: %v", name, n.Members)
		}
		if alias != "" && (len(n.Aliases["proj-web"]) != 1 || n.Aliases["proj-web"][0] != alias) {
			t.Fatalf("%s aliases: %v", name, n.Aliases)
		}
	}
	// Alias conflict with another VM is an error before attaching.
	other := service{Name: "other", Networks: []serviceNetwork{{Name: "frontend", Aliases: []string{"www"}}}}
	if err := checkAttachable(other, "proj-other"); err == nil {
		t.Fatal("alias conflict must error")
	}
	// Missing network is an error naming the create command.
	missing := service{Name: "x", Networks: []serviceNetwork{{Name: "ghost"}}}
	if err := checkAttachable(missing, "proj-x"); err == nil || !strings.Contains(err.Error(), "koto network create ghost") {
		t.Fatalf("missing network: %v", err)
	}
	detachNetworks("proj-web")
	for _, name := range []string{"backend", "frontend", "default"} {
		n, err := network.Load(name)
		if err != nil {
			t.Fatal(err)
		}
		if util.ContainsString(n.Members, "proj-web") || len(n.Aliases["proj-web"]) != 0 {
			t.Fatalf("%s after detach: %+v", name, n)
		}
	}
}

func TestWaitHealthyRetriesAndStartPeriod(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	// A stand-in supervisor process so vm.Load's liveness refresh keeps
	// the record running (it matches the supervisor cmdline).
	sup := exec.Command("bash", "-c", `exec -a "koto supervisor proj-db" sleep 30`)
	if err := sup.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sup.Process.Kill() }()
	// Wait out the exec transition (empty /proc cmdline) so vm.Load's
	// supervisor-cmdline liveness check does not flip the record to exited.
	for deadline := time.Now().Add(2 * time.Second); ; {
		cmdline, _ := os.ReadFile("/proc/" + strconv.Itoa(sup.Process.Pid) + "/cmdline")
		if strings.HasPrefix(string(cmdline), "koto supervisor proj-db") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("fake supervisor cmdline never settled: %q", cmdline)
		}
		time.Sleep(time.Millisecond)
	}
	save := func(started time.Time) {
		t.Helper()
		v := &vm.KotoVM{Name: "proj-db", State: "running", PID: sup.Process.Pid,
			StartedAt: started.UTC().Format(time.RFC3339)}
		if err := vm.Save(v); err != nil {
			t.Fatal(err)
		}
	}
	dep := service{Name: "db", Healthcheck: "true", HealthInterval: time.Millisecond,
		HealthTimeout: time.Second, HealthRetries: 3, HealthStartPeriod: time.Hour}
	orig := healthProbe
	defer func() { healthProbe = orig }()

	// Failures inside start_period do not count: probe fails 5 times
	// (more than retries) then succeeds, and the wait still succeeds.
	save(time.Now())
	calls := 0
	healthProbe = func(v *vm.KotoVM, command []string, timeout time.Duration) error {
		calls++
		if timeout != dep.HealthTimeout {
			t.Errorf("probe timeout = %s, want %s", timeout, dep.HealthTimeout)
		}
		if calls <= 5 {
			return errors.New("not yet")
		}
		return nil
	}
	if err := waitDependency("proj", dep, "service_healthy"); err != nil {
		t.Fatalf("start_period wait: %v (calls %d)", err, calls)
	}

	// Past start_period, retries consecutive failures fail the wait.
	save(time.Now().Add(-2 * time.Hour))
	calls = 0
	healthProbe = func(v *vm.KotoVM, command []string, timeout time.Duration) error {
		calls++
		return errors.New("down")
	}
	err := waitDependency("proj", dep, "service_healthy")
	if err == nil || !strings.Contains(err.Error(), "unhealthy after 3") || calls != 3 {
		t.Fatalf("retries wait: err=%v calls=%d", err, calls)
	}
}

func TestRunArgsExtraNetworks(t *testing.T) {
	s := service{Name: "web", Image: "alpine", Network: "backend", Networks: []serviceNetwork{{Name: "backend"}, {Name: "frontend"}}}
	args := runArgs("proj", s)
	joined := ""
	for _, a := range args {
		joined += a + " "
	}
	if !containsArg(args, "--extra-network") || !containsArg(args, "frontend") {
		t.Fatalf("runArgs missing extra-network frontend: %s", joined)
	}
}

func containsArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}
