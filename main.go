// Command koto is the Docker-style CLI for Firecracker microVMs.
// main selects nothing itself: it re-runs under sudo when needed, calls the
// command table in dispatch.go, and turns the result into an exit code.
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/yourorg/koto/internal/cli"
	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/host"
	"github.com/yourorg/koto/internal/util"
)

// Version and BuildTime are set with -ldflags by the Makefile.
var (
	Version   = "0.15.0"
	BuildTime = "unknown"
)

func main() {
	host.KotoVersion = Version
	cli.Elevate()
	err := dispatch(os.Args[1:])
	if err == nil {
		return
	}
	var he errs.HelpError
	if errors.As(err, &he) {
		fmt.Print(he.Usage)
		return
	}
	var ee errs.ExitError
	if errors.As(err, &ee) {
		if ee.Msg != "" {
			util.Logf("%s", ee.Msg)
		}
		os.Exit(ee.Code)
	}
	util.Logf("%v", err)
	os.Exit(errs.ExitFailed)
}
