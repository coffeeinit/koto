package guestinit

import (
	"sync"
	"syscall"
	"time"
)

// execWaiters lets the single PID 1 reaper give exit codes to agent exec calls.
var execWaiters = struct {
	sync.Mutex
	m map[int]chan int
}{m: map[int]chan int{}}

func registerWaiter(pid int) chan int {
	ch := make(chan int, 1)
	execWaiters.Lock()
	execWaiters.m[pid] = ch
	execWaiters.Unlock()
	return ch
}

func exitCodeFromStatus(ws syscall.WaitStatus) int {
	if ws.Exited() {
		return ws.ExitStatus()
	}
	if ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return 1
}

// reapLoop waits for any child. It returns when the workload exits.
// Other children (agent execs) are passed to their waiters.
func reapLoop(workloadPID int) int {
	for {
		var ws syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &ws, 0, nil)
		if err != nil {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		code := exitCodeFromStatus(ws)
		if pid == workloadPID {
			return code
		}
		execWaiters.Lock()
		ch := execWaiters.m[pid]
		delete(execWaiters.m, pid)
		execWaiters.Unlock()
		if ch != nil {
			ch <- code
		}
	}
}
