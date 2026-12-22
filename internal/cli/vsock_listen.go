package cli

import (
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/errs"
)

// Firecracker vsock has two directions over the host UDS:
//
//   - host-initiated (koto vm vsock connect): dial the UDS, send
//     "CONNECT <port>\n", then stream to the guest listener;
//   - guest-initiated (koto vm vsock listen): the guest connects to
//     CID 2 (host) port N, and Firecracker dials the host unix
//     socket at "<uds_path>_<N>". The host side must already be
//     listening on that socket or the guest connection is refused.
//
// VsockListen is the host side of the second direction.

// ParseVsockPort checks a vsock port number (1 to 65535).
func ParseVsockPort(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 65535 {
		return 0, errs.Fail(errs.ExitUsage, "invalid vsock port %q (want 1..65535)", s)
	}
	return n, nil
}

// VsockListenPath returns the host unix socket Firecracker dials
// when the guest connects to host port: "<uds_path>_<port>".
func VsockListenPath(udsPath string, port int) string {
	return fmt.Sprintf("%s_%d", udsPath, port)
}

// VsockListen listens on VsockListenPath(udsPath, port) for one
// guest-initiated vsock connection and streams it to in/out, like
// vsock connect in the other direction. It returns when the guest
// closes the stream or in reaches EOF. The socket file is removed
// on return. A stale socket from a dead listener is replaced; a
// live listener or a non-socket file at the path is an error, never
// silently unlinked.
func VsockListen(udsPath string, port int, in io.Reader, out io.Writer) error {
	if udsPath == "" {
		return errs.Fail(errs.ExitUsage, "vsock listen: empty vsock UDS path")
	}
	if port < 1 || port > 65535 {
		return errs.Fail(errs.ExitUsage, "invalid vsock port %d (want 1..65535)", port)
	}
	path := VsockListenPath(udsPath, port)
	if len(path) > 107 { // sun_path is 108 bytes including the NUL
		return errs.Fail(errs.ExitUsage, "vsock listen socket path too long (%d bytes, max 107): %s", len(path), path)
	}
	if st, err := os.Lstat(path); err == nil {
		if st.Mode()&os.ModeSocket == 0 {
			return errs.Fail(errs.ExitFailed, "vsock listen: %s exists and is not a socket; refusing to remove it", path)
		}
		if conn, derr := net.DialTimeout("unix", path, 200*time.Millisecond); derr == nil {
			_ = conn.Close()
			return errs.Fail(errs.ExitFailed, "vsock listen: %s is already being listened on", path)
		}
		if err := os.Remove(path); err != nil { // stale socket, dead listener
			return errs.Fail(errs.ExitHost, "vsock listen: remove stale socket %s: %v", path, err)
		}
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return errs.Fail(errs.ExitHost, "vsock listen on %s: %v", path, err)
	}
	defer func() {
		_ = ln.Close()
		_ = os.Remove(path)
	}()
	_ = os.Chmod(path, 0o600)
	fmt.Fprintf(os.Stderr, "listening for guest vsock connection on %s (guest: connect CID 2 port %d)\n", path, port)
	conn, err := ln.Accept()
	if err != nil {
		return errs.Fail(errs.ExitHost, "vsock listen accept: %v", err)
	}
	defer conn.Close()
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(conn, in)
		if uc, ok := conn.(*net.UnixConn); ok {
			_ = uc.CloseWrite()
		}
		close(done)
	}()
	_, copyErr := io.Copy(out, conn)
	_ = conn.Close()
	<-done
	if copyErr != nil && !isVsockClosedErr(copyErr) {
		return errs.Fail(errs.ExitFailed, "vsock listen stream: %v", copyErr)
	}
	return nil
}

func isVsockClosedErr(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "closed") ||
		strings.Contains(err.Error(), "broken pipe") ||
		strings.Contains(err.Error(), "connection reset"))
}
