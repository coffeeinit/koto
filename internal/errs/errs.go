package errs

import (
	"errors"
	"fmt"
)

// ExitError carries an exit code and a message to main.
type ExitError struct {
	Code int
	Msg  string
}

func (e ExitError) Error() string {
	if e.Msg != "" {
		return e.Msg
	}
	return fmt.Sprintf("exit %d", e.Code)
}

// CodeOf extracts the process exit code from err (0 for nil or HelpError, 1 for plain errors).
func CodeOf(err error) int {
	if err == nil {
		return ExitOK
	}
	var he HelpError
	if errors.As(err, &he) {
		return ExitOK
	}
	var ee ExitError
	if errors.As(err, &ee) {
		return ee.Code
	}
	return ExitFailed
}

// Fail returns an ExitError with a formatted message.
func Fail(code int, format string, a ...any) error {
	return ExitError{Code: code, Msg: fmt.Sprintf(format, a...)}
}

// NotFound reports that a named object does not exist.
func NotFound(kind, name string) error {
	return Fail(ExitNotFound, "%s %q not found", kind, name)
}

// NotBuilt is the reference rule: "Not built yet -> exit 2 with a clear
// message, never a silent success."
func NotBuilt(what, detail string) error {
	msg := what + " is not built yet (specified in the v1 reference; exit 2 by convention)."
	if detail != "" {
		msg += " " + detail
	}
	return ExitError{Code: ExitUsage, Msg: msg}
}

// HelpError makes main print the usage text and exit with success.
type HelpError struct {
	Usage string
}

func (h HelpError) Error() string { return h.Usage }
