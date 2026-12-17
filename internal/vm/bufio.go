package vm

import (
	"bufio"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
)

// newBufReader wraps a reader so that ReadString can be used on it.
func newBufReader(r io.Reader) *bufio.Reader { return bufio.NewReader(r) }

// isClosedErr reports whether an error came from a closed network connection.
func isClosedErr(err error) bool { return errors.Is(err, net.ErrClosed) }

// parseVsockPort checks a vsock port number (1 to 65535).
func parseVsockPort(s string) (int, error) {
	port, err := strconv.Atoi(s)
	if err != nil || port < 1 || port > 65535 {
		return 0, errs.Fail(errs.ExitUsage, "invalid vsock port %q (want 1..65535)", s)
	}
	return port, nil
}

// parsePortID splits HOST or HOST/PROTO. An empty proto means any protocol.
func parsePortID(id string) (int, string, error) {
	hostText, proto, hasProto := strings.Cut(id, "/")
	host, err := strconv.Atoi(hostText)
	if err != nil || host < 1 || host > 65535 || (hasProto && proto != "tcp" && proto != "udp") {
		return 0, "", errs.Fail(errs.ExitUsage, "invalid port ID %q (want HOST or HOST/tcp or HOST/udp)", id)
	}
	if !hasProto {
		proto = ""
	}
	return host, proto, nil
}

