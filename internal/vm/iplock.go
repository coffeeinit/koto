package vm

import (
	"os"
	"sync"
	"syscall"

	"github.com/coffeeinit/koto/internal/state"
)

var ipAllocationMutex sync.Mutex

// lockIPAllocation protects IP allocation across threads and Koto processes.
func lockIPAllocation() (*os.File, error) {
	ipAllocationMutex.Lock()

	f, err := os.OpenFile(
		state.StatePath("ip-allocation.lock"),
		os.O_CREATE|os.O_RDWR,
		0o600,
	)
	if err != nil {
		ipAllocationMutex.Unlock()
		return nil, err
	}

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		ipAllocationMutex.Unlock()
		return nil, err
	}

	return f, nil
}

// unlockIPAllocation releases the process and filesystem locks.
func unlockIPAllocation(f *os.File) {
	if f != nil {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}
	ipAllocationMutex.Unlock()
}

var portMutex sync.Mutex

// lockPorts serialises check-then-publish across koto processes.
func lockPorts() (*os.File, error) {
	portMutex.Lock()
	f, err := os.OpenFile(state.StatePath("ports.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		portMutex.Unlock()
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		portMutex.Unlock()
		return nil, err
	}
	return f, nil
}

func unlockPorts(f *os.File) {
	if f != nil {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}
	portMutex.Unlock()
}
