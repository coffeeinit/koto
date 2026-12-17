// Command koto is the Docker-style CLI for Firecracker v1.19.0-dev microVMs.
// When invoked as /koto-init (or as guest PID 1 inside the microVM), it boots
// the embedded vsock guest agent and workload reaper directly.
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/guestinit"
	"github.com/coffeeinit/koto/internal/host"
	"github.com/coffeeinit/koto/internal/util"
)

// Version and BuildTime are set with -ldflags by the Makefile / release workflow.
var (
	Version   = "1.0.0"
	BuildTime = "unknown"
)

func main() {
	if filepath.Base(os.Args[0]) == "koto-init" || os.Getpid() == 1 {
		os.Exit(guestinit.RunInit())
	}
	host.KotoVersion = Version
	host.BuildTime = BuildTime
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
