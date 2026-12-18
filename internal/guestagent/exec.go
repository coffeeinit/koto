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
// ExecOptions controls interactive exec.
type ExecOptions struct {
	Stdin bool
	TTY   bool
	User  string
}

// Exec runs a command in the guest and streams its output to this process.
func Exec(v *vm.KotoVM, argv, env []string, dir string) (int, error) {
	return ExecOpts(v, argv, env, dir, ExecOptions{})
}

func ExecOpts(v *vm.KotoVM, argv, env []string, dir string, opts ExecOptions) (int, error) {
	c, err := Dial(v)
	if err != nil {
		return 1, err
	}
	defer c.Close()
	if err := c.Send(agentproto.Msg{Op: "exec", Argv: argv, Env: env, Dir: dir, Stdin: opts.Stdin, TTY: opts.TTY, User: opts.User}); err != nil {
		return 1, errs.Fail(errs.ExitFailed, "agent: %v", err)
	}
	if opts.Stdin || opts.TTY {
		go func() {
			buf := make([]byte, 32*1024)
			for {
				n, err := os.Stdin.Read(buf)
				if n > 0 {
					_ = c.Send(agentproto.Msg{Type: "stdin", Data: base64.StdEncoding.EncodeToString(buf[:n])})
				}
				if err != nil {
					_ = c.Send(agentproto.Msg{Type: "stdin-eof"})
					return
				}
			}
		}()
	}
	for {
		m, err := c.Recv()
		if err != nil {
			return 1, errs.Fail(errs.ExitFailed, "agent stream ended: %v", err)
		}
		switch m.Type {
		case "stdout", "stderr":
			data, err := base64.StdEncoding.DecodeString(m.Data)
			if err != nil {
				return 1, errs.Fail(errs.ExitFailed, "invalid agent output: %v", err)
			}
			if m.Type == "stdout" {
				os.Stdout.Write(data)
			} else {
				os.Stderr.Write(data)
			}
		case "exit":
			return m.Code, nil
		case "error":
			return 1, errs.Fail(errs.ExitFailed, "guest: %s", m.Message)
		default:
			return 1, errs.Fail(errs.ExitFailed, "unexpected agent message type %q", m.Type)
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
		default:
			return 1, output.String(), errs.Fail(errs.ExitFailed, "unexpected agent message type %q", m.Type)
		}
	}
}

// CmdExec implements koto exec [-w DIR] [-e K=V] NAME COMMAND...
func CmdExec(rest []string) error {
	var workdir, user string
	var envs []string
	var interactive, tty bool
	fs := cli.NewFlags()
	fs.Str("w,workdir", &workdir)
	fs.Slice("e,env", &envs)
	fs.Bool("i,interactive", &interactive)
	fs.Bool("t,tty", &tty)
	fs.Str("u,user", &user)
	fs.StopAtPositional()
	args, err := fs.Parse(rest, cli.UsageByCmd["exec"])
	if err != nil {
		return err
	}
	if len(args) < 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageExec)
	}
	for _, e := range envs {
		if k, _, ok := strings.Cut(e, "="); !ok || k == "" || strings.ContainsAny(k, " \t") {
			return errs.Fail(errs.ExitUsage, "invalid --env %q (want K=V)", e)
		}
	}
	if workdir != "" && !strings.HasPrefix(workdir, "/") {
		return errs.Fail(errs.ExitUsage, "invalid --workdir %q (must be an absolute guest path)", workdir)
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
		return errs.Fail(errs.ExitUsage, cli.UsageExec)
	}
	if tty {
		if st, err := os.Stdin.Stat(); err != nil || st.Mode()&os.ModeCharDevice == 0 {
			return errs.Fail(errs.ExitUsage, "exec -t requires a terminal on stdin")
		}
		interactive = true
	}
	code, err := ExecOpts(v, command, envs, workdir, ExecOptions{Stdin: interactive, TTY: tty, User: user})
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
		return errs.Fail(errs.ExitUsage, cli.UsageVmHealth)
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
		// Re-check the VM itself: waiting on a VM that has exited (or been
		// removed) would otherwise poll a dead agent forever.
		cur, lerr := vm.Load(v.Name)
		if lerr != nil {
			return lerr
		}
		if cur.State != "running" {
			return errs.Fail(errs.ExitFailed, "vm %s is %s; it will not become healthy", cur.Name, cur.State)
		}
		v = cur
		time.Sleep(2 * time.Second)
	}
}
