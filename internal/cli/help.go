package cli

import (
	"fmt"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
)

// CmdHelp prints the root help, or the help for one command.
func CmdHelp(rest []string) error {
	if len(rest) == 0 || rest[0] == "--help" || rest[0] == "-h" {
		fmt.Print(RootHelp)
		return nil
	}
	key := strings.Join(rest, " ")
	if u, ok := UsageByCmd[key]; ok {
		fmt.Print(u)
		return nil
	}
	if u, ok := UsageByCmd[rest[0]]; ok {
		fmt.Print(u)
		return nil
	}
	return errs.Fail(errs.ExitUsage, "no help for %q. Run koto help.", key)
}

// PlannedGroup handles a noun whose verbs are all specified but not built.
func PlannedGroup(name, verbs, when string, rest []string) error {
	usage := fmt.Sprintf(PlannedGroupUsage, name, verbs, name, when)
	if len(rest) == 0 || rest[0] == "-h" || rest[0] == "--help" || rest[0] == "help" {
		fmt.Print(usage)
		return nil
	}
	verb := rest[0]
	for _, v := range strings.Split(verbs, "|") {
		if v == verb {
			return errs.NotBuilt("koto "+name+" "+verb, "")
		}
	}
	return errs.Fail(errs.ExitUsage, UnknownGroupCommand, name, verb, name, verbs)
}
