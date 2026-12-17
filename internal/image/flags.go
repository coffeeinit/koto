package image

import "github.com/coffeeinit/koto/internal/cli"

// newFlagsFor returns a new flag set. It exists so commands in this package share one constructor.
func newFlagsFor() *cli.FlagSpec { return cli.NewFlags() }
