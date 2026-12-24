package snapshot

import (
	"encoding/binary"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestFaultPlan(t *testing.T) {
	regions := []GuestRegionMapping{
		{BaseHostVirtAddr: 0x100000, Size: 0x3000, Offset: 0, PageSize: 4096},
		{BaseHostVirtAddr: 0x200000, Size: 0x2000, Offset: 0x3000, PageSize: 4096},
	}
	page, off, zero, err := faultPlan(regions, nil, 0x201234)
	if err != nil || page != 0x201000 || off != 0x4000 || zero {
		t.Fatalf("plan page=%#x off=%#x zero=%v err=%v", page, off, zero, err)
	}
	// Balloon-removed range: zero page, not snapshot contents.
	_, _, zero, err = faultPlan(regions, []removedRange{{0x201000, 0x202000}}, 0x201234)
	if err != nil || !zero {
		t.Fatalf("removed plan zero=%v err=%v", zero, err)
	}
	if _, _, _, err := faultPlan(regions, nil, 0x999000); err == nil {
		t.Fatal("out-of-region fault accepted")
	}
}

func TestValidateRegions(t *testing.T) {
	if err := validateRegions(nil, 4096); err == nil {
		t.Fatal("empty regions accepted")
	}
	if err := validateRegions([]GuestRegionMapping{
		{BaseHostVirtAddr: 0, Size: 8192, Offset: 0, PageSize: 4096},
	}, 4096); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("oversize region err=%v", err)
	}
	if err := validateRegions([]GuestRegionMapping{
		{BaseHostVirtAddr: 0, Size: 4096, Offset: 0, PageSize: 3000},
	}, 4096); err == nil {
		t.Fatal("non-power-of-two page size accepted")
	}
	if err := validateRegions([]GuestRegionMapping{
		{BaseHostVirtAddr: 0, Size: 4096, Offset: 0, PageSize: 4096},
		{BaseHostVirtAddr: 2048, Size: 4096, Offset: 4096, PageSize: 4096},
	}, 8192); err == nil {
		t.Fatal("overlapping regions accepted")
	}
}

func TestParseUffdMsg(t *testing.T) {
	var buf [32]byte
	buf[0] = uffdEventPagefault
	binary.LittleEndian.PutUint64(buf[16:24], 0xdead000)
	m := parseUffdMsg(buf)
	if m.event != uffdEventPagefault || m.address != 0xdead000 {
		t.Fatalf("pagefault msg = %+v", m)
	}
	buf = [32]byte{}
	buf[0] = uffdEventRemove
	binary.LittleEndian.PutUint64(buf[8:16], 0x1000)
	binary.LittleEndian.PutUint64(buf[16:24], 0x3000)
	m = parseUffdMsg(buf)
	if m.start != 0x1000 || m.end != 0x3000 {
		t.Fatalf("remove msg = %+v", m)
	}
}

// TestUFFDHandshakeAndServe drives the handler the way Firecracker
// does: connect, sendmsg region JSON + a real userfaultfd, then fault
// a registered page and check the handler populated it from the mem
// file. Needs userfaultfd permission (root or
// vm.unprivileged_userfaultfd=1); skips where the kernel refuses —
// that part is BLOCKED-no-KVM/host-policy, the protocol above it is
// covered regardless.
func TestUFFDHandshakeAndServe(t *testing.T) {
	dir := t.TempDir()
	memPath := filepath.Join(dir, "mem")
	page := make([]byte, 4096)
	for i := range page {
		page[i] = byte(i % 251)
	}
	if err := os.WriteFile(memPath, page, 0o600); err != nil {
		t.Fatal(err)
	}
	h := &UFFDHandler{
		SocketPath:    filepath.Join(dir, "uffd.sock"),
		MemPath:       memPath,
		AcceptTimeout: 5 * time.Second,
	}
	if err := h.Start(); err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if st, err := os.Stat(h.SocketPath); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("handler socket mode = %v err=%v (want 0600)", st.Mode().Perm(), err)
	}

	// Create a real userfaultfd and register an anonymous page.
	sysUserfaultfd := uintptr(323) // x86_64
	if runtime.GOARCH == "arm64" {
		sysUserfaultfd = 282
	}
	uffdFD, _, errno := syscall.Syscall(sysUserfaultfd, 0, 0, 0)
	if errno != 0 {
		t.Skipf("userfaultfd unavailable (errno %v); BLOCKED host policy", errno)
	}
	uffd := os.NewFile(uffdFD, "uffd")
	defer uffd.Close()
	// UFFDIO_API handshake: api = UFFD_API (0xAA), features = remove events.
	type uffdioAPI struct{ api, features, ioctls uint64 }
	api := uffdioAPI{api: 0xAA, features: 1 << 3 /* UFFD_FEATURE_EVENT_REMOVE */}
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uffdFD, 0xC018AA3F,
		uintptr(unsafe.Pointer(&api))); errno != 0 {
		t.Skipf("UFFDIO_API failed (errno %v); BLOCKED host policy", errno)
	}
	region, err := syscall.Mmap(-1, 0, 4096, syscall.PROT_READ|syscall.PROT_WRITE,
		syscall.MAP_PRIVATE|syscall.MAP_ANONYMOUS)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Munmap(region)
	base := uint64(uintptr(unsafe.Pointer(&region[0])))
	type uffdioRegister struct {
		start, len, mode, ioctls uint64
	}
	reg := uffdioRegister{start: base, len: 4096, mode: 1 /* MISSING */}
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uffdFD, 0xC020AA00,
		uintptr(unsafe.Pointer(&reg))); errno != 0 {
		t.Skipf("UFFDIO_REGISTER failed (errno %v); BLOCKED host policy", errno)
	}

	// Connect as Firecracker and send the handshake with the uffd.
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: h.SocketPath, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	body, _ := json.Marshal([]GuestRegionMapping{
		{BaseHostVirtAddr: base, Size: 4096, Offset: 0, PageSize: 4096},
	})
	rights := syscall.UnixRights(int(uffdFD))
	if _, _, err := conn.WriteMsgUnix(body, rights, nil); err != nil {
		t.Fatal(err)
	}

	// Fault the page; the handler must copy snapshot contents in.
	done := make(chan byte, 1)
	go func() { done <- region[123] }()
	select {
	case got := <-done:
		if got != page[123] {
			t.Fatalf("faulted byte = %d want %d", got, page[123])
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("page fault not served within 5s (handler err=%v)", h.Err())
	}
	if region[4000] != page[4000] {
		t.Fatal("whole page not populated")
	}
}

func TestManagedUFFDRestoreValidation(t *testing.T) {
	v := restoreFixture(t)
	// Uffd with no --mem-path: managed handler socket, mem file checked.
	params, err := validateRestore(v, "snap-1", restoreOptions{memBackend: "Uffd"})
	if err != nil {
		t.Fatalf("managed uffd: %v", err)
	}
	if params.MemBackend.BackendPath != ManagedUFFDSocket(v.Name) {
		t.Fatalf("managed backend path = %s", params.MemBackend.BackendPath)
	}
	// SharedMemfd is a handler socket too, not a regular file.
	params, err = validateRestore(v, "snap-1", restoreOptions{memBackend: "SharedMemfd"})
	if err != nil || params.MemBackend.BackendPath != ManagedUFFDSocket(v.Name) {
		t.Fatalf("managed sharedmemfd: %v %+v", err, params.MemBackend)
	}
	dir := t.TempDir()
	regular := filepath.Join(dir, "memfile")
	if err := os.WriteFile(regular, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := validateRestore(v, "snap-1", restoreOptions{
		memBackend: "SharedMemfd", memPath: regular,
	}); err == nil || !strings.Contains(err.Error(), "not a Unix socket") {
		t.Fatalf("sharedmemfd regular file err = %v", err)
	}
	if _, err := validateRestore(v, "snap-1", restoreOptions{
		memBackend: "Uffd", memPath: "relative.sock",
	}); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("uffd relative socket err = %v", err)
	}
	if _, err := validateRestore(v, "snap-1", restoreOptions{
		memBackend: "Uffd", memPath: filepath.Join(dir, "missing.sock"),
	}); err == nil || !strings.Contains(err.Error(), "built-in handler") {
		t.Fatalf("uffd missing external socket err = %v", err)
	}
}

// TestUFFDHandshakeProtocol covers the wire protocol without a real
// userfaultfd (blocked by container seccomp here): region JSON plus
// SCM_RIGHTS descriptors, socket permissions, and clean shutdown
// when the descriptor stream ends.
func TestUFFDHandshakeProtocol(t *testing.T) {
	dir := t.TempDir()
	memPath := filepath.Join(dir, "mem")
	if err := os.WriteFile(memPath, make([]byte, 8192), 0o600); err != nil {
		t.Fatal(err)
	}
	h := &UFFDHandler{SocketPath: filepath.Join(dir, "uffd.sock"), MemPath: memPath,
		AcceptTimeout: 5 * time.Second}
	if err := h.Start(); err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: h.SocketPath, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	body, _ := json.Marshal([]GuestRegionMapping{
		{BaseHostVirtAddr: 0x100000, Size: 8192, Offset: 0, PageSize: 4096},
	})
	if _, _, err := conn.WriteMsgUnix(body, syscall.UnixRights(int(r.Fd())), nil); err != nil {
		t.Fatal(err)
	}
	// Give the handler a moment to parse, then end the event stream.
	time.Sleep(200 * time.Millisecond)
	if err := h.Err(); err != nil {
		t.Fatalf("handshake error: %v", err)
	}
	w.Close()
	r.Close()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-h.done:
			return
		default:
			time.Sleep(20 * time.Millisecond)
		}
	}
	t.Fatal("handler did not exit after event stream ended")
}
