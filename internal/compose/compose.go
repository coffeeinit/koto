package compose

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/supervisor"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
	"github.com/coffeeinit/koto/internal/volume"
)

// Group implements koto compose <verb> [-f FILE] [-p PROJECT] [SERVICE...].
// Verbs map onto the canonical koto commands (spec §21); they do not
// reimplement them.
func Group(rest []string, c vm.Cmds) error {
	if len(rest) == 0 {
		fmt.Print(cli.UsageByCmd["compose"])
		return nil
	}
	verb := rest[0]
	switch verb {
	case "up", "down", "ps", "logs", "config", "build", "pull", "restart", "stop", "start", "exec", "rm", "top":
	default:
		return errs.Fail(errs.ExitUsage, "unknown compose command %q. Run koto help compose.", verb)
	}
	var file, project string
	var tail int
	var lf cli.ListFlags
	fs := cli.NewFlags()
	fs.Str("f,file", &file)
	fs.Str("p,project-name,project", &project)
	if verb == "logs" {
		fs.Int("tail", &tail)
	}
	cli.AddListFlags(fs, &lf)
	if verb == "exec" {
		fs.StopAtPositional()
	}
	args, err := fs.Parse(rest[1:], cli.UsageByCmd["compose"])
	if err != nil {
		return err
	}
	// Positional arguments are service names, as in Docker Compose.
	var selected []string
	switch verb {
	case "exec":
		if len(args) < 2 {
			return errs.Fail(errs.ExitUsage, cli.UsageComposeExec)
		}
	case "down", "config":
		if len(args) > 0 {
			return errs.Fail(errs.ExitUsage, "compose %s takes no service arguments", verb)
		}
	default:
		selected = args
	}
	if file == "" {
		for _, cand := range []string{"compose.yaml", "compose.yml", "koto-compose.yml"} {
			if util.FileExists(cand) {
				file = cand
				break
			}
		}
	}
	needsFile := verb == "up" || verb == "config" || verb == "build" || verb == "pull"
	if file == "" && (needsFile || project == "") {
		return errs.Fail(errs.ExitUsage, "no compose file found (compose.yaml, compose.yml or koto-compose.yml); use -f FILE")
	}
	var cf *composeFile
	if file != "" {
		cf, err = loadComposeFile(file)
		if err != nil {
			return err
		}
		if _, err := order(cf.Services); err != nil {
			return err
		}
	}
	if project == "" {
		if cf != nil && cf.Name != "" {
			project = cf.Name
		} else {
			cwd, _ := os.Getwd()
			project = strings.ToLower(filepath.Base(cwd))
		}
		if err := util.ValidName("project", project); err != nil {
			return errs.Fail(errs.ExitUsage, "cannot derive a project name; use -p PROJECT")
		}
	}
	if cf != nil && len(selected) > 0 {
		known := map[string]bool{}
		for _, s := range cf.Services {
			known[s.Name] = true
		}
		for _, name := range selected {
			if !known[name] {
				return errs.Fail(errs.ExitUsage, "no such service: %s", name)
			}
		}
	}
	projectVMs := func() []*vm.KotoVM {
		var out []*vm.KotoVM
		for _, v := range vm.List() {
			if v.Labels["com.koto.project"] != project {
				continue
			}
			if len(selected) > 0 && !contains(selected, v.Labels["com.koto.service"]) {
				continue
			}
			out = append(out, v)
		}
		return out
	}
	services := func() []service {
		if cf == nil {
			return nil
		}
		if len(selected) == 0 {
			return cf.Services
		}
		// Selecting a service also selects its dependencies (compose up).
		want := map[string]bool{}
		var add func(string)
		byName := map[string]service{}
		for _, s := range cf.Services {
			byName[s.Name] = s
		}
		add = func(name string) {
			if want[name] {
				return
			}
			want[name] = true
			for _, dep := range byName[name].DependsOn {
				add(dep)
			}
		}
		for _, name := range selected {
			add(name)
		}
		var out []service
		for _, s := range cf.Services {
			if want[s.Name] {
				out = append(out, s)
			}
		}
		return out
	}

	switch verb {
	case "up":
		return up(file, project, services(), c)
	case "config":
		objs := make([]any, 0, len(cf.Services))
		for _, s := range cf.Services {
			objs = append(objs, s)
		}
		return cli.InspectObjects(objs, "")
	case "build", "pull":
		for _, s := range services() {
			if verb == "build" {
				if s.BuildContext == "" {
					continue
				}
				if _, err := buildService(s, file, project); err != nil {
					return err
				}
				continue
			}
			if s.Image == "" {
				continue
			}
			if err := image.PullCmd([]string{s.Image}); err != nil {
				return err
			}
		}
		return nil
	case "down":
		for _, v := range projectVMs() {
			if err := supervisor.StopOne(v, 10); err != nil {
				return err
			}
			v, err := vm.Load(v.Name)
			if err != nil {
				continue
			}
			vm.CleanupVM(v)
			util.Outf("%s", v.Name)
		}
		return nil
	case "start", "stop", "restart":
		var names []string
		for _, v := range projectVMs() {
			names = append(names, v.Name)
		}
		if len(names) == 0 {
			util.Outf("no VMs for project %s", project)
			return nil
		}
		switch verb {
		case "start":
			return c.Start(names)
		case "stop":
			return c.Stop(names)
		default:
			return c.Restart(names)
		}
	case "exec":
		vmName := project + "-" + args[0]
		for _, v := range vm.List() {
			if v.Labels["com.koto.project"] == project && v.Labels["com.koto.service"] == args[0] {
				vmName = v.Name
				break
			}
		}
		if _, err := vm.Load(vmName); err != nil {
			return err
		}
		return c.Exec(append([]string{vmName}, args[1:]...))
	case "rm":
		for _, v := range projectVMs() {
			if v.State == "running" || v.State == "paused" {
				return errs.Fail(errs.ExitFailed, "stop vm %s before removing it", v.Name)
			}
			if err := vm.RmCmd([]string{v.Name}, c); err != nil {
				return err
			}
		}
		return nil
	case "top":
		for _, v := range projectVMs() {
			if err := c.Top([]string{v.Name}); err != nil {
				return err
			}
		}
		return nil
	case "ps":
		var rows []map[string]any
		for _, v := range projectVMs() {
			rows = append(rows, map[string]any{
				"Name": v.Name, "Service": v.Labels["com.koto.service"], "Image": v.Image,
				"State": v.State, "Ports": v.PortsString(), "IP": v.IP,
			})
		}
		cols := []cli.Column{{Key: "Name", Header: "NAME"}, {Key: "Service", Header: "SERVICE"}, {Key: "Image", Header: "IMAGE"}, {Key: "State", Header: "STATE"}, {Key: "Ports", Header: "PORTS"}, {Key: "IP", Header: "IP"}}
		return cli.RenderRows(rows, cols, lf, "Name")
	case "logs":
		for _, v := range projectVMs() {
			util.Outf("== %s ==", v.Name)
			data, err := os.ReadFile(vm.ConsolePath(v.Name))
			if err != nil && !os.IsNotExist(err) {
				return errs.Fail(errs.ExitFailed, "read logs for %s: %v", v.Name, err)
			}
			lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
			if tail > 0 && len(lines) > tail {
				lines = lines[len(lines)-tail:]
			}
			for _, line := range lines {
				if line != "" {
					vm.PrintConsoleLine(line, false)
				}
			}
		}
		return nil
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

// vmNameFor is the VM name of a service: container_name wins, else PROJECT-SERVICE.
func vmNameFor(project string, s service) string {
	if s.ContainerName != "" {
		return s.ContainerName
	}
	return project + "-" + s.Name
}

// up starts every service in dependency order. A VM that exists is started; a new one is created.
func up(file, project string, services []service, c vm.Cmds) error {
	ordered, err := order(services)
	if err != nil {
		return err
	}
	byName := map[string]service{}
	for _, s := range ordered {
		byName[s.Name] = s
	}
	for _, s := range ordered {
		// depends_on conditions: service_started is the ordering above;
		// the other two wait for the dependency VM's state.
		for dep, cond := range s.DependsCond {
			if cond == "service_started" {
				continue
			}
			if err := waitDependency(project, byName[dep], cond); err != nil {
				return err
			}
		}
		vmName := vmNameFor(project, s)
		if s.Image == "" {
			if s.BuildContext == "" {
				return errs.Fail(errs.ExitUsage, "service %s needs image or build", s.Name)
			}
			s.Image, err = buildService(s, file, project)
			if err != nil {
				return err
			}
		}
		if v, err := vm.Load(vmName); err == nil {
			if v.Image != s.Image {
				util.Outf("%s  exists with image %s (compose file says %s); not recreating — use compose down/up to apply", vmName, v.Image, s.Image)
			}
			if s.Healthcheck != "" && v.HealthCheck != s.Healthcheck {
				v.HealthCheck = s.Healthcheck
				_ = vm.Save(v)
			}
			if v.State == "running" || v.State == "paused" {
				util.Outf("%s  already running", vmName)
				continue
			}
			if err := c.StartVM(v, false); err != nil {
				return err
			}
			util.Outf("%s  started", vmName)
			continue
		}
		// Named volumes are created on up, as in Docker Compose.
		for _, vol := range s.NamedVolumes {
			if _, err := volume.Load(vol); err != nil {
				util.Outf("creating volume %s", vol)
				if err := volume.Group([]string{"create", vol}, volume.Hooks{}); err != nil {
					return err
				}
			}
		}
		if s.Network != "" {
			if _, err := network.Load(s.Network); err != nil {
				return errs.Fail(errs.ExitUsage,
					"service %s: network %q does not exist; create it with: koto network create %s", s.Name, s.Network, s.Network)
			}
		}
		if err := vm.RunCmd(runArgs(project, s), true, c); err != nil {
			return err
		}
		if s.Healthcheck != "" {
			if v, err := vm.Load(vmName); err == nil {
				v.HealthCheck = s.Healthcheck
				_ = vm.Save(v)
			}
		}
	}
	return nil
}

// runArgs translates a service into `koto run` arguments.
func runArgs(project string, s service) []string {
	rargs := []string{"-d", "--name", vmNameFor(project, s),
		"--label", "com.koto.project=" + project,
		"--label", "com.koto.service=" + s.Name}
	keys := make([]string, 0, len(s.Labels))
	for k := range s.Labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		rargs = append(rargs, "--label", k+"="+s.Labels[k])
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
	for _, t := range s.Tmpfs {
		rargs = append(rargs, "--tmpfs", t)
	}
	for _, d := range s.DNS {
		rargs = append(rargs, "--dns", d)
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
	if s.Hostname != "" {
		rargs = append(rargs, "--hostname", s.Hostname)
	}
	if s.WorkingDir != "" {
		rargs = append(rargs, "-w", s.WorkingDir)
	}
	if s.User != "" {
		rargs = append(rargs, "-u", s.User)
	}
	if len(s.Entrypoint) > 0 {
		// koto run --entrypoint takes one string it splits on whitespace,
		// so entrypoint elements containing spaces cannot round-trip.
		rargs = append(rargs, "--entrypoint", strings.Join(s.Entrypoint, " "))
	}
	if s.Network != "" {
		rargs = append(rargs, "--network", s.Network)
	}
	if s.StopSignal != "" {
		rargs = append(rargs, "--stop-signal", s.StopSignal)
	}
	if s.StopTimeout > 0 {
		rargs = append(rargs, "--stop-timeout", strconv.Itoa(s.StopTimeout))
	}
	rargs = append(rargs, s.Image)
	rargs = append(rargs, s.Command...)
	return rargs
}

// waitDependency polls a dependency VM for a depends_on condition.
// service_healthy waits for the VM to be running; koto does not yet poll the
// guest healthcheck here, so a running VM whose healthcheck would fail still
// unblocks dependents.
func waitDependency(project string, dep service, cond string) error {
	name := vmNameFor(project, dep)
	deadline := time.Now().Add(2 * time.Minute)
	for {
		v, err := vm.Load(name)
		if err != nil {
			return err
		}
		switch cond {
		case "service_healthy":
			if v.State == "running" {
				return nil
			}
			if v.State == "exited" {
				return errs.Fail(errs.ExitFailed, "dependency %s exited before becoming healthy", dep.Name)
			}
		case "service_completed_successfully":
			if v.State == "exited" {
				if v.ExitCode != nil && *v.ExitCode == 0 {
					return nil
				}
				code := -1
				if v.ExitCode != nil {
					code = *v.ExitCode
				}
				return errs.Fail(errs.ExitFailed, "dependency %s exited with code %d", dep.Name, code)
			}
		}
		if time.Now().After(deadline) {
			return errs.Fail(errs.ExitFailed, "timed out waiting for dependency %s (%s)", dep.Name, cond)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// buildService builds the image of a service and returns its name.
func buildService(s service, file, project string) (string, error) {
	if s.BuildContext == "" {
		return s.Image, nil
	}
	context := s.BuildContext
	if !filepath.IsAbs(context) {
		context = filepath.Join(filepath.Dir(file), context)
	}
	img := s.Image
	if img == "" {
		img = project + "/" + s.Name + ":latest"
	}
	args := []string{"-t", img, context}
	if err := image.Build(args); err != nil {
		return "", err
	}
	return img, nil
}

// DiffCmd implements koto diff -f FILE. It shows the parsed compose file.
func DiffCmd(rest []string, c vm.Cmds) error {
	var file string
	fs := cli.NewFlags()
	fs.Str("f,file", &file)
	args, err := fs.Parse(rest, cli.UsageDiff)
	if err != nil {
		return err
	}
	if len(args) != 0 || file == "" {
		return errs.Fail(errs.ExitUsage, cli.UsageDiff)
	}
	return Group([]string{"config", "-f", file}, c)
}
