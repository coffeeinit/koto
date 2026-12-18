package cli

import (
	"os"
	"os/exec"
	"syscall"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

// Elevate re-runs koto as root through sudo, unless the command does not need root.
// sudo asks for the password once.
func Elevate() {
	if os.Geteuid() == 0 || len(os.Args) < 2 || os.Getenv("KOTO_NO_ELEVATE") == "1" {
		return
	}
	switch os.Args[1] {
	case "help", "--help", "-h", "version", "--version":
		return
	}
	sudoPath, err := exec.LookPath("sudo")
	if err != nil {
		util.Logf("koto needs root for this command, and sudo was not found")
		os.Exit(errs.ExitHost)
	}
	args := append([]string{"sudo", "--preserve-env=KOTO_HOME,KOTO_KERNEL,KOTO_TOKEN,KOTO_TOKEN_HOST,KOTO_REGISTRY,KOTO_JSON_ERRORS,KOTO_INSECURE_REGISTRY,KOTO_BUILDER_ROOTFS,KOTO_BUILDER_VM,KOTO_BUILDER_CPUS,KOTO_BUILDER_MEMORY_MIB,KOTO_BUILDER_TIMEOUT,KOTO_SNAPSHOT_EDITOR,KOTO_INIT_BIN,KOTO_GIT_BIN,KOTO_NO_ELEVATE", util.SelfPath()}, os.Args[1:]...)
	if err := syscall.Exec(sudoPath, args, os.Environ()); err != nil {
		util.Logf("cannot run sudo: %v", err)
		os.Exit(errs.ExitHost)
	}
}
