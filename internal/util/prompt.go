package util

import (
	"bufio"
	"os"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
)

// Confirm asks the user to type y before a destructive step.
// With force set, it returns at once. Without a terminal it refuses.
func Confirm(force bool, prompt string) error {
	if force {
		return nil
	}
	fi, err := os.Stdin.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return errs.Fail(errs.ExitFailed, "refusing to %s without confirmation: stdin is not a terminal (use -f to skip the prompt)", prompt)
	}
	Logf("%s [y/N] ", prompt)
	r := bufio.NewReader(os.Stdin)
	line, _ := r.ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return nil
	}
	return errs.Fail(errs.ExitFailed, "aborted")
}
