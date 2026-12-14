package image

import "github.com/yourorg/koto/internal/cli"

// newFlagsFor returns a new flag set. It exists so commands in this package share one constructor.
func newFlagsFor() *cli.FlagSpec { return cli.NewFlags() }
