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
	"github.com/coffeeinit/koto/internal/guestagent"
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
	// Docker form: koto compose -f FILE [-p PROJECT] <verb> ...
	var preFile, preProject string
	for len(rest) >= 2 && (rest[0] == "-f" || rest[0] == "--file" || rest[0] == "-p" || rest[0] == "--project-name" || rest[0] == "--project") {
		if rest[0] == "-f" || rest[0] == "--file" {
			preFile = rest[1]
		} else {
			preProject = rest[1]
		}
		rest = rest[2:]
	}
	if len(rest) == 0 {
		fmt.Print(cli.UsageByCmd["compose"])
		return nil
	}
	verb := rest[0]
	switch verb {
	case "up", "down", "ps", "logs", "config", "build", "restart", "stop", "start", "exec", "rm", "top":
	default:
		return errs.Fail(errs.ExitUsage, "unknown compose command %q. Run koto help compose.", verb)
	}
	file, project := preFile, preProject
	var tail string
	var detach, downVolumes, psAll, follow, timestamps, rmForce bool
	var lf cli.ListFlags
	fs := cli.NewFlags()
	if verb == "logs" {
		// Docker form: -f FILE goes before the verb (compose -f f logs -f);
		// after logs, -f is --follow. --file still works here.
		fs.Str("file", &file)
		fs.Bool("f,follow", &follow)
		fs.Bool("t,timestamps", &timestamps)
		fs.Str("tail", &tail)
	} else {
		fs.Str("f,file", &file)
	}
	fs.Str("p,project-name,project", &project)
	switch verb {
	case "up":
		// VMs always start detached; -d/--detach is accepted for
		// Docker Compose compatibility (test script: compose up -d).
		fs.Bool("d,detach", &detach)
	case "down":
		fs.Bool("v,volumes", &downVolumes)
	case "ps":
		fs.Bool("a,all", &psAll)
	case "rm":
		fs.Bool("f,force", &rmForce)
	}
	cli.AddListFlags(fs, &lf)
	if verb == "exec" {
		fs.StopAtPositional()
	}
	args, err := fs.Parse(rest[1:], cli.UsageByCmd["compose"])
	if err != nil {
		return err
	}
	_ = detach  // up is always detached; flag accepted for Docker parity
	tailN := -1 // --tail all (Docker default)
	if tail != "" && tail != "all" {
		n, terr := strconv.Atoi(tail)
		if terr != nil || n < 0 {
			return errs.Fail(errs.ExitUsage, "invalid --tail %q (a non-negative number or all)", tail)
		}
		tailN = n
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
		for _, cand := range []string{"compose.yaml", "compose.yml", "koto-compose.yml", "firecracker.yml", "firecracker.yaml", "koto.yml", "koto.yaml"} {
			if util.FileExists(cand) {
				file = cand
				break
			}
		}
	}
	needsFile := verb == "up" || verb == "config" || verb == "build"
	if file == "" && (needsFile || project == "") {
		return errs.Fail(errs.ExitUsage, "no compose file found (compose.yaml, compose.yml, koto-compose.yml or firecracker.yml; koto.yml legacy alias); use -f FILE")
	}
	var cf *composeFile
	if file != "" {
		image.WarnLegacyConfigName(file)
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
			if len(selected) > 0 && !util.ContainsString(selected, v.Labels["com.koto.service"]) {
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
		return up(file, project, services(), cf.Volumes, c)
	case "config":
		objs := make([]any, 0, len(cf.Services))
		for _, s := range cf.Services {
			objs = append(objs, s)
		}
		return cli.InspectObjects(objs, "")
	case "build":
		for _, s := range services() {
			if s.BuildContext == "" {
				continue
			}
			if _, err := buildService(s, file, project, lf.JSON || lf.Output == "json" || lf.Format == "json"); err != nil {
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
			detachNetworks(v.Name)
			vm.CleanupVM(v)
			util.Outf("%s", v.Name)
		}
		if downVolumes {
			// Docker: down -v also removes the named volumes declared
			// in the compose file. Bind mounts are never touched.
			if cf == nil {
				return errs.Fail(errs.ExitUsage, "compose down -v needs the compose file to know its named volumes; use -f FILE")
			}
			seen := map[string]bool{}
			for _, s := range cf.Services {
				for _, vol := range s.NamedVolumes {
					if seen[vol] {
						continue
					}
					seen[vol] = true
					if _, err := volume.Load(vol); err != nil {
						continue // already gone
					}
					if err := volume.Remove(vol); err != nil {
						return errs.Fail(errs.ExitFailed, "remove volume %s: %v", vol, err)
					}
					util.Outf("volume %s removed", vol)
				}
			}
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
				if !rmForce {
					return errs.Fail(errs.ExitFailed, "stop vm %s before removing it (or compose rm -f)", v.Name)
				}
				if err := supervisor.StopOne(v, 10); err != nil {
					return err
				}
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
			// Docker: ps shows running only; -a/--all shows exited too.
			if !psAll && v.State != "starting" && v.State != "running" && v.State != "paused" {
				continue
			}
			rows = append(rows, map[string]any{
				"Name": v.Name, "Service": v.Labels["com.koto.service"], "Image": v.Image,
				"State": v.State, "Ports": v.PortsString(), "IP": v.IP,
			})
		}
		cols := []cli.Column{{Key: "Name", Header: "NAME"}, {Key: "Service", Header: "SERVICE"}, {Key: "Image", Header: "IMAGE"}, {Key: "State", Header: "STATE"}, {Key: "Ports", Header: "PORTS"}, {Key: "IP", Header: "IP"}}
		return cli.RenderRows(rows, cols, lf, "Name")
	case "logs":
		vms := projectVMs()
		offsets := map[string]int64{}
		partials := map[string]string{}
		for _, v := range vms {
			util.Outf("== %s ==", v.Name)
			data, err := os.ReadFile(vm.ConsolePath(v.Name))
			if err != nil && !os.IsNotExist(err) {
				return errs.Fail(errs.ExitFailed, "read logs for %s: %v", v.Name, err)
			}
			offsets[v.Name] = int64(len(data))
			lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
			if tailN >= 0 && len(lines) > tailN {
				lines = lines[len(lines)-tailN:]
			}
			for _, line := range lines {
				if line != "" {
					vm.PrintConsoleLine(line, timestamps)
				}
			}
		}
		if !follow {
			return nil
		}
		// -f/--follow: stream new console lines until every service VM
		// has exited (Ctrl-C also stops, as in Docker).
		for {
			alive := false
			for _, v := range vms {
				if cur, err := vm.Load(v.Name); err == nil &&
					(cur.State == "running" || cur.State == "paused") {
					alive = true
				}
				f, err := os.Open(vm.ConsolePath(v.Name))
				if err != nil {
					continue
				}
				if st, serr := f.Stat(); serr == nil && st.Size() < offsets[v.Name] {
					offsets[v.Name] = 0 // rotated/truncated
					partials[v.Name] = ""
				}
				_, _ = f.Seek(offsets[v.Name], 0)
				chunk := make([]byte, 32*1024)
				n, _ := f.Read(chunk)
				f.Close()
				if n <= 0 {
					continue
				}
				offsets[v.Name] += int64(n)
				buf := partials[v.Name] + string(chunk[:n])
				for {
					i := strings.IndexByte(buf, '\n')
					if i < 0 {
						break
					}
					if buf[:i] != "" {
						vm.PrintConsoleLine(buf[:i], timestamps)
					}
					buf = buf[i+1:]
				}
				partials[v.Name] = buf
			}
			if !alive {
				for _, v := range vms {
					if partials[v.Name] != "" {
						vm.PrintConsoleLine(partials[v.Name], timestamps)
					}
				}
				return nil
			}
			time.Sleep(250 * time.Millisecond)
		}
	}
	return nil
}

// vmNameFor is the VM name of a service: container_name wins, else PROJECT-SERVICE.
func vmNameFor(project string, s service) string {
	if s.ContainerName != "" {
		return s.ContainerName
	}
	return project + "-" + s.Name
}

// up starts every service in dependency order. A VM that exists is started; a new one is created.
// expandReplicas turns deploy.replicas: N into N service copies
// named PROJECT-SERVICE-001..NNN (via ContainerName), each labelled
// with its replica group/index. Dependencies still order by the
// original service name; every replica of a dependency starts
// before dependents because expansion preserves service grouping.
func expandReplicas(project string, services []service) ([]service, error) {
	var out []service
	for _, s := range services {
		if s.Replicas <= 1 {
			out = append(out, s)
			continue
		}
		if len(s.Ports) > 0 {
			return nil, errs.Fail(errs.ExitUsage,
				"service %s: deploy.replicas > 1 cannot publish host ports (every replica would bind the same port)", s.Name)
		}
		if s.ContainerName != "" {
			return nil, errs.Fail(errs.ExitUsage,
				"service %s: container_name cannot be combined with deploy.replicas > 1", s.Name)
		}
		base := project + "-" + s.Name
		for i := 1; i <= s.Replicas; i++ {
			cp := s
			cp.ContainerName = vm.ReplicaName(base, i)
			cp.ReplicaIndex = i
			cp.Hostname = cp.ContainerName
			out = append(out, cp)
		}
	}
	return out, nil
}

func up(file, project string, services []service, declaredVolumes map[string]bool, c vm.Cmds) error {
	expanded, err := expandReplicas(project, services)
	if err != nil {
		return err
	}
	// Order by original service names, then expand within groups:
	// order() keys on Name, so order the unexpanded list and map
	// each service to its replicas in that sequence.
	orderedSvc, err := order(services)
	if err != nil {
		return err
	}
	byService := map[string][]service{}
	for _, s := range expanded {
		byService[s.Name] = append(byService[s.Name], s)
	}
	var ordered []service
	for _, s := range orderedSvc {
		ordered = append(ordered, byService[s.Name]...)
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
			s.Image, err = buildService(s, file, project, false)
			if err != nil {
				return err
			}
		}
		if v, err := vm.Load(vmName); err == nil {
			if v.Image != s.Image {
				util.Outf("%s  exists with image %s (compose file says %s); not recreating — use compose down/up to apply", vmName, v.Image, s.Image)
			}
			if drift := serviceDrift(v, s); len(drift) > 0 {
				util.Logf("warn  %s config drift (%s) not applied to existing VM; use compose down/up to recreate", vmName, strings.Join(drift, ", "))
			}
			if err := checkAttachable(s, vmName); err != nil {
				return err
			}
			applyServiceRecord(v, s)
			_ = vm.Save(v)
			if v.State == "running" || v.State == "paused" {
				if err := attachNetworks(s, vmName); err != nil {
					return err
				}
				util.Outf("%s  already running", vmName)
				continue
			}
			if err := c.StartVM(v, false); err != nil {
				return err
			}
			if err := attachNetworks(s, vmName); err != nil {
				return err
			}
			util.Outf("%s  started", vmName)
			continue
		}
		// Only top-level declared volumes are created on up.
		// An undeclared named volume is a plain error.
		for _, vol := range s.NamedVolumes {
			if _, err := volume.Load(vol); err != nil {
				if !declaredVolumes[vol] {
					return errs.Fail(errs.ExitUsage, "service %s: volume %q is not declared under top-level volumes: and does not exist (koto never auto-creates undeclared volumes); declare it or create it: koto volume create %s", s.Name, vol, vol)
				}
				util.Outf("creating volume %s", vol)
				if err := volume.Group([]string{"create", vol}, volume.Hooks{}); err != nil {
					return err
				}
			}
		}
		if err := checkAttachable(s, vmName); err != nil {
			return err
		}
		if err := vm.RunCmd(runArgs(project, s), true, c); err != nil {
			return err
		}
		if v, err := vm.Load(vmName); err == nil {
			applyServiceRecord(v, s)
			_ = vm.Save(v)
		}
		if err := attachNetworks(s, vmName); err != nil {
			return err
		}
	}
	// Scale-down: remove numbered replicas beyond deploy.replicas.
	for _, s := range services {
		desired := s.Replicas
		if desired < 1 {
			desired = 1
		}
		base := project + "-" + s.Name
		var existing []string
		byVM := map[string]*vm.KotoVM{}
		for _, v := range vm.List() {
			if v.Labels["com.koto.project"] == project && v.Labels["com.koto.service"] == s.Name {
				existing = append(existing, v.Name)
				byVM[v.Name] = v
			}
		}
		_, remove := vm.ReplicaDelta(base, desired, existing)
		for _, name := range remove {
			v := byVM[name]
			detachNetworks(name)
			vm.CleanupVM(v)
			util.Outf("%s  scaled down (replicas: %d)", name, desired)
		}
	}
	return nil
}

// runArgs translates a service into `koto run` arguments.
func runArgs(project string, s service) []string {
	rargs := []string{"-d", "--name", vmNameFor(project, s),
		"--label", "com.koto.project=" + project,
		"--label", "com.koto.service=" + s.Name}
	if s.ReplicaIndex > 0 {
		rargs = append(rargs, "--label", "koto.replica.group="+project+"-"+s.Name,
			"--label", "koto.replica.index="+strconv.Itoa(s.ReplicaIndex))
	}
	keys := make([]string, 0, len(s.Labels))
	for k := range s.Labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		rargs = append(rargs, "--label", k+"="+s.Labels[k])
	}
	composeLabels := serviceLabels(s)
	keys = keys[:0]
	for k := range composeLabels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		rargs = append(rargs, "--label", k+"="+composeLabels[k])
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
	for _, sn := range s.Networks {
		if sn.Name != s.Network && sn.Name != "default" {
			rargs = append(rargs, "--extra-network", sn.Name)
		}
	}
	if s.NetworkingMode != "" {
		rargs = append(rargs, "--networking", s.NetworkingMode)
		for _, a := range s.AllowOut {
			rargs = append(rargs, "--allow-out", a)
		}
		for _, a := range s.AllowIn {
			rargs = append(rargs, "--allow-in", a)
		}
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

// serviceLabels is the compose state persisted on the VM record as labels:
// every attached network with its aliases, and the healthcheck timing.
// (The healthcheck command itself persists in vm.HealthCheck.)
func serviceLabels(s service) map[string]string {
	labels := map[string]string{}
	if len(s.Networks) > 0 {
		names := make([]string, 0, len(s.Networks))
		for _, sn := range s.Networks {
			names = append(names, sn.Name)
			if len(sn.Aliases) > 0 {
				labels["com.koto.network."+sn.Name+".aliases"] = strings.Join(sn.Aliases, ",")
			}
		}
		labels["com.koto.networks"] = strings.Join(names, ",")
	}
	if s.Healthcheck != "" {
		labels["com.koto.healthcheck.interval"] = s.HealthInterval.String()
		labels["com.koto.healthcheck.timeout"] = s.HealthTimeout.String()
		labels["com.koto.healthcheck.retries"] = strconv.Itoa(s.HealthRetries)
		labels["com.koto.healthcheck.start_period"] = s.HealthStartPeriod.String()
	}
	return labels
}

// applyServiceRecord persists the healthcheck and compose labels on a VM,
// dropping stale com.koto.network.*.aliases / healthcheck labels first.
func applyServiceRecord(v *vm.KotoVM, s service) {
	if s.Healthcheck != "" {
		v.HealthCheck = s.Healthcheck
	}
	if v.Labels == nil {
		v.Labels = map[string]string{}
	}
	for k := range v.Labels {
		if strings.HasPrefix(k, "com.koto.healthcheck.") ||
			strings.HasPrefix(k, "com.koto.network.") && strings.HasSuffix(k, ".aliases") {
			delete(v.Labels, k)
		}
	}
	delete(v.Labels, "com.koto.networks")
	for k, val := range serviceLabels(s) {
		v.Labels[k] = val
	}
}

func loadServiceNetwork(name string) (*network.Network, error) {
	// No auto-created default network: every named network must
	// already exist (plain error at the call site otherwise).
	return network.Load(name)
}

// checkAttachable verifies every network of s exists and none of its aliases
// is already claimed by another VM on that network.
func checkAttachable(s service, vmName string) error {
	for _, sn := range s.Networks {
		n, err := loadServiceNetwork(sn.Name)
		if err != nil {
			return errs.Fail(errs.ExitUsage,
				"service %s: network %q does not exist; create it with: koto network create %s", s.Name, sn.Name, sn.Name)
		}
		for other, aliases := range n.Aliases {
			if other == vmName {
				continue
			}
			for _, a := range aliases {
				if util.ContainsString(sn.Aliases, a) {
					return errs.Fail(errs.ExitUsage,
						"service %s: alias %q on network %q is already used by vm %s", s.Name, a, sn.Name, other)
				}
			}
		}
	}
	return nil
}

// attachNetworks persists membership/aliases on each network record.
// Guest NICs: primary eth0 via `koto run --network`, secondary eth1+
// via `--extra-network` (real tap/IP/guest config, see vm.RunCmd).
func attachNetworks(s service, vmName string) error {
	if err := checkAttachable(s, vmName); err != nil {
		return err
	}
	for _, sn := range s.Networks {
		n, err := loadServiceNetwork(sn.Name)
		if err != nil {
			return err
		}
		n.Members = util.AppendUnique(n.Members, vmName)
		if len(sn.Aliases) > 0 {
			if n.Aliases == nil {
				n.Aliases = map[string][]string{}
			}
			n.Aliases[vmName] = append([]string{}, sn.Aliases...)
		} else {
			delete(n.Aliases, vmName)
		}
		if err := network.Save(n); err != nil {
			return errs.Fail(errs.ExitFailed, "attach %s to network %s: %v", vmName, sn.Name, err)
		}
	}
	return nil
}

// detachNetworks removes a VM's membership and aliases from every network.
func detachNetworks(vmName string) {
	for _, n := range network.List() {
		changed := false
		if util.ContainsString(n.Members, vmName) {
			n.Members = util.RemoveString(n.Members, vmName)
			changed = true
		}
		if _, ok := n.Aliases[vmName]; ok {
			delete(n.Aliases, vmName)
			changed = true
		}
		if changed {
			_ = network.Save(n)
		}
	}
}

// healthProbe runs one healthcheck command in the guest, bounded by timeout.
// A var so tests can substitute a fake guest.
var healthProbe = func(v *vm.KotoVM, command []string, timeout time.Duration) error {
	type result struct {
		code int
		out  string
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		code, out, err := guestagent.ExecCapture(v, command, nil, "")
		ch <- result{code, out, err}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			return r.err
		}
		if r.code != 0 {
			return errs.Fail(errs.ExitFailed, "exit %d: %s", r.code, strings.TrimSpace(r.out))
		}
		return nil
	case <-time.After(timeout):
		// The guest exec has no cancellation; its goroutine ends when the
		// agent eventually answers. The probe itself counts as failed.
		return errs.Fail(errs.ExitFailed, "healthcheck timed out after %s", timeout)
	}
}

// waitDependency polls a dependency VM for a depends_on condition.
// service_healthy with a healthcheck probes the guest honouring the
// healthcheck timing: failures inside start_period (from VM start) do not
// count, probes repeat every interval, each bounded by timeout, and
// retries consecutive counted failures fail the wait. Without a
// healthcheck, running is healthy (Docker Compose behaviour).
func waitDependency(project string, dep service, cond string) error {
	name := vmNameFor(project, dep)
	if cond == "service_healthy" && dep.Healthcheck != "" {
		return waitHealthy(name, dep)
	}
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

func waitHealthy(name string, dep service) error {
	interval, timeout, retries := dep.HealthInterval, dep.HealthTimeout, dep.HealthRetries
	if interval <= 0 {
		interval = 30 * time.Second
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if retries < 1 {
		retries = 3
	}
	command := strings.Fields(dep.Healthcheck)
	deadline := time.Now().Add(dep.HealthStartPeriod +
		time.Duration(retries)*(interval+timeout) + interval)
	failures := 0
	var lastErr error
	probed := false
	for {
		v, err := vm.Load(name)
		if err != nil {
			return err
		}
		if v.State == "exited" {
			return errs.Fail(errs.ExitFailed, "dependency %s exited before becoming healthy", dep.Name)
		}
		probed = v.State == "running"
		if probed {
			if err := healthProbe(v, command, timeout); err == nil {
				return nil
			} else {
				lastErr = err
				// Failures during start_period (measured from VM start)
				// do not count toward retries.
				inStart := false
				if started, perr := time.Parse(time.RFC3339, v.StartedAt); perr == nil {
					inStart = time.Now().Before(started.Add(dep.HealthStartPeriod))
				}
				if !inStart {
					failures++
					if failures >= retries {
						return errs.Fail(errs.ExitFailed,
							"dependency %s is unhealthy after %d healthcheck failure(s): %v", dep.Name, failures, lastErr)
					}
				}
			}
		}
		if time.Now().After(deadline) {
			return errs.Fail(errs.ExitFailed, "timed out waiting for dependency %s to become healthy: %v", dep.Name, lastErr)
		}
		if probed {
			time.Sleep(interval)
		} else {
			time.Sleep(250 * time.Millisecond)
		}
	}
}

// buildService builds the image of a service and returns its name.
func buildService(s service, file, project string, jsonProgress bool) (string, error) {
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
	if jsonProgress {
		args = []string{"--json", "-t", img, context}
	}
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

// serviceDrift lists compose fields that differ from the existing VM record
// and would silently not apply on up.
func serviceDrift(v *vm.KotoVM, s service) []string {
	var drift []string
	if s.CPUs > 0 && v.CPUs != s.CPUs {
		drift = append(drift, "cpus")
	}
	if len(s.Ports) != len(v.Ports) {
		drift = append(drift, "ports")
	}
	if len(s.Env) > 0 {
		have := map[string]bool{}
		for _, e := range v.Env {
			have[e] = true
		}
		for _, e := range s.Env {
			if !have[e] {
				drift = append(drift, "env")
				break
			}
		}
	}
	if len(s.Command) > 0 && strings.Join(v.Command, " ") != strings.Join(s.Command, " ") {
		drift = append(drift, "command")
	}
	return drift
}
