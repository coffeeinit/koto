package guestinit

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"github.com/coffeeinit/koto/internal/agentproto"
)

// afVsock is the address family of vsock sockets (AF_VSOCK).
const afVsock = 40

type sockaddrVM struct {
	Family    uint16
	Reserved1 uint16
	Port      uint32
	CID       uint32
	Zero      [4]byte
}

// vsockListen opens a vsock listening socket on port.
func vsockListen(port uint32) (int, error) {
	fd, err := syscall.Socket(afVsock, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	sa := sockaddrVM{Family: afVsock, Port: port, CID: 0xFFFFFFFF} // VMADDR_CID_ANY
	_, _, errno := syscall.Syscall(syscall.SYS_BIND, uintptr(fd), uintptr(unsafe.Pointer(&sa)), unsafe.Sizeof(sa))
	if errno != 0 {
		syscall.Close(fd)
		return -1, errno
	}
	if err := syscall.Listen(fd, 16); err != nil {
		syscall.Close(fd)
		return -1, err
	}
	return fd, nil
}

func vsockAccept(fd int) (int, error) {
	nfd, _, errno := syscall.Syscall6(syscall.SYS_ACCEPT4, uintptr(fd), 0, 0, uintptr(syscall.SOCK_CLOEXEC), 0, 0)
	if errno != 0 {
		return -1, errno
	}
	return int(nfd), nil
}

// runVsockAgent accepts connections on the agent port. Each connection runs in its own goroutine.
func runVsockAgent(cfg agentproto.GuestConfig, wl *workloadState) {
	fd, err := vsockListen(agentproto.AgentVsockPort)
	if err != nil {
		guestLogf("vsock agent unavailable: %v", err)
		return
	}
	guestLogf("vsock agent listening on port %d", agentproto.AgentVsockPort)
	for {
		cfd, err := vsockAccept(fd)
		if err != nil {
			continue
		}
		go handleAgentConn(os.NewFile(uintptr(cfd), "vsock"), cfg, wl)
	}
}

// handleAgentConn answers one request on a connection.
func handleAgentConn(f *os.File, cfg agentproto.GuestConfig, wl *workloadState) {
	defer f.Close()
	dec := json.NewDecoder(f)
	var encMu sync.Mutex
	enc := json.NewEncoder(f)
	send := func(m agentproto.Msg) {
		encMu.Lock()
		_ = enc.Encode(m)
		encMu.Unlock()
	}
	var req agentproto.Msg
	if err := dec.Decode(&req); err != nil {
		return
	}
	switch req.Op {
	case "ping":
		send(agentproto.Msg{Type: "ok", Message: "guest"})
	case "signal", "shutdown":
		sig := req.Signal
		if req.Op == "shutdown" {
			sig = ""
		}
		if req.Op == "shutdown" && wl.pidValue() <= 0 {
			send(agentproto.Msg{Type: "ok"})
			syscall.Sync()
			powerOff()
			return
		}
		if err := wl.signal(sig); err != nil {
			send(agentproto.Msg{Type: "error", Message: err.Error()})
		} else {
			send(agentproto.Msg{Type: "ok"})
		}
	case "exec":
		agentExec(send, dec, req, cfg)
	case "stats":
		send(agentproto.Msg{Type: "result", Stats: collectGuestStats()})
	case "top":
		send(agentproto.Msg{Type: "result", Procs: collectGuestProcs()})
	case "cp-in":
		var buf []byte
		for {
			var m agentproto.Msg
			if err := dec.Decode(&m); err != nil {
				return
			}
			if m.Type == "eof" {
				break
			}
			if m.Type != "data" {
				continue
			}
			data, _ := base64.StdEncoding.DecodeString(m.Data)
			buf = append(buf, data...)
		}
		if err := tarUnpack(buf, req.Path); err != nil {
			send(agentproto.Msg{Type: "error", Message: err.Error()})
		} else {
			send(agentproto.Msg{Type: "ok"})
		}
	case "cp-out":
		buf, err := tarPack(req.Path)
		if err != nil {
			send(agentproto.Msg{Type: "error", Message: err.Error()})
			return
		}
		data := buf.Bytes()
		for len(data) > 0 {
			n := 256 * 1024
			if n > len(data) {
				n = len(data)
			}
			send(agentproto.Msg{Type: "data", Data: base64.StdEncoding.EncodeToString(data[:n])})
			data = data[n:]
		}
		send(agentproto.Msg{Type: "eof"})
	case "grow-fs":
		if err := growFS(req.Path); err != nil {
			send(agentproto.Msg{Type: "error", Message: err.Error()})
		} else {
			send(agentproto.Msg{Type: "ok"})
		}
	default:
		send(agentproto.Msg{Type: "error", Message: "unknown op " + req.Op})
	}
}

// agentExec runs one command for the host and streams its output back.
func agentExec(send func(agentproto.Msg), dec *json.Decoder, req agentproto.Msg, cfg agentproto.GuestConfig) {
	if len(req.Argv) == 0 {
		send(agentproto.Msg{Type: "error", Message: "empty command"})
		return
	}
	cmd := exec.Command(req.Argv[0], req.Argv[1:]...)
	cmd.Env = append(append([]string{}, cfg.Env...), req.Env...)
	cmd.Dir = req.Dir
	if cmd.Dir == "" {
		cmd.Dir = cfg.WorkingDir
	}
	if cmd.Dir == "" {
		cmd.Dir = "/"
	}
	if req.User != "" {
		if err := setCmdUser(cmd, req.User); err != nil {
			send(agentproto.Msg{Type: "error", Message: err.Error()})
			return
		}
	}
	var stdinW interface{ Write([]byte) (int, error) }
	var stdinC interface{ Close() error }
	if req.Stdin || req.TTY {
		pipe, err := cmd.StdinPipe()
		if err != nil {
			send(agentproto.Msg{Type: "error", Message: err.Error()})
			return
		}
		stdinW, stdinC = pipe, pipe
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		send(agentproto.Msg{Type: "error", Message: err.Error()})
		return
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		send(agentproto.Msg{Type: "error", Message: err.Error()})
		return
	}
	if err := cmd.Start(); err != nil {
		send(agentproto.Msg{Type: "error", Message: err.Error()})
		return
	}
	if stdinW != nil {
		go func() {
			defer stdinC.Close()
			for {
				var m agentproto.Msg
				if err := dec.Decode(&m); err != nil {
					return
				}
				if m.Type == "stdin-eof" {
					return
				}
				if m.Type == "stdin" {
					data, _ := base64.StdEncoding.DecodeString(m.Data)
					if _, err := stdinW.Write(data); err != nil {
						return
					}
				}
			}
		}()
	}
	ch := registerWaiter(cmd.Process.Pid)
	var wg sync.WaitGroup
	pump := func(r interface{ Read([]byte) (int, error) }, kind string) {
		defer wg.Done()
		buf := make([]byte, 32*1024)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				send(agentproto.Msg{Type: kind, Data: base64.StdEncoding.EncodeToString(buf[:n])})
			}
			if err != nil {
				return
			}
		}
	}
	wg.Add(2)
	go pump(stdout, "stdout")
	go pump(stderr, "stderr")
	code := <-ch
	wg.Wait()
	send(agentproto.Msg{Type: "exit", Code: code})
}
