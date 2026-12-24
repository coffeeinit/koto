package snapshot

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/coffeeinit/koto/internal/errs"
)

// ManagedUFFDSocket is the conventional socket path of koto's own
// userfaultfd page-fault handler for one VM. `koto snapshot restore
// --mem-backend Uffd` without --mem-path uses it: the supervisor binds
// it, serves faults from the snapshot mem file, and Firecracker
// connects to it. An explicit --mem-path naming any other socket keeps
// the external-handler contract (the operator's handler must already
// be listening).
func ManagedUFFDSocket(vmName string) string {
	return filepath.Join(vmDir(vmName), "uffd.sock")
}

// GuestRegionMapping is one entry of the JSON array Firecracker sends
// the page-fault handler with the userfaultfd (and, for SharedMemfd,
// the guest-memory memfd) attached as SCM_RIGHTS. See
// docs/snapshotting/handling-page-faults-on-snapshot-resume.md and
// shared-memfd.md in the Firecracker tree.
type GuestRegionMapping struct {
	BaseHostVirtAddr uint64 `json:"base_host_virt_addr"`
	Size             uint64 `json:"size"`
	Offset           uint64 `json:"offset"`
	PageSize         uint64 `json:"page_size"`
}

// uffd event types and ioctl numbers (linux/userfaultfd.h).
const (
	uffdEventPagefault = 0x12
	uffdEventRemove    = 0x15
	uffdEventUnmap     = 0x16

	// _IOWR('U', 0x03, struct uffdio_copy) — 40-byte struct.
	uffdioCopy = 0xC028AA03
	// _IOWR('U', 0x04, struct uffdio_zeropage) — 32-byte struct.
	uffdioZeropage = 0xC020AA04
	// _IOR('U', 0x01, struct uffdio_range) — 16-byte struct.
	uffdioUnregister = 0x8010AA01
)

// UFFDHandler serves snapshot-restore page faults from a snapshot mem
// file. It runs as a goroutine inside the supervisor process, which
// already owns the Firecracker lifetime: if the supervisor dies the
// VM is being torn down anyway, so the handler cannot outlive or
// predecease the VM it serves. The handshake, fault loop and balloon
// remove handling follow Firecracker's example on-demand handler.
type UFFDHandler struct {
	SocketPath string // host path to bind (inside the chroot dir when jailed)
	MemPath    string // snapshot mem file faults are populated from
	UID, GID   int    // chown the socket for jailed Firecracker; 0 = leave
	// AcceptTimeout bounds waiting for Firecracker to connect and send
	// the handshake. Zero means 30s.
	AcceptTimeout time.Duration
	// Logf receives handler diagnostics; nil discards them.
	Logf func(format string, args ...any)

	mu       sync.Mutex
	listener *net.UnixListener
	conn     *net.UnixConn
	uffd     *os.File
	memfd    *os.File // SharedMemfd guest memory, held open, unused
	backing  []byte   // mmap of MemPath
	regions  []GuestRegionMapping
	removed  []removedRange
	done     chan struct{}
	err      error
}

type removedRange struct{ start, end uint64 }

func (h *UFFDHandler) logf(format string, args ...any) {
	if h.Logf != nil {
		h.Logf(format, args...)
	}
}

// Start binds the handler socket and begins serving in the background.
// It returns once the socket is listening, so the caller can issue
// PUT /snapshot/load knowing Firecracker's connect will succeed.
func (h *UFFDHandler) Start() error {
	if h.MemPath == "" {
		// Hold-only mode (SharedMemfd at boot): no snapshot to serve
		// faults from; the handler receives and holds the guest
		// memory memfd so it stays allocated and observable.
		return h.listen()
	}
	f, err := os.Open(h.MemPath)
	if err != nil {
		return errs.Fail(errs.ExitHost, "uffd handler: open snapshot mem file %s: %v", h.MemPath, err)
	}
	st, err := f.Stat()
	if err != nil || st.Size() == 0 {
		f.Close()
		return errs.Fail(errs.ExitHost, "uffd handler: snapshot mem file %s is empty or unreadable", h.MemPath)
	}
	backing, err := syscall.Mmap(int(f.Fd()), 0, int(st.Size()),
		syscall.PROT_READ, syscall.MAP_PRIVATE)
	if err != nil {
		f.Close()
		return errs.Fail(errs.ExitHost, "uffd handler: mmap snapshot mem file %s: %v", h.MemPath, err)
	}
	f.Close()
	h.backing = backing
	return h.listen()
}

// listen binds the handler socket and starts serving.
func (h *UFFDHandler) listen() error {
	if err := os.MkdirAll(filepath.Dir(h.SocketPath), 0o700); err != nil {
		return errs.Fail(errs.ExitHost, "uffd handler: %v", err)
	}
	_ = os.Remove(h.SocketPath)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: h.SocketPath, Net: "unix"})
	if err != nil {
		return errs.Fail(errs.ExitHost, "uffd handler: listen on %s: %v", h.SocketPath, err)
	}
	// Only Firecracker may connect: it hands over a userfaultfd (and
	// possibly the whole guest memory memfd) on this socket.
	_ = os.Chmod(h.SocketPath, 0o600)
	if h.UID > 0 || h.GID > 0 {
		if err := os.Chown(h.SocketPath, h.UID, h.GID); err != nil {
			ln.Close()
			return errs.Fail(errs.ExitHost, "uffd handler: chown socket %s to %d:%d: %v", h.SocketPath, h.UID, h.GID, err)
		}
	}
	h.mu.Lock()
	h.listener = ln
	h.done = make(chan struct{})
	done := h.done
	h.mu.Unlock()
	go h.serve(ln, done)
	return nil
}

// Close stops the handler and releases the socket, fds and mapping.
// Safe to call more than once and after the handler already exited.
func (h *UFFDHandler) Close() {
	h.mu.Lock()
	ln, conn, uffd, memfd, done := h.listener, h.conn, h.uffd, h.memfd, h.done
	h.listener, h.conn, h.uffd, h.memfd = nil, nil, nil, nil
	h.mu.Unlock()
	if ln != nil {
		ln.Close()
	}
	if conn != nil {
		conn.Close()
	}
	if uffd != nil {
		uffd.Close()
	}
	if memfd != nil {
		memfd.Close()
	}
	// Wait for the serve goroutine to leave the backing mapping
	// before unmapping it.
	if done != nil {
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	}
	h.mu.Lock()
	backing := h.backing
	h.backing = nil
	h.mu.Unlock()
	if backing != nil {
		_ = syscall.Munmap(backing)
	}
	_ = os.Remove(h.SocketPath)
}

func (h *UFFDHandler) setErr(err error) {
	h.mu.Lock()
	if h.err == nil {
		h.err = err
	}
	h.mu.Unlock()
	h.logf("%v", err)
}

// Err reports the first handler error, if it has exited.
func (h *UFFDHandler) Err() error {
	h.mu.Lock()
	done := h.done
	h.mu.Unlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.err
	default:
		return nil
	}
}

func (h *UFFDHandler) serve(ln *net.UnixListener, done chan struct{}) {
	defer close(done)
	timeout := h.AcceptTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	_ = ln.SetDeadline(time.Now().Add(timeout))
	conn, err := ln.AcceptUnix()
	if err != nil {
		h.setErr(errs.Fail(errs.ExitHost, "uffd handler: Firecracker did not connect to %s within %s: %v", h.SocketPath, timeout, err))
		return
	}
	h.mu.Lock()
	h.conn = conn
	h.mu.Unlock()
	_ = conn.SetReadDeadline(time.Now().Add(timeout))
	regions, files, err := recvHandshake(conn)
	if err != nil {
		h.setErr(err)
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	if h.backing != nil {
		if err := validateRegions(regions, uint64(len(h.backing))); err != nil {
			h.setErr(err)
			for _, f := range files {
				f.Close()
			}
			return
		}
	}
	h.mu.Lock()
	h.regions = regions
	h.mu.Unlock()
	// Descriptor order is part of the API: [uffd] for Uffd,
	// [uffd, memfd] for SharedMemfd. The memfd is a regular file;
	// a userfaultfd is not.
	h.mu.Lock()
	for i, f := range files {
		if st, err := f.Stat(); err == nil && st.Mode().IsRegular() && i == len(files)-1 && len(files) > 1 {
			h.memfd = f
			h.logf("uffd handler: received guest memory memfd (%d bytes), holding it open", st.Size())
		} else if h.uffd == nil {
			h.uffd = f
		} else {
			f.Close()
		}
	}
	uffd, memfd := h.uffd, h.memfd
	h.mu.Unlock()
	if uffd == nil {
		if h.backing == nil && memfd != nil {
			// Boot SharedMemfd: memfd received, nothing to serve.
			// Hold it until Close (VM exit).
			h.logf("uffd handler: holding guest memory memfd for boot SharedMemfd backend")
			buf := make([]byte, 1)
			_, _ = conn.Read(buf) // until Firecracker exits
			return
		}
		h.setErr(errs.Fail(errs.ExitHost, "uffd handler: Firecracker sent no userfaultfd in the handshake"))
		return
	}
	h.logf("uffd handler: serving %d guest memory region(s), %d bytes from %s",
		len(regions), len(h.backing), h.MemPath)
	h.faultLoop(uffd)
}

// recvHandshake reads Firecracker's single sendmsg: a JSON array of
// region mappings with 1-2 fds attached as SCM_RIGHTS.
func recvHandshake(conn *net.UnixConn) ([]GuestRegionMapping, []*os.File, error) {
	buf := make([]byte, 64*1024)
	oob := make([]byte, syscall.CmsgSpace(2*4))
	n, oobn, _, _, err := conn.ReadMsgUnix(buf, oob)
	if err != nil {
		return nil, nil, errs.Fail(errs.ExitHost, "uffd handler: read Firecracker handshake: %v", err)
	}
	var regions []GuestRegionMapping
	if err := json.Unmarshal(buf[:n], &regions); err != nil {
		return nil, nil, errs.Fail(errs.ExitHost, "uffd handler: invalid region mappings from Firecracker: %v", err)
	}
	var files []*os.File
	if oobn > 0 {
		msgs, err := syscall.ParseSocketControlMessage(oob[:oobn])
		if err != nil {
			return nil, nil, errs.Fail(errs.ExitHost, "uffd handler: parse handshake descriptors: %v", err)
		}
		for _, m := range msgs {
			fds, err := syscall.ParseUnixRights(&m)
			if err != nil {
				continue
			}
			for _, fd := range fds {
				files = append(files, os.NewFile(uintptr(fd), "uffd-handshake"))
			}
		}
	}
	if len(files) == 0 {
		return nil, nil, errs.Fail(errs.ExitHost, "uffd handler: Firecracker handshake carried no file descriptors")
	}
	return regions, files, nil
}

// validateRegions checks the handshake mappings against the backing
// file: page sizes are powers of two, regions do not overlap, and the
// mapped bytes fit inside the snapshot mem file.
func validateRegions(regions []GuestRegionMapping, backingSize uint64) error {
	if len(regions) == 0 {
		return errs.Fail(errs.ExitHost, "uffd handler: Firecracker sent no guest memory regions")
	}
	for i, r := range regions {
		if r.Size == 0 {
			return errs.Fail(errs.ExitHost, "uffd handler: region %d has size 0", i)
		}
		if r.PageSize == 0 || r.PageSize&(r.PageSize-1) != 0 {
			return errs.Fail(errs.ExitHost, "uffd handler: region %d page_size %d is not a power of two", i, r.PageSize)
		}
		if r.Offset+r.Size > backingSize {
			return errs.Fail(errs.ExitHost,
				"uffd handler: region %d (offset %d + size %d) exceeds snapshot mem file size %d; snapshot and mem file do not belong together",
				i, r.Offset, r.Size, backingSize)
		}
		for j := i + 1; j < len(regions); j++ {
			o := regions[j]
			if r.BaseHostVirtAddr < o.BaseHostVirtAddr+o.Size &&
				o.BaseHostVirtAddr < r.BaseHostVirtAddr+r.Size {
				return errs.Fail(errs.ExitHost, "uffd handler: regions %d and %d overlap", i, j)
			}
		}
	}
	return nil
}

// faultPlan decides how one faulting page is populated: copy from the
// backing file at srcOffset, or zero it when the page lies in a range
// the balloon removed (the snapshot contents there are stale).
func faultPlan(regions []GuestRegionMapping, removed []removedRange, addr uint64) (pageAddr, srcOffset uint64, zero bool, err error) {
	for _, r := range regions {
		if addr >= r.BaseHostVirtAddr && addr < r.BaseHostVirtAddr+r.Size {
			pageAddr = addr &^ (r.PageSize - 1)
			for _, rm := range removed {
				if pageAddr >= rm.start && pageAddr < rm.end {
					return pageAddr, 0, true, nil
				}
			}
			return pageAddr, r.Offset + (pageAddr - r.BaseHostVirtAddr), false, nil
		}
	}
	return 0, 0, false, fmt.Errorf("fault address %#x is outside every guest memory region", addr)
}

func (h *UFFDHandler) pageSizeFor(addr uint64) uint64 {
	for _, r := range h.regions {
		if addr >= r.BaseHostVirtAddr && addr < r.BaseHostVirtAddr+r.Size {
			return r.PageSize
		}
	}
	return 4096
}

// faultLoop reads uffd_msg events until the userfaultfd closes
// (Firecracker exited) or an unrecoverable error occurs. Remove
// events are recorded and unregistered; faults in removed ranges get
// zero pages. EAGAIN from an ioctl means a remove event is queued:
// drain pending events first, then retry — the same discipline as
// Firecracker's example handler.
func (h *UFFDHandler) faultLoop(uffd *os.File) {
	var deferred []uffdMsg
	for {
		msgs := deferred
		deferred = nil
		for {
			m, err := readUffdMsg(uffd, len(msgs) == 0)
			if err != nil {
				if err == errWouldBlock {
					break
				}
				// EOF/EINVAL: Firecracker exited and the uffd is gone.
				h.logf("uffd handler: event stream ended: %v", err)
				return
			}
			msgs = append(msgs, m)
		}
		for _, m := range msgs {
			switch m.event {
			case uffdEventPagefault:
				if err := h.serveFault(uffd, m.address); err != nil {
					if err == errWouldBlock {
						deferred = append(deferred, m)
						continue
					}
					h.setErr(err)
					return
				}
			case uffdEventRemove, uffdEventUnmap:
				h.removed = append(h.removed, removedRange{m.start, m.end})
				_ = uffdUnregister(uffd, m.start, m.end-m.start)
			default:
				h.logf("uffd handler: ignoring unexpected event %#x", m.event)
			}
		}
	}
}

func (h *UFFDHandler) serveFault(uffd *os.File, addr uint64) error {
	pageAddr, srcOffset, zero, err := faultPlan(h.regions, h.removed, addr)
	if err != nil {
		return errs.Fail(errs.ExitHost, "uffd handler: %v", err)
	}
	pageSize := h.pageSizeFor(addr)
	if zero {
		return uffdZeropage(uffd, pageAddr, pageSize)
	}
	if srcOffset+pageSize > uint64(len(h.backing)) {
		return errs.Fail(errs.ExitHost, "uffd handler: fault at %#x maps past snapshot mem file", addr)
	}
	src := uintptr(unsafe.Pointer(&h.backing[srcOffset]))
	return uffdCopy(uffd, src, pageAddr, pageSize)
}

type uffdMsg struct {
	event   byte
	address uint64 // pagefault
	start   uint64 // remove/unmap
	end     uint64
}

var errWouldBlock = fmt.Errorf("would block")

// readUffdMsg reads one 32-byte uffd_msg. With block=false the fd is
// polled with a zero timeout first so the caller can drain the queue.
func readUffdMsg(f *os.File, block bool) (uffdMsg, error) {
	if !block {
		var rfds syscall.FdSet
		fdSet(&rfds, int(f.Fd()))
		tv := syscall.Timeval{}
		n, err := syscall.Select(int(f.Fd())+1, &rfds, nil, nil, &tv)
		if err != nil || n == 0 {
			return uffdMsg{}, errWouldBlock
		}
	}
	var buf [32]byte
	if _, err := f.Read(buf[:]); err != nil {
		return uffdMsg{}, err
	}
	return parseUffdMsg(buf), nil
}

// parseUffdMsg decodes the packed uffd_msg layout: event byte, then
// the arg union at offset 8 (pagefault: flags, address; remove:
// start, end).
func parseUffdMsg(buf [32]byte) uffdMsg {
	m := uffdMsg{event: buf[0]}
	switch m.event {
	case uffdEventPagefault:
		m.address = binary.LittleEndian.Uint64(buf[16:24])
	case uffdEventRemove, uffdEventUnmap:
		m.start = binary.LittleEndian.Uint64(buf[8:16])
		m.end = binary.LittleEndian.Uint64(buf[16:24])
	}
	return m
}

func fdSet(set *syscall.FdSet, fd int) {
	set.Bits[fd/64] |= 1 << (uint(fd) % 64)
}

type uffdioCopyArg struct {
	src  uint64
	dst  uint64
	len  uint64
	mode uint64
	copy int64
}

type uffdioZeropageArg struct {
	start    uint64
	len      uint64
	mode     uint64
	zeropage int64
}

type uffdioRangeArg struct {
	start uint64
	len   uint64
}

func uffdIoctl(f *os.File, req uintptr, arg unsafe.Pointer) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), req, uintptr(arg))
	if errno == 0 {
		return nil
	}
	if errno == syscall.EAGAIN {
		return errWouldBlock
	}
	if errno == syscall.EEXIST {
		return nil // page already populated by a racing fault
	}
	return errno
}

func uffdCopy(f *os.File, src uintptr, dst, length uint64) error {
	arg := uffdioCopyArg{src: uint64(src), dst: dst, len: length}
	if err := uffdIoctl(f, uffdioCopy, unsafe.Pointer(&arg)); err != nil {
		if err == errWouldBlock {
			return err
		}
		return errs.Fail(errs.ExitHost, "uffd handler: UFFDIO_COPY to %#x: %v", dst, err)
	}
	return nil
}

func uffdZeropage(f *os.File, dst, length uint64) error {
	arg := uffdioZeropageArg{start: dst, len: length}
	if err := uffdIoctl(f, uffdioZeropage, unsafe.Pointer(&arg)); err != nil {
		if err == errWouldBlock {
			return err
		}
		// Hugetlbfs has no UFFDIO_ZEROPAGE (EINVAL): copy a zeroed
		// page instead, per the Firecracker UFFD document.
		if err == syscall.EINVAL && length <= 2<<20 {
			zeros := make([]byte, length)
			return uffdCopy(f, uintptr(unsafe.Pointer(&zeros[0])), dst, length)
		}
		return errs.Fail(errs.ExitHost, "uffd handler: UFFDIO_ZEROPAGE at %#x: %v", dst, err)
	}
	return nil
}

func uffdUnregister(f *os.File, start, length uint64) error {
	arg := uffdioRangeArg{start: start, len: length}
	return uffdIoctl(f, uffdioUnregister, unsafe.Pointer(&arg))
}
