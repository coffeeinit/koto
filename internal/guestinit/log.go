package guestinit

import (
	"fmt"
	"os"
)

// guestLogf writes one line with the koto-init prefix to the console.
func guestLogf(format string, a ...any) {
	fmt.Fprintf(os.Stdout, "koto-init: "+format+"\n", a...)
}
