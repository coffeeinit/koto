package vm

import (
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// Per-VM lifecycle lock. CLI lifecycle commands (start/stop/kill/
// pause/rm/restart) load-modify-save the same vm.json; without
// serialisation two concurrent commands lose each other's writes
// and can double-start a supervisor. The lock file lives outside
// the VM folder so `rm` deleting the folder cannot delete the lock
// another process is holding.
//
// The supervisor process itself does not take this lock: it is the
// single writer of runtime state while the VM runs, and lifecycle
// commands poll the record while holding the lock — if the
// supervisor also needed it, stop would deadlock against itself.

type vmLockHold struct {
	f     *os.File
	count int
}

var vmLockMu sync.Mutex
var vmLocksHeld = map[string]*vmLockHold{}

// LockVM serialises lifecycle operations on one VM across koto
// processes. The returned func releases the lock; call it once.
// Re-entrant within one process (restart = stop+start under one
// lock): flock is per open-file-description, so a second LockVM in
// the same process would deadlock against itself. Holds are counted
// and the flock drops when the last hold releases, in any order.
func LockVM(name string) (func(), error) {
	if err := util.ValidName("vm", name); err != nil {
		return nil, err
	}
	vmLockMu.Lock()
	if h, ok := vmLocksHeld[name]; ok {
		h.count++
		vmLockMu.Unlock()
		return releaseVM(name), nil
	}
	vmLockMu.Unlock()

	dir := state.StatePath("locks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, name+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	vmLockMu.Lock()
	// Another goroutine may have won the flock while we waited;
	// flock serialised us, so its hold is registered by now only if
	// it released. If a hold exists, we are a second holder in this
	// process: keep our own flock too (harmless, same process) and
	// count onto the existing hold, closing our duplicate fd when
	// the count reaches zero via the stored file. To keep that
	// exact, store ours only when no hold exists.
	if h, ok := vmLocksHeld[name]; ok {
		h.count++
		vmLockMu.Unlock()
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
		return releaseVM(name), nil
	}
	vmLocksHeld[name] = &vmLockHold{f: f, count: 1}
	vmLockMu.Unlock()
	return releaseVM(name), nil
}

func releaseVM(name string) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			vmLockMu.Lock()
			h := vmLocksHeld[name]
			var f *os.File
			if h != nil {
				h.count--
				if h.count <= 0 {
					f = h.f
					delete(vmLocksHeld, name)
				}
			}
			vmLockMu.Unlock()
			if f != nil {
				_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
				_ = f.Close()
			}
		})
	}
}
