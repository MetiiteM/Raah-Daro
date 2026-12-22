package tunnels

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"raah-daro/internal/control"
	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/perf"
)

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func TestConfig(t *testing.T) {
	s := `tunnels:
  - name: local
    peer_id: paired
    direction: direct
    endpoint: quic://127.0.0.1:8054
    preset: throughput
    max_conns: 12
    max_mbps: 4
    carry_udp: true
    fine_tune:
      pool_size: 3
      brutal_mbps: 2
    mappings:
      - listen: 127.0.0.1:8123
        target: 127.0.0.1:8177
        proxy_protocol: v1
`
	f, e := Parse([]byte(s))
	must(t, e)
	c, ep, e := f.Tunnels[0].config()
	must(t, e)
	if c.PoolSize != 3 || c.PerfProfile != perf.ProfileHighThroughput || c.QUICBrutalMbps != 2 || len(bindings(f.Tunnels[0], ep)) != 2 {
		t.Fatal("tuning")
	}
	for _, pair := range [][2]string{{"direction: direct", "direction: both"}, {"pool_size: 3", "pool_size: 17"}, {"max_mbps: 4", "max_mbps: .nan"}, {"max_conns: 12", "max_conns: -1"}, {"carry_udp", "carry_udpp"}, {"v1", "v3"}, {"8054", "0"}} {
		if _, err := Parse([]byte(strings.Replace(s, pair[0], pair[1], 1))); err == nil {
			t.Fatal(pair)
		}
	}
	for _, bad := range []string{s + s[9:], s + "---\n{}\n", "tunnels: null", "tunnels: [", ""} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Fatal("accepted malformed file")
		}
	}
}
func node(t *testing.T, role string) *group {
	id, e := identity.GenerateIdentity(role)
	must(t, e)
	peers, e := peer.NewStore(t.TempDir())
	must(t, e)
	g := &group{&Monitor{}, id, peers, map[string]*instance{}, func(string, ...any) {}}
	t.Cleanup(func() {
		for _, i := range g.active {
			i.close()
		}
	})
	return g
}
func listen(t *testing.T) net.Listener {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	must(t, e)
	return l
}
func echo(t *testing.T, c net.Conn) {
	t.Helper()
	must(t, c.SetDeadline(time.Now().Add(4*time.Second)))
	_, e := c.Write([]byte("hello"))
	must(t, e)
	var b [5]byte
	_, e = io.ReadFull(c, b[:])
	must(t, e)
	if string(b[:]) != "hello" {
		t.Fatal("wrong payload")
	}
}
func TestTwoIndependentTunnels(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	a, b := node(t, "primary"), node(t, "secondary")
	for x, y := range map[*group]*group{a: b, b: a} {
		must(t, x.peers.AddOrUpdatePeer(&peer.Peer{NodeID: y.id.NodeID, Fingerprint: y.id.Fingerprint, Role: y.id.Role, Status: "paired"}))
		if _, ok := x.peers.TLSView("wrong").FindByFingerprint(y.id.Fingerprint); ok {
			t.Fatal("peer isolation")
		}
		view := x.peers.TLSView(y.id.NodeID)
		if len(view.ListPeers()) != 1 || len(x.peers.TLSView("wrong").ListPeers()) != 0 || view.RemovePeer(y.id.NodeID) == nil {
			t.Fatal("peer view")
		}
	}
	backend := listen(t)
	defer backend.Close()
	go func() {
		for {
			c, e := backend.Accept()
			if e != nil {
				return
			}
			go func(c net.Conn) { defer c.Close(); io.Copy(c, c) }(c)
		}
	}()
	udp, e := net.ListenPacket("udp", backend.Addr().String())
	must(t, e)
	defer udp.Close()
	go func() {
		buf := make([]byte, 64)
		for {
			n, addr, e := udp.ReadFrom(buf)
			if e != nil {
				return
			}
			udp.WriteTo(buf[:n], addr)
		}
	}()
	var in, out File
	// Reserve distinct addresses simultaneously. Linux may immediately reuse
	// the port of a closed listener in this private network namespace.
	var reserved []net.Listener
	for _, name := range []string{"first", "second"} {
		link, front := listen(t), listen(t)
		reserved = append(reserved, link, front)
		port := link.Addr().String()
		in.Tunnels = append(in.Tunnels, Profile{Name: name, Direction: "reverse", Endpoint: port, Peer: b.id.NodeID})
		p := Profile{Name: name, Direction: "direct", Endpoint: port, Peer: a.id.NodeID, MaxConns: 1, Mappings: []Mapping{{Listen: front.Addr().String(), Target: backend.Addr().String()}}}
		if name == "first" {
			p.CarryUDP = true
			p.MaxConns = 2
			p.Mappings[0].Proxy = "v1"
		}
		out.Tunnels = append(out.Tunnels, p)
	}
	for _, l := range reserved {
		must(t, l.Close())
	}
	a.monitor.quotaDir = t.TempDir()
	b.monitor.quotaDir = t.TempDir()
	must(t, a.apply(ctx, in))
	must(t, b.apply(ctx, out))
	for _, i := range b.active {
		must(t, i.manager.WaitForPath(ctx))
	}
	first, second := b.active["first"], b.active["second"]
	now := time.Now().UTC()
	b.monitor.Record(a.id.NodeID, &control.Test{Started: now, Progress: 42})
	b.sample(out, now)
	a.sample(in, now)
	deadline := time.Now().Add(8 * time.Second)
	for {
		view := a.active["first"].exchange.Read(time.Now())
		if view != nil && view.Test != nil && view.Test.Progress == 42 && len(view.Ports) == 1 && view.Ports[0].UDP && first.exchange.Read(time.Now()) != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("missing bidirectional peer observations: %+v", view)
		}
		time.Sleep(30 * time.Millisecond)
	}
	a.sample(in, time.Now().UTC())
	if a.monitor.Snapshot()[0].Peer.Stale {
		t.Fatal("new data marked stale")
	}
	stable, e := net.Dial("tcp", second.ingress[0].Addr().String())
	must(t, e)
	defer stable.Close()
	echo(t, stable)
	if b.monitor.counters["second"].meter.Used() < 10 || a.monitor.counters["second"].meter.Used() < 10 {
		t.Fatal("duplex traffic not recorded")
	}
	blocked, e := net.Dial("tcp", second.ingress[0].Addr().String())
	must(t, e)
	defer blocked.Close()
	blocked.SetDeadline(time.Now().Add(2 * time.Second))
	var buf [1]byte
	if _, e = blocked.Read(buf[:]); e == nil {
		t.Fatal("limit bypass")
	} else if ne, ok := e.(net.Error); ok && ne.Timeout() {
		t.Fatal("limit did not close connection")
	}
	c, e := net.Dial("tcp", first.ingress[0].Addr().String())
	must(t, e)
	defer c.Close()
	c.SetDeadline(time.Now().Add(4 * time.Second))
	line, e := bufio.NewReader(c).ReadString('\n')
	must(t, e)
	if !strings.HasPrefix(line, "PROXY TCP4 127.0.0.1 127.0.0.1 ") {
		t.Fatal(line)
	}
	echo(t, c)
	u, e := net.Dial("udp", first.ingress[0].Addr().String())
	must(t, e)
	defer u.Close()
	echo(t, u)
	// Reload while TCP and UDP are both active. First try a conflicting
	// addition, then release that port and retry without replacing the session.
	extra := listen(t)
	defer extra.Close()
	firstMappings := out.Tunnels[0].Mappings
	out.Tunnels[0].Mappings = []Mapping{{Listen: extra.Addr().String(), Target: backend.Addr().String()}, firstMappings[0]}
	out.Tunnels[0].MaxMbps = 16
	if err := b.apply(ctx, out); err == nil || first.profile.MaxMbps != 0 || len(first.ingress) != 2 {
		t.Fatal("conflict partially applied", err)
	}
	echo(t, c)
	echo(t, u)
	must(t, extra.Close())
	must(t, b.apply(ctx, out))
	if b.active["first"] != first || len(first.ingress) != 4 || first.opts.Budget.Rate() != 16 {
		t.Fatal("live edit replaced original listeners")
	}
	echo(t, c)
	echo(t, u)
	out.Tunnels[0].Mappings = []Mapping{firstMappings[0], out.Tunnels[0].Mappings[0]}
	out.Tunnels[0].MaxMbps = 0
	must(t, b.apply(ctx, out))
	echo(t, c)
	echo(t, u)
	busy := listen(t)
	defer busy.Close()
	original := out.Tunnels[0].Mappings
	out.Tunnels[0].Mappings = []Mapping{{Listen: busy.Addr().String(), Target: backend.Addr().String()}}
	if err := b.apply(ctx, out); err == nil || !strings.Contains(err.Error(), "first") || b.active["first"] != first {
		t.Fatal("port conflict", err)
	}
	echo(t, c)
	out.Tunnels[0].Mappings = original
	off := false
	out.Tunnels[0].Enabled = &off
	must(t, b.apply(ctx, out))
	if b.active["first"] != nil {
		t.Fatal("not disabled")
	}
	echo(t, stable)
	out.Tunnels[0].Enabled = nil
	out.Tunnels[0].MaxMbps = 5
	must(t, b.apply(ctx, out))
	must(t, b.active["first"].manager.WaitForPath(ctx))
	if second != b.active["second"] {
		t.Fatal("unrelated instance restarted")
	}
	echo(t, stable)
	recovering := b.active["first"]
	recovering.manager.DisconnectPeer(a.id.NodeID)
	echo(t, stable)
	ready := make(chan error, 1)
	go func() { ready <- recovering.manager.WaitForPath(ctx) }()
	count := 0
recovery:
	for {
		select {
		case err := <-ready:
			must(t, err)
			break recovery
		case <-time.After(20 * time.Millisecond):
			echo(t, stable)
			count++
		}
	}
	t.Logf("successful requests on second tunnel while first recovered: %d", count)
	again, e := net.Dial("tcp", recovering.ingress[0].Addr().String())
	must(t, e)
	defer again.Close()
	again.SetDeadline(time.Now().Add(4 * time.Second))
	if _, e = bufio.NewReader(again).ReadString('\n'); e != nil {
		t.Fatal(e)
	}
	echo(t, again)
	echo(t, stable)
	must(t, b.peers.RemovePeer(a.id.NodeID))
	if b.apply(ctx, out) == nil || len(b.active) != 0 {
		t.Fatal("removed peer still active")
	}
}

func TestFileReload(t *testing.T) {
	g := node(t, "primary")
	other, e := identity.GenerateIdentity("secondary")
	must(t, e)
	must(t, g.peers.AddOrUpdatePeer(&peer.Peer{NodeID: other.NodeID, Fingerprint: other.Fingerprint, Role: other.Role, Status: "paired"}))
	path := filepath.Join(t.TempDir(), "tunnels.yaml")
	write := func(s string) { must(t, os.WriteFile(path, []byte(s), 0600)) }
	l := listen(t)
	addr := l.Addr().String()
	must(t, l.Close())
	write(fmt.Sprintf("version: 1\ntunnels:\n  - name: test\n    peer_id: %s\n    direction: reverse\n    endpoint: %s\n", other.NodeID, addr))
	ticks := make(chan time.Time, 1)
	logs := make(chan string, 8)
	g.logf = func(f string, a ...any) { logs <- fmt.Sprintf(f, a...) }
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	done := make(chan struct{})
	go func() { defer close(done); g.watch(ctx, path, ticks) }()
	defer func() { cancel(); <-done }()
	wait := func(want string) {
		t.Helper()
		select {
		case line := <-logs:
			if !strings.Contains(line, want) {
				t.Fatal(line)
			}
		case <-ctx.Done():
			t.Fatal(want)
		}
	}
	wait("started")
	write("tunnels: [")
	ticks <- time.Now()
	wait("configuration error")
	if probe, err := net.Listen("tcp", addr); err == nil {
		probe.Close()
		t.Fatal("invalid file stopped working listener")
	}
	write("version: 1\ntunnels: []\n")
	ticks <- time.Now()
	wait("stopped")
	probe, e := net.Listen("tcp", addr)
	must(t, e)
	probe.Close()
}

func TestWorkerPoolScope(t *testing.T) {
	p := Profile{Direction: "direct", Preset: "balance"}
	t.Setenv("RAAH_DARO_ROLLOUT_WORKER", "")
	if workerPool(p, "tcp-tls", 1) != 1 {
		t.Fatal("ordinary daemon changed")
	}
	t.Setenv("RAAH_DARO_ROLLOUT_WORKER", "1")
	if workerPool(p, "tcp-tls", 1) != 2 || workerPool(p, "quic", 1) != 1 {
		t.Fatal("unexpected worker defaults")
	}
	for _, other := range []Profile{{Direction: "reverse"}, {Direction: "direct", Fine: Tune{Pool: 1}}, {Direction: "direct", Preset: "turbo"}, {Direction: "direct", CarryUDP: true}, {Direction: "direct", Mode: "l3"}} {
		if workerPool(other, "tcp-tls", 2) != 2 {
			t.Fatalf("override changed: %+v", other)
		}
	}
}

func TestProfileResumeScope(t *testing.T) {
	plain := context.Background()
	enabled := WithTCPResume(plain)
	p := Profile{Direction: "reverse"}
	t.Setenv("RAAH_DARO_ROLLOUT_WORKER", "")
	if resumeEnabled(plain, p, "tcp-tls") || !resumeEnabled(enabled, p, "tcp-tls") || resumeEnabled(enabled, p, "quic") {
		t.Fatal("reverse opt-in")
	}
	t.Setenv("RAAH_DARO_ROLLOUT_WORKER", "1")
	if resumeEnabled(plain, p, "tcp-tls") {
		t.Fatal("unrequested reverse resume")
	}
	p.Direction = "direct"
	t.Setenv("RAAH_DARO_ROLLOUT_RESUME_TCP", "")
	if resumeEnabled(plain, p, "tcp-tls") {
		t.Fatal("supervised resume must default to off")
	}
	t.Setenv("RAAH_DARO_ROLLOUT_RESUME_TCP", "1")
	if !resumeEnabled(plain, p, "tcp-tls") {
		t.Fatal("missing supervised opt-in")
	}
	t.Setenv("RAAH_DARO_ROLLOUT_WORKER", "")
	if resumeEnabled(plain, p, "tcp-tls") || !resumeEnabled(enabled, p, "tcp-tls") {
		t.Fatal("ordinary daemon requires its own opt-in")
	}
	p.CarryUDP = true
	if resumeEnabled(enabled, p, "tcp-tls") {
		t.Fatal("mixed profile")
	}
}
