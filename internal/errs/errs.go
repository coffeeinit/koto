package errs

import (
	"errors"
	"fmt"
	"strings"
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

// AmbiguousError reports that an ID prefix matches more than one
// object. It is distinct from NotFound so callers that probe several
// kinds (generic inspect, volume cp) never mask it as "not found"
// and fall through to the wrong kind.
type AmbiguousError struct {
	Kind    string
	Ref     string
	Matches []string // "name (short-id)" per match
}

func (e AmbiguousError) Error() string {
	return fmt.Sprintf("%s ID %q is ambiguous: matches %s; use a longer ID or the name",
		e.Kind, e.Ref, strings.Join(e.Matches, ", "))
}

// IsAmbiguous reports whether err is an AmbiguousError.
func IsAmbiguous(err error) bool {
	var ae AmbiguousError
	return errors.As(err, &ae)
}

// Ambiguous builds an AmbiguousError.
func Ambiguous(kind, ref string, matches []string) error {
	return AmbiguousError{Kind: kind, Ref: ref, Matches: matches}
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
	var ae AmbiguousError
	if errors.As(err, &ae) {
		return ExitFailed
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

// notFoundHints tells the user how to list objects of each kind, so a
// typo'd name or stale ID prefix is self-correcting.
var notFoundHints = map[string]string{
	"vm":          "koto ps -a lists VMs (name or unique ID prefix accepted)",
	"volume":      "koto volume ls lists volumes (name or unique ID prefix accepted)",
	"network":     "koto network ls lists networks (name or unique ID prefix accepted)",
	"kernel":      "koto kernel ls lists kernels (name or unique ID prefix accepted)",
	"snapshot":    "koto snapshot ls lists snapshots (vm/label or unique ID prefix accepted)",
	"image":       "koto images lists images",
	"object":      "koto ps -a, koto volume ls, koto network ls, koto kernel ls and koto snapshot ls list objects",
	"manifest":    "pass -f FILE or run from a directory with firecracker.yml",
	"kernel file": "check the path, or install one with koto kernel install NAME --file PATH",
}

// NotFound reports that a named object does not exist, with a
// per-kind hint on how to list what does exist.
func NotFound(kind, name string) error {
	if hint, ok := notFoundHints[kind]; ok {
		return Fail(ExitNotFound, "%s %q not found (%s)", kind, name, hint)
	}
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
