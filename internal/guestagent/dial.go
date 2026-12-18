// Package guestagent is the host side of the vsock agent: exec, cp, stats, top,
// health checks, signals and the agent status commands.
package guestagent

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/agentproto"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/vm"
)

// Conn is one open stream to the guest agent.
type Conn struct {
	c   net.Conn
	dec *json.Decoder
	enc *json.Encoder
}

// Dial opens the vsock stream to the agent of a running VM.
// It retries for a short time, because the agent starts after the boot.
func Dial(v *vm.KotoVM) (*Conn, error) {
	if v.State != "running" {
		return nil, errs.Fail(errs.ExitFailed, "vm %s is not running", v.Name)
	}
	var lastErr error
	for attempt := 0; attempt < 20; attempt++ {
		conn, err := net.DialTimeout("unix", vm.VsockPathOf(v), 2*time.Second)
		if err != nil {
			lastErr = err
			time.Sleep(250 * time.Millisecond)
			continue
		}
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		if _, err := fmt.Fprintf(conn, "CONNECT %d\n", errs.AgentVsockPort); err != nil {
			conn.Close()
			lastErr = err
			time.Sleep(250 * time.Millisecond)
			continue
		}
		br := bufio.NewReader(conn)
		line, err := br.ReadString('\n')
		if err != nil || !strings.HasPrefix(line, "OK ") {
			conn.Close()
			lastErr = fmt.Errorf("vsock handshake: %q %v", line, err)
			time.Sleep(250 * time.Millisecond)
			continue
		}
		_ = conn.SetDeadline(time.Time{})
		return &Conn{c: conn, dec: json.NewDecoder(br), enc: json.NewEncoder(conn)}, nil
	}
	return nil, errs.Fail(errs.ExitFailed, "cannot reach the guest agent in %s (is it fully booted?): %v", v.Name, lastErr)
}

// Close closes the stream.
func (c *Conn) Close() error { return c.c.Close() }

// Send writes one message.
func (c *Conn) Send(m agentproto.Msg) error { return c.enc.Encode(m) }

// Recv reads one message.
func (c *Conn) Recv() (agentproto.Msg, error) {
	var m agentproto.Msg
	err := c.dec.Decode(&m)
	return m, err
}

// Request sends one request and returns the single answer. It is bounded by
// a deadline: stats/top/signal must not hang forever on a wedged guest (a
// hung signal would otherwise block koto stop before its kill fallback).
// Streaming operations (exec, cp) use Send/Recv directly and are unbounded.
func (c *Conn) Request(req agentproto.Msg) (agentproto.Msg, error) {
	_ = c.c.SetDeadline(time.Now().Add(30 * time.Second))
	defer c.c.SetDeadline(time.Time{})
	if err := c.Send(req); err != nil {
		return agentproto.Msg{}, errs.Fail(errs.ExitFailed, "agent: %v", err)
	}
	resp, err := c.Recv()
	if err != nil {
		return agentproto.Msg{}, errs.Fail(errs.ExitFailed, "agent: %v", err)
	}
	if resp.Type == "error" {
		return agentproto.Msg{}, errs.Fail(errs.ExitFailed, "guest: %s", resp.Message)
	}
	return resp, nil
}

// Signal sends a signal to the workload through the agent.
func Signal(v *vm.KotoVM, sig string) error {
	c, err := Dial(v)
	if err != nil {
		return err
	}
	defer c.Close()
	_, err = c.Request(agentproto.Msg{Op: "signal", Signal: sig})
	return err
}
