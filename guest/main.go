// Command koto-init is PID 1 inside the microVM. It is built with CGO_ENABLED=0,
// is copied into every image as /koto-init, and imports only agentproto from koto.
package main

import "os"

func main() {
	os.Exit(runInit())
}
