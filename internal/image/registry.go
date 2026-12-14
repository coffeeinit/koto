package image

import (
	"bufio"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/yourorg/koto/internal/cli"
	"github.com/yourorg/koto/internal/config"
	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/state"
	"github.com/yourorg/koto/internal/util"
)

// RegistryGroup implements koto registry <ls|add|inspect|login|logout|rm|search>.
func RegistryGroup(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto registry <ls|add|inspect|login|logout|rm|search>")
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "ls", "list":
		cfg := config.LoadHostConfig()
		if cfg.Registry != "" {
			util.Outf("%s", cfg.Registry)
		}
		return nil
	case "add":
		if len(args) != 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto registry add NAME URL")
		}
		cfg := config.LoadHostConfig()
		cfg.Registry = args[1]
		if err := config.SaveHostConfig(cfg); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		util.Outf("%s", args[0])
		return nil
	case "inspect":
		cfg := config.LoadHostConfig()
		for _, name := range args {
			if cfg.Registry != "" {
				util.Outf("%s %s", name, cfg.Registry)
			}
		}
		return nil
	case "login", "logout", "rm":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto registry %s NAME", verb)
		}
		if verb == "logout" || verb == "rm" {
			t := state.LoadTokens()
			delete(t, args[0])
			if err := state.SaveTokens(t); err != nil {
				return errs.Fail(errs.ExitFailed, "%v", err)
			}
		} else {
			return TokenLogin([]string{args[0]})
		}
		util.Outf("%s", args[0])
		return nil
	case "search":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto registry search TERM")
		}
		util.Outf("registry search %q requires registry API access", args[0])
		return nil
	default:
		return errs.Fail(errs.ExitUsage, "unknown registry command %q", verb)
	}
}

// TokenLogin reads a registry token from stdin and saves it.
// With no name, it lists the saved registries.
func TokenLogin(rest []string) error {
	var username string
	fs := cli.NewFlags()
	fs.Str("username,u", &username)
	args, err := fs.Parse(rest, "usage: koto registry login NAME [--username USER]")
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto registry login NAME")
	}
	tokens := state.LoadTokens()
	switch args[0] {
	case "ls":
		var hosts []string
		for h := range tokens {
			hosts = append(hosts, h)
		}
		sort.Strings(hosts)
		for _, h := range hosts {
			util.Outf("%s\t%s", h, tokens[h].Username)
		}
		return nil
	case "rm":
		if len(args) != 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto token rm REGISTRY")
		}
		delete(tokens, args[1])
		if err := state.SaveTokens(tokens); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		util.Outf("%s", args[1])
		return nil
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto registry login NAME [--username USER]")
	}
	registry := args[0]
	fmt.Fprint(os.Stderr, "Token: ")
	r := bufio.NewReader(os.Stdin)
	line, err := r.ReadString('\n')
	if err != nil && line == "" {
		return errs.Fail(errs.ExitUsage, "no token on stdin (you can also set KOTO_TOKEN)")
	}
	tok := strings.TrimSpace(line)
	if tok == "" {
		return errs.Fail(errs.ExitUsage, "empty token")
	}
	if username == "" {
		username = "koto"
	}
	tokens[registry] = state.RegistryToken{Username: username, Token: tok}
	if err := state.SaveTokens(tokens); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	util.Outf("%s", registry)
	return nil
}
