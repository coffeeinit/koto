// Package host holds the host-level commands: info, doctor and version.
package host

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/config"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/util"
)

// KotoVersion and BuildTime are set by main via -ldflags at build time.
var (
	KotoVersion = "1.0.0-beta"
	BuildTime   = "unknown"
)

// VersionCmd implements koto version [--json].
func VersionCmd(rest []string) error {
	var asJSON bool
	fs := cli.NewFlags()
	fs.Bool("json", &asJSON)
	args, err := fs.Parse(rest, cli.UsageByCmd["version"])
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return errs.Fail(errs.ExitUsage, "version takes no arguments")
	}
	fcVer := fc.Version()
	if fcVer == "" {
		fcVer = "not installed"
	}
	kernel := "missing"
	kernelPath := config.KernelPath()

	if _, err := os.Stat(kernelPath); err == nil {
		kernel = baseName(kernelPath)
	} else if os.IsPermission(err) {
		kernel = baseName(kernelPath)
	}
	v := map[string]string{
		"Koto":        KotoVersion,
		"BuildTime":   BuildTime,
		"Go":          fmt.Sprintf("%s (%s/%s)", runtime.Version(), runtime.GOOS, runtime.GOARCH),
		"Target":      "Firecracker " + fc.TargetVersion,
		"GuestInit":   KotoVersion + " (/koto-init)",
		"Firecracker": fcVer,
		"Kernel":      kernel,
	}
	if asJSON {
		b, _ := json.MarshalIndent(v, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	util.Outf("koto %s (built %s, %s)", v["Koto"], v["BuildTime"], v["Go"])
	util.Outf("target %s", v["Target"])
	util.Outf("guest init %s", v["GuestInit"])
	util.Outf("firecracker %s", v["Firecracker"])
	util.Outf("kernel %s", v["Kernel"])
	return nil
}

func baseName(p string) string {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}
