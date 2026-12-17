package image

import "github.com/coffeeinit/koto/internal/config"

// kernelPathFn is a seam so this package reads the kernel path from one place.
var kernelPathFn = config.KernelPath
