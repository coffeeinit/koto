// Package host holds the host-level commands: info, doctor and version.
package host

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yourorg/koto/internal/cli"
	"github.com/yourorg/koto/internal/config"
	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/fc"
	"github.com/yourorg/koto/internal/util"
)

// KotoVersion is the release version. The build sets it with -ldflags at the top level.
var KotoVersion = "1.0.0"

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
	if util.FileExists(config.KernelPath()) {
		kernel = baseName(config.KernelPath())
	}
	v := map[string]string{
		"Koto":        KotoVersion,
		"GuestInit":   KotoVersion + " (this binary as /koto-init)",
		"Firecracker": fcVer,
		"Kernel":      kernel,
	}
	if asJSON {
		b, _ := json.MarshalIndent(v, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	util.Outf("koto %s", v["Koto"])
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
