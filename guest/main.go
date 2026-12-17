// Command koto-init is PID 1 inside the microVM. It is built with CGO_ENABLED=0,
// is copied into every image as /koto-init, and runs guestinit.RunInit.
package main

import (
	"os"

	"github.com/coffeeinit/koto/internal/guestinit"
)

func main() {
	os.Exit(guestinit.RunInit())
}
