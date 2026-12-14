package compose

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/yourorg/koto/internal/cli"
	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/image"
	"github.com/yourorg/koto/internal/supervisor"
	"github.com/yourorg/koto/internal/util"
	"github.com/yourorg/koto/internal/vm"
)

// Group implements koto compose <verb>.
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
	var lf cli.ListFlags
	fs := cli.NewFlags()
	fs.Str("f,file", &file)
	fs.Str("p,project-name,project", &project)
	cli.AddListFlags(fs, &lf)
	if verb == "exec" {
		fs.StopAtPositional()
	}
	args, err := fs.Parse(rest[1:], cli.UsageByCmd["compose"])
	if err != nil {
		return err
	}
	if verb == "exec" {
		if len(args) < 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto compose exec SERVICE COMMAND...")
		}
	} else if len(args) > 0 {
		return errs.Fail(errs.ExitUsage, "compose %s takes no positional arguments", verb)
	}
	if file == "" {
		for _, cand := range []string{"compose.yaml", "compose.yml", "koto-compose.yml"} {
			if util.FileExists(cand) {
				file = cand
				break
			}
		}
		if file == "" {
			return errs.Fail(errs.ExitUsage, "no compose file found (compose.yaml, compose.yml or koto-compose.yml); use -f FILE")
		}
	}
	if project == "" {
		cwd, _ := os.Getwd()
		project = strings.ToLower(filepath.Base(cwd))
		if err := util.ValidName("project", project); err != nil {
			return errs.Fail(errs.ExitUsage, "cannot derive a project name from the directory; use -p PROJECT")
		}
	}
	projectVMs := func() []*vm.KotoVM {
		var out []*vm.KotoVM
		for _, v := range vm.List() {
			if v.Labels["com.koto.project"] == project {
				out = append(out, v)
			}
		}
		return out
	}
	switch verb {
	case "up":
		return up(file, project, c)
	case "config":
		services, err := loadFile(file)
		if err != nil {
			return err
		}
		if _, err := order(services); err != nil {
			return err
		}
		objs := make([]any, 0, len(services))
		for _, s := range services {
			objs = append(objs, s)
		}
		return cli.InspectObjects(objs, "")
	case "build", "pull":
		services, err := loadFile(file)
		if err != nil {
			return err
		}
		if _, err := order(services); err != nil {
			return err
		}
		for _, s := range services {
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
			for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
				if line != "" {
					vm.PrintConsoleLine(line, false)
				}
			}
		}
		return nil
	}
	return nil
}

// up starts every service in dependency order. A VM that exists is started; a new one is created.
func up(file, project string, c vm.Cmds) error {
	services, err := loadFile(file)
	if err != nil {
		return err
	}
	ordered, err := order(services)
	if err != nil {
		return err
	}
	for _, s := range ordered {
		vmName := project + "-" + s.Name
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
		rargs := []string{"-d", "--name", vmName,
			"--label", "com.koto.project=" + project,
			"--label", "com.koto.service=" + s.Name}
		for k, v := range s.Labels {
			rargs = append(rargs, "--label", k+"="+v)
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
		if s.CPUs > 0 {
			rargs = append(rargs, "--cpus", strconv.Itoa(s.CPUs))
		}
		if s.Memory != "" {
			rargs = append(rargs, "--memory", s.Memory)
		}
		if s.Restart != "" {
			rargs = append(rargs, "--restart", s.Restart)
		}
		rargs = append(rargs, s.Image)
		rargs = append(rargs, s.Command...)
		if err := vm.RunCmd(rargs, true, c); err != nil {
			return err
		}
	}
	return nil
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
	args := []string{"-t", img}
	if s.BuildDockerfile != "" {
		dockerfile := s.BuildDockerfile
		if !filepath.IsAbs(dockerfile) {
			dockerfile = filepath.Join(context, dockerfile)
		}
		args = append(args, "-f", dockerfile)
	}
	args = append(args, context)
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
	args, err := fs.Parse(rest, "usage: koto diff -f FILE")
	if err != nil {
		return err
	}
	if len(args) != 0 || file == "" {
		return errs.Fail(errs.ExitUsage, "usage: koto diff -f FILE")
	}
	return Group([]string{"config", "-f", file}, c)
}
