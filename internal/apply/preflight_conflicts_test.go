package apply

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/vm"
	"github.com/coffeeinit/koto/internal/volume"
)

func freshHome(t *testing.T) {
	t.Helper()
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
}

func svc(name string, mutate func(*image.YMLService)) image.YMLService {
	s := image.YMLService{Name: name, Image: "alpine"}
	if mutate != nil {
		mutate(&s)
	}
	return s
}

func TestPreflightConflicts(t *testing.T) {
	file := filepath.Join(t.TempDir(), "firecracker.yml")
	cases := []struct {
		name string
		y    *image.KotoYML
		want string // substring of error; "" means no error
	}{
		{"expanded vm dup", &image.KotoYML{Koto: 1, Name: "demo", Services: []image.YMLService{
			svc("api", func(s *image.YMLService) { s.Replicas = 2 }),
			svc("api-001", nil),
		}}, "demo-api-001"},
		{"replicas shared writable volume two services", &image.KotoYML{Koto: 1, Name: "demo",
			Volumes: []image.YMLVolume{{Name: "data", Size: "1G"}},
			Services: []image.YMLService{
				svc("a", func(s *image.YMLService) { s.Replicas = 2; s.Volumes = []string{"data:/data"} }),
				svc("b", func(s *image.YMLService) { s.Replicas = 2; s.Volumes = []string{"data:/data"} }),
			}}, "writable volume data has 4 writers"},
		{"replicas shared writable volume declared", &image.KotoYML{Koto: 1, Name: "demo",
			Volumes: []image.YMLVolume{{Name: "data", Size: "1G"}, {Name: "data-001", Size: "1G"}},
			Services: []image.YMLService{
				svc("a", func(s *image.YMLService) { s.Replicas = 2; s.Volumes = []string{"data:/data"} }),
			}}, "writable volume data has 2 writers"},
		{"duplicate static ip", &image.KotoYML{Koto: 1, Name: "demo", Services: []image.YMLService{
			svc("a", func(s *image.YMLService) { s.IP = "10.0.0.5"; s.Networks = []string{"back"} }),
			svc("b", func(s *image.YMLService) { s.IP = "10.0.0.5"; s.Networks = []string{"back"} }),
		}}, "duplicate static IP"},
		{"static ip replicas", &image.KotoYML{Koto: 1, Name: "demo", Services: []image.YMLService{
			svc("a", func(s *image.YMLService) { s.IP = "10.0.0.5"; s.Replicas = 3 }),
		}}, "same IP"},
		{"duplicate host port", &image.KotoYML{Koto: 1, Name: "demo", Services: []image.YMLService{
			svc("a", func(s *image.YMLService) { s.Ports = []string{"8080:80"} }),
			svc("b", func(s *image.YMLService) { s.Ports = []string{"127.0.0.1:8080:81"} }),
		}}, "duplicate host port"},
		{"ports replicas", &image.KotoYML{Koto: 1, Name: "demo", Services: []image.YMLService{
			svc("a", func(s *image.YMLService) { s.Ports = []string{"8080:80"}; s.Replicas = 2 }),
		}}, "collide on the host"},
		{"duplicate mac hostdev cid", &image.KotoYML{Koto: 1, Name: "demo", Services: []image.YMLService{
			svc("a", func(s *image.YMLService) {
				s.Firecracker = &image.YMLFirecracker{
					NetworkInterface: &image.YMLFCNetIface{GuestMAC: "AA:FC:00:00:00:01", HostDevName: "tap-a"},
					Vsock:            &image.YMLFCVsock{GuestCID: 42},
				}
			}),
			svc("b", func(s *image.YMLService) {
				s.Firecracker = &image.YMLFirecracker{
					NetworkInterface: &image.YMLFCNetIface{GuestMAC: "aa:fc:00:00:00:01", HostDevName: "tap-a"},
					Vsock:            &image.YMLFCVsock{GuestCID: 42},
				}
			}),
		}}, "duplicate guest MAC"},
		{"depends cycle", &image.KotoYML{Koto: 1, Name: "demo", Services: []image.YMLService{
			svc("a", func(s *image.YMLService) { s.DependsOn = []string{"b"} }),
			svc("b", func(s *image.YMLService) { s.DependsOn = []string{"a"} }),
		}}, "depends_on cycle: a -> b -> a"},
		{"depends missing", &image.KotoYML{Koto: 1, Name: "demo", Services: []image.YMLService{
			svc("api", func(s *image.YMLService) { s.DependsOn = []string{"db"} }),
			svc("web", nil),
		}}, "service api depends_on unknown service \"db\" (known services: api, web)"},
		{"depends map form", &image.KotoYML{Koto: 1, Name: "demo", Services: []image.YMLService{
			svc("api", func(s *image.YMLService) { s.DependsOn = []string{""} }),
		}}, "depends_on map form is not supported"},
		{"writable volume two writers", &image.KotoYML{Koto: 1, Name: "demo",
			Volumes: []image.YMLVolume{{Name: "data", Size: "1G"}},
			Services: []image.YMLService{
				svc("a", func(s *image.YMLService) { s.Volumes = []string{"data:/data"} }),
				svc("b", func(s *image.YMLService) { s.Volumes = []string{"data:/data"} }),
			}}, "writable volume data has 2 writers"},
		{"undeclared volume replicas writers", &image.KotoYML{Koto: 1, Name: "demo", Services: []image.YMLService{
			svc("a", func(s *image.YMLService) { s.Replicas = 3; s.Volumes = []string{"scratch:/data"} }),
		}}, "writable volume scratch has 3 writers"},
		{"drive path_on_host two writers", &image.KotoYML{Koto: 1, Name: "demo", Services: []image.YMLService{
			svc("a", func(s *image.YMLService) {
				s.Drives = []image.YMLDrive{{ID: "d", Path: "./data.ext4", Mount: "/data"}}
			}),
			svc("b", func(s *image.YMLService) {
				s.Drives = []image.YMLDrive{{ID: "d", Path: "data.ext4", Mount: "/data"}}
			}),
		}}, "drive path_on_host"},
		{"ro shared ok", &image.KotoYML{Koto: 1, Name: "demo",
			Volumes: []image.YMLVolume{{Name: "models", ReadOnly: true}},
			Services: []image.YMLService{
				svc("a", func(s *image.YMLService) { s.Volumes = []string{"models:/models"} }),
				svc("b", func(s *image.YMLService) { s.Replicas = 3; s.Volumes = []string{"models:/models:ro"} }),
			}}, ""},
		{"replicas shared writable volume conflict", &image.KotoYML{Koto: 1, Name: "demo",
			Volumes: []image.YMLVolume{{Name: "data", Size: "1G"}},
			Services: []image.YMLService{
				svc("a", func(s *image.YMLService) { s.Replicas = 3; s.Volumes = []string{"data:/data"} }),
			}}, "writable volume data has 3 writers"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			freshHome(t)
			_, err := preflightConflicts(tc.y, file)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("want ok, got %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "nothing created") {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}

func TestPreflightAdoptAndDrift(t *testing.T) {
	freshHome(t)
	file := filepath.Join(t.TempDir(), "firecracker.yml")
	// Foreign VM squatting on the target name.
	foreign := &vm.KotoVM{Name: "demo-web", Image: "alpine", State: "exited", Network: "none"}
	if err := os.MkdirAll(vm.Dir("demo-web"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := vm.Save(foreign); err != nil {
		t.Fatal(err)
	}
	y := &image.KotoYML{Koto: 1, Name: "demo", Services: []image.YMLService{svc("web", nil)}}
	if _, err := preflightConflicts(y, file); err == nil || !strings.Contains(err.Error(), "refusing to adopt") {
		t.Fatalf("adopt foreign: %v", err)
	}
	foreign.Labels = map[string]string{"com.koto.project": "demo", "com.koto.service": "web"}
	if err := vm.Save(foreign); err != nil {
		t.Fatal(err)
	}
	if _, err := preflightConflicts(y, file); err != nil {
		t.Fatalf("adopt own: %v", err)
	}

	// Network subnet drift is an error; volume size drift warns.
	if err := network.Save(&network.Network{Name: "front", Subnet: "10.10.0.0/24", Gateway: "10.10.0.1"}); err != nil {
		t.Fatal(err)
	}
	if err := volume.Save(&volume.Volume{Name: "data", Format: "ext4", Size: 1 << 30}); err != nil {
		t.Fatal(err)
	}
	y2 := &image.KotoYML{Koto: 1, Name: "demo",
		Networks: []image.YMLNetwork{{Name: "front", Subnet: "10.99.0.0/24"}},
		Volumes:  []image.YMLVolume{{Name: "data", Size: "5G", Format: "ext4"}},
		Unused:   []string{"jobs"},
		Services: []image.YMLService{svc("web", nil)},
	}
	warnings, err := preflightConflicts(y2, file)
	if err == nil || !strings.Contains(err.Error(), "already exists with subnet 10.10.0.0/24") {
		t.Fatalf("subnet drift: %v", err)
	}
	joined := strings.Join(warnings, "\n")
	if !strings.Contains(joined, "volume data size drift") || !strings.Contains(joined, `section "jobs" is not used`) {
		t.Fatalf("warnings: %s", joined)
	}
}

func TestApplyDryRunConflictsNothingCreated(t *testing.T) {
	freshHome(t)
	dir := t.TempDir()
	yml := filepath.Join(dir, "firecracker.yml")
	body := "koto: 1\nname: demo\nservices:\n" +
		"  a:\n    image: alpine\n    ip: 10.0.0.5\n    networks: [back]\n" +
		"  b:\n    image: alpine\n    ip: 10.0.0.5\n    networks: [back]\n"
	if err := os.WriteFile(yml, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	err := ApplyCmd([]string{"-f", yml, "--dry-run"}, vm.Cmds{})
	if err == nil || !strings.Contains(err.Error(), "duplicate static IP") {
		t.Fatalf("dry-run conflicts: %v", err)
	}
	if _, err := vm.Load("demo-a"); err == nil {
		t.Fatal("dry-run created a VM")
	}
}

func TestApplySkipsDependentsAndRestartNoJob(t *testing.T) {
	freshHome(t)
	seed := func(name, service, state string, exit *int) {
		v := &vm.KotoVM{Name: name, Image: "alpine", State: state, Network: "none", Restart: "no",
			ExitCode: exit, Labels: map[string]string{"com.koto.project": "demo", "com.koto.service": service}}
		if err := os.MkdirAll(vm.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := vm.Save(v); err != nil {
			t.Fatal(err)
		}
	}
	zero, one := 0, 1
	seed("demo-db", "db", "exited", &one)
	seed("demo-api", "api", "exited", &one)
	seed("demo-web", "web", "exited", &one)
	seed("demo-job", "job", "exited", &zero)

	dir := t.TempDir()
	yml := filepath.Join(dir, "firecracker.yml")
	body := "koto: 1\nname: demo\nservices:\n" +
		"  db:\n    image: alpine\n" +
		"  api:\n    image: alpine\n    depends_on: [db]\n" +
		"  web:\n    image: alpine\n" +
		"  job:\n    image: alpine\n    restart: \"no\"\n"
	if err := os.WriteFile(yml, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	var started []string
	c := vm.Cmds{StartVM: func(v *vm.KotoVM, foreground bool) error {
		started = append(started, v.Name)
		if v.Name == "demo-db" {
			return errors.New("boom")
		}
		return nil
	}}
	err := ApplyCmd([]string{"-f", yml}, c)
	if err == nil || !strings.Contains(err.Error(), "api skipped (depends_on failed: db)") {
		t.Fatalf("apply error: %v", err)
	}
	joined := strings.Join(started, ",")
	if strings.Contains(joined, "demo-api") {
		t.Fatalf("dependent started despite failed dep: %s", joined)
	}
	if strings.Contains(joined, "demo-job") {
		t.Fatalf("restart:no exited-0 job rerun: %s", joined)
	}
	if !strings.Contains(joined, "demo-web") {
		t.Fatalf("independent service not started: %s", joined)
	}
}
