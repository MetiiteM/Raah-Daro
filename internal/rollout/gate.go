// Package rollout owns a stable TCP ingress and two independent daemon slots.
// A connection is assigned exactly once, before dialing a worker.
package rollout

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"raah-daro/internal/tunnels"
)

type Config struct {
	Listen       string `json:"listen"`
	Check        string `json:"check"`
	DrainSeconds int    `json:"drain_seconds"`
}

type slot struct {
	name, dir, addr string
	version         string // published with active under gate.mu
	cmd             *exec.Cmd
	done            chan struct{}
	digest          [32]byte
	clients         map[net.Conn]struct{}
	deadline        time.Time
}

type gate struct {
	cfg              Config
	binary, dir      string
	mu               sync.Mutex
	active           int
	slots            [2]*slot
	checking, failed bool
	report           CheckReport
}

func prepare(dir, bin string, c Config) (*gate, error) {
	listen, err := netip.ParseAddrPort(c.Listen)
	if err != nil || listen.Port() == 0 || c.Check == "" || c.DrainSeconds < 1 || c.DrainSeconds > 86400 {
		return nil, errors.New("require numeric listen address, check and drain_seconds (1..86400)")
	}
	g := &gate{binary: bin, dir: dir, cfg: c, active: -1}
	var target string
	for i, name := range []string{"blue", "green"} {
		d := filepath.Join(dir, name)
		f, err := tunnels.Load(filepath.Join(d, "tunnels.yaml"))
		if err != nil || len(f.Tunnels) != 1 {
			return nil, fmt.Errorf("%s needs one configured profile", name)
		}
		p := f.Tunnels[0]
		if p.Direction != "direct" || p.CarryUDP || p.Mode == "l3" || p.Enabled != nil && !*p.Enabled || len(p.Mappings) != 1 || p.QuotaGB != 0 {
			return nil, fmt.Errorf("%s requires one enabled direct TCP mapping without a quota", name)
		}
		m := p.Mappings[0]
		a, e := netip.ParseAddrPort(m.Listen)
		if e != nil || !a.Addr().IsLoopback() || a.Port() == 0 || a.Port() == listen.Port() || m.Proxy != "" && m.Proxy != "off" {
			return nil, fmt.Errorf("%s requires private loopback ingress and no PROXY protocol", name)
		}
		if i > 0 && (m.Target != target || m.Listen == g.slots[0].addr) {
			return nil, errors.New("slots need matching targets and distinct listeners")
		}
		target = m.Target
		g.slots[i] = &slot{name: name, dir: d, addr: m.Listen}
	}
	return g, nil
}

func (s *slot) running() bool {
	if s.cmd == nil {
		return false
	}
	select {
	case <-s.done:
		return false
	default:
		return true
	}
}

func (s *slot) stop() {
	if !s.running() {
		return
	}
	_ = s.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
		_ = s.cmd.Process.Kill()
		<-s.done
	}
}

func (s *slot) start(bin string, digest [32]byte) error {
	// A pre-existing service on a reserved port must never pass our probe.
	l, err := net.Listen("tcp", s.addr)
	if err != nil {
		return err
	}
	_ = l.Close()
	cmd := exec.Command(bin, "daemon", "--dir", s.dir, "--status-interval", "0")
	// Scope the default to worker processes. Never rewrite a slot's YAML.
	cmd.Env = append(os.Environ(), "RAAH_DARO_ROLLOUT_WORKER=1")
	cmd.Stderr, cmd.Stdout = os.Stderr, os.Stdout
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	s.cmd, s.done, s.digest = cmd, done, digest
	go func() { _ = cmd.Wait(); close(done) }()
	return nil
}

// Only the control loop starts or stops workers. No probe holds the routing lock.
func (g *gate) switchTo(ctx context.Context, idx int) error {
	b, err := os.ReadFile(g.binary)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(b)
	s := g.slots[idx]
	g.mu.Lock()
	busy := len(s.clients) > 0
	deadline := s.deadline
	g.report = CheckReport{Slot: s.name, Reuse: s.running() && s.digest == sum, Started: time.Now().UTC()}
	g.mu.Unlock()
	defer func() { g.mu.Lock(); g.report.Elapsed = time.Since(g.report.Started).Milliseconds(); g.mu.Unlock() }()
	if busy && (!s.running() || s.digest != sum) {
		g.note("waiting_drain", 0)
		until := time.Now().Add(4 * time.Second)
		if !deadline.IsZero() && deadline.Before(until) {
			until = deadline
		}
		for busy && time.Now().Before(until) {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(100 * time.Millisecond):
			}
			g.mu.Lock()
			busy = len(s.clients) > 0
			g.mu.Unlock()
		}
		if busy {
			g.note("drain_busy", 0)
			return errors.New("standby still draining another version")
		}
	}
	if s.running() && s.digest != sum {
		if busy {
			return errors.New("standby still draining another version")
		}
		s.stop()
	}
	started := !s.running()
	if started {
		if busy {
			return errors.New("standby still releasing streams")
		}
		if err = s.start(g.binary, sum); err != nil {
			return err
		}
	}
	// Do not let a readiness check extend a draining slot's lease.
	end := time.Now().Add(18 * time.Second)
	if busy && !deadline.IsZero() && deadline.Before(end) {
		end = deadline
	}
	ctx, cancel := context.WithDeadline(ctx, end)
	defer cancel()
	version, err := g.ready(ctx, s, !started && busy && !deadline.IsZero() && s.digest == sum)
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	if err == nil {
		err = tunnels.ReplaceFile(filepath.Join(g.dir, "active-slot"), []byte(s.name))
	}
	if err != nil {
		if started {
			s.stop()
		}
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.active >= 0 {
		old := g.slots[g.active]
		old.deadline = time.Now().Add(time.Duration(g.cfg.DrainSeconds) * time.Second)
	}
	g.active = idx
	s.version = version
	g.checking, g.failed = false, false
	s.deadline = time.Time{}
	return nil
}

func (g *gate) sweep(now time.Time) error {
	for i, s := range g.slots {
		if i == g.active {
			if !s.running() {
				return errors.New("active worker exited")
			}
			continue
		}
		if g.drainExpired(s, now) {
			s.stop()
			g.mu.Lock()
			s.version = ""
			s.deadline = time.Time{}
			g.mu.Unlock()
		}
	}
	return nil
}

// Half-open clients can outlive the daemon's side of a relay. Close them
// explicitly on expiry so that a dead worker cannot pin the standby slot.
func (g *gate) drainExpired(s *slot, now time.Time) bool {
	g.mu.Lock()
	if len(s.clients) == 0 {
		g.mu.Unlock()
		return true
	}
	if now.Before(s.deadline) && s.running() {
		g.mu.Unlock()
		return false
	}
	conns := make([]net.Conn, 0, len(s.clients))
	for c := range s.clients {
		conns = append(conns, c)
	}
	g.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
	return true
}

func (g *gate) accept(l net.Listener) error {
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		g.mu.Lock()
		s := g.slots[g.active]
		if s.clients == nil {
			s.clients = make(map[net.Conn]struct{})
		}
		s.clients[c] = struct{}{}
		g.mu.Unlock()
		go g.relay(c, s)
	}
}

func (g *gate) relay(c net.Conn, s *slot) {
	defer func() { g.mu.Lock(); delete(s.clients, c); g.mu.Unlock() }()
	defer c.Close()
	remote, err := net.DialTimeout("tcp", s.addr, 3*time.Second)
	if err != nil {
		return
	}
	defer remote.Close()
	if os.Getenv("RD_TRACE_STREAMS") == "1" {
		_, client, _ := net.SplitHostPort(c.RemoteAddr().String())
		_, local, _ := net.SplitHostPort(remote.LocalAddr().String())
		fmt.Fprintf(os.Stderr, "RD_RELAY event=open slot=%s client_port=%s worker_port=%s time_ms=%d\n", s.name, client, local, time.Now().UnixMilli())
		defer func() {
			fmt.Fprintf(os.Stderr, "RD_RELAY event=close slot=%s client_port=%s worker_port=%s time_ms=%d\n", s.name, client, local, time.Now().UnixMilli())
		}()
	}
	done := make(chan struct{})
	pipe := func(to, from net.Conn) {
		if _, err := io.Copy(to, from); err != nil {
			_ = to.Close()
			_ = from.Close()
		} else if tcp, ok := to.(*net.TCPConn); ok {
			_ = tcp.CloseWrite()
		}
	}
	go func() { pipe(remote, c); close(done) }()
	pipe(c, remote)
	<-done
}

func Serve(ctx context.Context, dir, bin, config, socket string) error {
	f, err := os.Open(config)
	if err != nil {
		return err
	}
	defer f.Close()
	var c Config
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if dec.Decode(&c) != nil || dec.Decode(new(any)) != io.EOF {
		return errors.New("invalid rollout config")
	}
	g, err := prepare(dir, bin, c)
	if err != nil {
		return err
	}
	idx := 0
	if data, e := os.ReadFile(filepath.Join(dir, "active-slot")); e == nil {
		if string(data) == "green" {
			idx = 1
		} else if string(data) != "blue" {
			return errors.New("invalid saved slot")
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	defer func() {
		for _, s := range g.slots {
			s.stop()
		}
	}()
	if err = g.switchTo(ctx, idx); err != nil {
		return err
	}
	l, err := net.Listen("tcp", c.Listen)
	if err != nil {
		return err
	}
	defer l.Close()
	// The control socket lives inside a private systemd RuntimeDirectory.
	ctl, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	defer ctl.Close()
	failures := make(chan error, 2)
	go func() { failures <- g.accept(l) }()
	requests := make(chan net.Conn)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { failures <- g.control(ctx, ctl, requests) }()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-failures:
			return err
		case <-ticker.C:
			if err = g.sweep(time.Now()); err != nil {
				return err
			}
		case conn := <-requests:
			_ = conn.SetDeadline(time.Now().Add(36 * time.Second))
			current, e := prepare(dir, bin, c)
			if e == nil {
				for i, s := range current.slots {
					if s.addr != g.slots[i].addr {
						e = errors.New("slot listeners changed")
					}
				}
			}
			if e == nil {
				e = g.switchTo(ctx, 1-g.active)
			}
			if e != nil {
				g.mu.Lock()
				g.checking, g.failed = false, true
				if g.report.Reason == "" || g.report.Reason == "ready" {
					g.report.Reason = "deployment_failed"
				}
				g.mu.Unlock()
				fmt.Fprintln(conn, e)
			} else {
				fmt.Fprintln(conn, "ok")
			}
			_ = conn.Close()
		}
	}
}

func Switch(socket string) error {
	c, err := net.DialTimeout("unix", socket, 3*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(40 * time.Second))
	if _, err = c.Write([]byte("S")); err != nil {
		return err
	}
	reply, err := io.ReadAll(io.LimitReader(c, 512))
	if err != nil {
		return err
	}
	if string(reply) != "ok\n" {
		return fmt.Errorf("switch rejected: %q", reply)
	}
	return nil
}
