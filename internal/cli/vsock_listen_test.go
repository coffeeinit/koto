package cli

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestVsockListenGuestInitiated(t *testing.T) {
	uds := filepath.Join(t.TempDir(), "vsock.sock")
	out := &syncBuffer{}
	errCh := make(chan error, 1)
	go func() { errCh <- VsockListen(uds, 5000, strings.NewReader("ping"), out) }()

	// Firecracker dials "<uds>_<port>" when the guest connects to
	// host CID 2 port 5000; simulate that dial.
	path := VsockListenPath(uds, 5000)
	if path != uds+"_5000" {
		t.Fatalf("listen path = %q", path)
	}
	var conn net.Conn
	deadline := time.Now().Add(5 * time.Second)
	for {
		var err error
		conn, err = net.DialTimeout("unix", path, time.Second)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("dial listener: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	buf := make([]byte, 4)
	if _, err := conn.Read(buf); err != nil || string(buf) != "ping" {
		t.Fatalf("guest read %q err=%v, want ping", buf, err)
	}
	if _, err := conn.Write([]byte("pong")); err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("VsockListen: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("VsockListen did not return after guest close")
	}
	if out.String() != "pong" {
		t.Errorf("host received %q, want pong", out.String())
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("listen socket not cleaned up (err=%v)", err)
	}
}

func TestVsockListenRejects(t *testing.T) {
	dir := t.TempDir()
	uds := filepath.Join(dir, "vsock.sock")
	if err := VsockListen(uds, 0, strings.NewReader(""), &syncBuffer{}); err == nil {
		t.Error("port 0 accepted")
	}
	if err := VsockListen("", 5000, strings.NewReader(""), &syncBuffer{}); err == nil {
		t.Error("empty UDS accepted")
	}
	// A regular file at the listen path is never unlinked.
	if err := os.WriteFile(VsockListenPath(uds, 5000), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := VsockListen(uds, 5000, strings.NewReader(""), &syncBuffer{}); err == nil {
		t.Error("regular file at listen path accepted")
	}
	if data, _ := os.ReadFile(VsockListenPath(uds, 5000)); string(data) != "keep" {
		t.Error("regular file at listen path was removed")
	}
	if _, err := ParseVsockPort("65536"); err == nil {
		t.Error("port 65536 accepted")
	}
	if p, err := ParseVsockPort("1024"); err != nil || p != 1024 {
		t.Errorf("ParseVsockPort(1024) = %d, %v", p, err)
	}
}
