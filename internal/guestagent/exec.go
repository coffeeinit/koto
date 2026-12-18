package guestagent

import (
	"encoding/base64"
	"os"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/agentproto"
	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/vm"
)

// Exec runs a command in the guest and streams its output to this process.
// It returns the exit code of the command.
func Exec(v *vm.KotoVM, argv, env []string, dir string) (int, error) {
	c, err := Dial(v)
	if err != nil {
		return 1, err
	}
	defer c.Close()
	if err := c.Send(agentproto.Msg{Op: "exec", Argv: argv, Env: env, Dir: dir}); err != nil {
		return 1, errs.Fail(errs.ExitFailed, "agent: %v", err)
	}
	for {
		m, err := c.Recv()
		if err != nil {
			return 1, errs.Fail(errs.ExitFailed, "agent stream ended: %v", err)
		}
		switch m.Type {
		case "stdout", "stderr":
			data, _ := base64.StdEncoding.DecodeString(m.Data)
			if m.Type == "stdout" {
				os.Stdout.Write(data)
			} else {
				os.Stderr.Write(data)
			}
		case "exit":
			return m.Code, nil
		case "error":
			return 1, errs.Fail(errs.ExitFailed, "guest: %s", m.Message)
		}
	}
}

// ExecCapture runs a command in the guest and returns its output as text.
func ExecCapture(v *vm.KotoVM, argv, env []string, dir string) (int, string, error) {
	c, err := Dial(v)
	if err != nil {
		return 1, "", err
	}
	defer c.Close()
	if err := c.Send(agentproto.Msg{Op: "exec", Argv: argv, Env: env, Dir: dir}); err != nil {
		return 1, "", errs.Fail(errs.ExitFailed, "agent: %v", err)
	}
	var output strings.Builder
	for {
		m, err := c.Recv()
		if err != nil {
			return 1, output.String(), errs.Fail(errs.ExitFailed, "agent stream ended: %v", err)
		}
		switch m.Type {
		case "stdout", "stderr":
			data, err := base64.StdEncoding.DecodeString(m.Data)
			if err != nil {
				return 1, output.String(), errs.Fail(errs.ExitFailed, "invalid agent output: %v", err)
			}
			output.Write(data)
		case "exit":
			return m.Code, output.String(), nil
		case "error":
			return 1, output.String(), errs.Fail(errs.ExitFailed, "guest: %s", m.Message)
		}
	}
}

// CmdExec implements koto exec [-w DIR] [-e K=V] NAME COMMAND...
func CmdExec(rest []string) error {
	var workdir string
	var envs []string
	fs := cli.NewFlags()
	fs.Str("w,workdir", &workdir)
	fs.Slice("e,env", &envs)
	fs.Plan("i,t,interactive,tty,u,user", "Interactive exec (-it) and --user are specified for v1 but not built yet; koto exec NAME COMMAND works.")
	fs.StopAtPositional()
	args, err := fs.Parse(rest, cli.UsageByCmd["exec"])
	if err != nil {
		return err
	}
	if len(args) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto exec [-w DIR] [-e K=V] NAME COMMAND...")
	}
	v, err := vm.Load(args[0])
	if err != nil {
		return err
	}
	command := args[1:]
	if len(command) > 0 && command[0] == "--" {
		command = command[1:]
	}
	if len(command) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto exec [-w DIR] [-e K=V] NAME COMMAND...")
	}
	code, err := Exec(v, command, envs, workdir)
	if err != nil {
		return err
	}
	if code != 0 {
		return errs.ExitError{Code: code}
	}
	return nil
}

// CmdHealth implements koto vm health NAME and koto vm wait-healthy NAME.
func CmdHealth(rest []string) error {
	wait := len(rest) > 0 && rest[0] == "wait-healthy"
	if len(rest) > 0 && (rest[0] == "health" || rest[0] == "wait-healthy") {
		rest = rest[1:]
	}
	if len(rest) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm health NAME")
	}
	v, err := vm.Load(rest[0])
	if err != nil {
		return err
	}
	if v.HealthCheck == "" {
		return errs.Fail(errs.ExitFailed, "vm %s has no health check; configure one with koto vm health-check set", v.Name)
	}
	if v.State != "running" {
		return errs.Fail(errs.ExitFailed, "vm %s is %s; health checks require a running VM", v.Name, v.State)
	}
	command := strings.Fields(v.HealthCheck)
	if len(command) == 0 {
		return errs.Fail(errs.ExitFailed, "vm %s has an empty health check", v.Name)
	}
	for {
		code, output, err := ExecCapture(v, command, nil, "")
		if err == nil && code == 0 {
			os.Stdout.WriteString("healthy\n")
			return nil
		}
		if !wait {
			if err != nil {
				return errs.Fail(errs.ExitFailed, "health check failed: %v", err)
			}
			return errs.Fail(errs.ExitFailed, "unhealthy (exit %d): %s", code, strings.TrimSpace(output))
		}
		time.Sleep(2 * time.Second)
	}
}
