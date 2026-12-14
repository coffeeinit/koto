// Package util holds shared helpers for files, tools, names, sizes and tar archives.
package util

import (
	"fmt"
	"os"
)

// Logf writes a line to stderr.
func Logf(format string, a ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", a...)
}

// Outf writes a line to stdout.
func Outf(format string, a ...any) {
	fmt.Fprintf(os.Stdout, format+"\n", a...)
}
