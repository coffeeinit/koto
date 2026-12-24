// Command koto is the Docker-style CLI for Firecracker v1.19.0 microVMs.
// Guest boot is official Firecracker: kernel + rootfs /sbin/init (or boot_args init=).
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/host"
	"github.com/coffeeinit/koto/internal/util"
)

// Version and BuildTime are set with -ldflags by the Makefile / release workflow.
var (
	Version   = "1.0.0-beta.2"
	BuildTime = "unknown"
)

func main() {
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
		reportError(ee.Code, ee.Msg)
		os.Exit(ee.Code)
	}
	reportError(errs.ExitFailed, err.Error())
	os.Exit(errs.ExitFailed)
}

// reportError prints a human error, or structured JSON on stderr when
// KOTO_JSON_ERRORS=1 (for UI/backend callers): {"error":"...","code":N}.
func reportError(code int, msg string) {
	if msg == "" {
		return
	}
	if os.Getenv("KOTO_JSON_ERRORS") == "1" {
		b, _ := json.Marshal(map[string]any{"error": msg, "code": code})
		fmt.Fprintln(os.Stderr, string(b))
		return
	}
	util.Logf("%s", msg)
}
