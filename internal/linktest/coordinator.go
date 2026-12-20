package linktest

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

const CoordinatorCodePrefix = "RD-TEST1|"

// CoordRow is a single live benchmark row synchronized to both Iran and Kharej.
type CoordRow struct {
	Direction string  `json:"direction"` // "reverse" | "direct"
	Protocol  string  `json:"protocol"`
	Status    string  `json:"status"` // "QUEUED" | "TESTING" | "OK" | "UNSTABLE" | "DOWN" | "SKIPPED"
	RTTMs     float64 `json:"rtt_ms"`
	JitterMs  float64 `json:"jitter_ms"`
	LossPct   float64 `json:"loss_pct"`
	UpMbps    float64 `json:"up_mbps"`
	DownMbps  float64 `json:"down_mbps"`
	Score     int     `json:"score"`
	Detail    string  `json:"detail,omitempty"`
}

// CoordBestSummary holds the crisp BEST SETTINGS card shown on both sides.
type CoordBestSummary struct {
	BestReverse       *CoordRow `json:"best_reverse,omitempty"`
	BestDirect        *CoordRow `json:"best_direct,omitempty"`
	RecommendedPreset string    `json:"recommended_preset"`
	PathMTU           int       `json:"path_mtu"`
	TCPMSSClamp       int       `json:"tcp_mss_clamp"`
	HeartbeatSec      int       `json:"heartbeat_sec"`
}

// CoordSnapshot is the complete synchronized state for both CLI and Web Panel SSE.
type CoordSnapshot struct {
	Code          string           `json:"code"`
	JoinCommand   string           `json:"join_command"`
	Host          string           `json:"host"`
	Port          int              `json:"port"`
	Phase         string           `json:"phase"` // "waiting_peer" | "reverse" | "direct" | "done" | "error"
	Percent       int              `json:"percent"`
	Done          bool             `json:"done"`
	Error         string           `json:"error,omitempty"`
	PeerConnected bool             `json:"peer_connected"`
	PeerAddr      string           `json:"peer_addr,omitempty"`
	ReverseRows   []CoordRow       `json:"reverse_rows"`
	DirectRows    []CoordRow       `json:"direct_rows"`
	PathMTU       int              `json:"path_mtu"`
	TCPMSSClamp   int              `json:"tcp_mss_clamp"`
	Best          CoordBestSummary `json:"best"`
	UpdatedAt     time.Time        `json:"updated_at"`
}

type coordWireMsg struct {
	Type      string            `json:"type"` // "auth" | "snapshot" | "run_reverse" | "reverse_done" | "serve_direct" | "direct_ready" | "row" | "stop" | "error"
	Token     string            `json:"token,omitempty"`
	BasePort  int               `json:"base_port,omitempty"`
	ProbeTok  string            `json:"probe_tok,omitempty"`
	Ports     map[string]int    `json:"ports,omitempty"`
	Protocols []string          `json:"protocols,omitempty"`
	Row       *CoordRow         `json:"row,omitempty"`
	Snapshot  *CoordSnapshot    `json:"snapshot,omitempty"`
	MTU       int               `json:"mtu,omitempty"`
	Error     string            `json:"error,omitempty"`
	Meta      map[string]string `json:"meta,omitempty"`
}

// CoordinatorConfig configures an Iran-hosted dual-side benchmark coordinator.
type CoordinatorConfig struct {
	BindAddr   string // e.g. "0.0.0.0" or "127.0.0.1"
	PublicHost string // IP/host embedded in RD-TEST1| code
	Port       int    // 0 picks a free ephemeral TCP port
	Protocols  []string
	Pings      int
	SpeedTime  time.Duration
	Timeout    time.Duration
}

func (c CoordinatorConfig) withDefaults() CoordinatorConfig {
	if strings.TrimSpace(c.BindAddr) == "" {
		c.BindAddr = "0.0.0.0"
	}
	if strings.TrimSpace(c.PublicHost) == "" {
		c.PublicHost = c.BindAddr
	}
	if len(c.Protocols) == 0 {
		c.Protocols = []string{"tcp-tls", "wss-tls", "h2-tls", "split-http", "quic", "udp-obfs", "wg-udp", "asymmetric-quic", "dnstt", "icmp"}
	}
	if c.Pings <= 0 {
		c.Pings = 6
	}
	if c.SpeedTime <= 0 {
		c.SpeedTime = 2 * time.Second
	}
	if c.Timeout <= 0 {
		c.Timeout = 5 * time.Second
	}
	return c
}

// FormatCoordinatorCode builds the single compact join token for Kharej.
func FormatCoordinatorCode(host string, port int, token string) string {
	return fmt.Sprintf("%s%s|%d|%s", CoordinatorCodePrefix, strings.TrimSpace(host), port, strings.TrimSpace(token))
}

// ParseCoordinatorCode parses an RD-TEST1|host|port|token string (tolerant of surrounding quotes/whitespace).
func ParseCoordinatorCode(raw string) (host string, port int, token string, err error) {
	s := strings.TrimSpace(strings.Trim(raw, `"'`))
	if !strings.HasPrefix(s, CoordinatorCodePrefix) {
		return "", 0, "", errors.New("invalid coordinator code (expected RD-TEST1|host|port|token)")
	}
	parts := strings.Split(strings.TrimPrefix(s, CoordinatorCodePrefix), "|")
	if len(parts) < 3 {
		return "", 0, "", errors.New("incomplete coordinator code (expected host|port|token)")
	}
	host = strings.TrimSpace(parts[0])
	port, err = strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil || port < 1 || port > 65535 {
		return "", 0, "", errors.New("invalid coordinator port")
	}
	token = strings.TrimSpace(parts[2])
	if host == "" || token == "" {
		return "", 0, "", errors.New("coordinator host and token are required")
	}
	return host, port, token, nil
}

// Coordinator runs on Iran, orchestrating Reverse & Direct phases and syncing live rows to both ends.
type Coordinator struct {
	cfg    CoordinatorConfig
	token  string
	ln     net.Listener
	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.RWMutex
	snap    CoordSnapshot
	subs    map[chan CoordSnapshot]struct{}
	peerEnc *json.Encoder
	peerMu  sync.Mutex
	wg      sync.WaitGroup
}

// StartCoordinator opens a free TCP port on Iran and awaits Kharej to join.
func StartCoordinator(parent context.Context, rawCfg CoordinatorConfig) (*Coordinator, error) {
	cfg := rawCfg.withDefaults()
	addr := net.JoinHostPort(cfg.BindAddr, strconv.Itoa(cfg.Port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("start linktest coordinator on %s: %w", addr, err)
	}
	actualPort := ln.Addr().(*net.TCPAddr).Port
	tokBytes := make([]byte, 8)
	_, _ = rand.Read(tokBytes)
	token := "CT-" + hex.EncodeToString(tokBytes)

	ctx, cancel := context.WithCancel(parent)
	code := FormatCoordinatorCode(cfg.PublicHost, actualPort, token)

	initRows := func(dir string) []CoordRow {
		out := make([]CoordRow, 0, len(cfg.Protocols))
		for _, p := range cfg.Protocols {
			st := "QUEUED"
			det := ""
			if p == "icmp" {
				st = "SKIPPED"
				det = "requires Linux CAP_NET_RAW"
			}
			out = append(out, CoordRow{Direction: dir, Protocol: p, Status: st, Detail: det})
		}
		return out
	}

	c := &Coordinator{
		cfg:    cfg,
		token:  token,
		ln:     ln,
		ctx:    ctx,
		cancel: cancel,
		subs:   make(map[chan CoordSnapshot]struct{}),
		snap: CoordSnapshot{
			Code:        code,
			JoinCommand: fmt.Sprintf("rd test join '%s'", code),
			Host:        cfg.PublicHost,
			Port:        actualPort,
			Phase:       "waiting_peer",
			ReverseRows: initRows("reverse"),
			DirectRows:  initRows("direct"),
			Best: CoordBestSummary{
				RecommendedPreset: "balance",
				HeartbeatSec:      3,
			},
			UpdatedAt: time.Now().UTC(),
		},
	}

	c.wg.Add(1)
	go c.acceptLoop()
	return c, nil
}

// Snapshot returns a copy of the current synchronized state.
func (c *Coordinator) Snapshot() CoordSnapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return cloneSnapshot(c.snap)
}

// Subscribe returns a live channel receiving snapshot updates on every state change.
func (c *Coordinator) Subscribe() (<-chan CoordSnapshot, func()) {
	ch := make(chan CoordSnapshot, 32)
	c.mu.Lock()
	c.subs[ch] = struct{}{}
	ch <- cloneSnapshot(c.snap)
	c.mu.Unlock()
	return ch, func() {
		c.mu.Lock()
		delete(c.subs, ch)
		close(ch)
		c.mu.Unlock()
	}
}

// Stop terminates the coordinator and tears down all listeners cleanly.
func (c *Coordinator) Stop() {
	c.cancel()
	_ = c.ln.Close()
	c.wg.Wait()
}

func (c *Coordinator) broadcastLocked() {
	c.snap.UpdatedAt = time.Now().UTC()
	cp := cloneSnapshot(c.snap)
	for ch := range c.subs {
		select {
		case ch <- cp:
		default:
		}
	}
	c.peerMu.Lock()
	enc := c.peerEnc
	c.peerMu.Unlock()
	if enc != nil {
		_ = enc.Encode(coordWireMsg{Type: "snapshot", Snapshot: &cp})
	}
}

func (c *Coordinator) acceptLoop() {
	defer c.wg.Done()
	for {
		conn, err := c.ln.Accept()
		if err != nil {
			return
		}
		if c.ctx.Err() != nil {
			_ = conn.Close()
			return
		}
		c.handlePeer(conn)
		// One coordinated session per run; close listener after completion.
		if c.Snapshot().Done {
			_ = c.ln.Close()
			return
		}
	}
}

func (c *Coordinator) handlePeer(conn net.Conn) {
	defer conn.Close()
	br := bufio.NewReader(conn)
	enc := json.NewEncoder(conn)

	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	line, err := br.ReadBytes('\n')
	if err != nil {
		return
	}
	var auth coordWireMsg
	if err := json.Unmarshal(line, &auth); err != nil || auth.Type != "auth" || auth.Token != c.token {
		_ = enc.Encode(coordWireMsg{Type: "error", Error: "unauthorized coordinator token"})
		return
	}
	_ = conn.SetReadDeadline(time.Time{})

	c.peerMu.Lock()
	c.peerEnc = enc
	c.peerMu.Unlock()
	defer func() {
		c.peerMu.Lock()
		if c.peerEnc == enc {
			c.peerEnc = nil
		}
		c.peerMu.Unlock()
	}()

	peerHost, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
	c.mu.Lock()
	c.snap.PeerConnected = true
	c.snap.PeerAddr = conn.RemoteAddr().String()
	c.snap.Phase = "reverse"
	c.snap.Percent = 5
	c.broadcastLocked()
	c.mu.Unlock()

	// Phase A — Reverse Logic: Iran hosts ephemeral probe server, Kharej dials Iran.
	revBase, berr := findFreeBasePort(c.cfg.BindAddr, 16)
	if berr != nil {
		c.fail("no free port block for reverse probe server: " + berr.Error())
		return
	}
	revSrv, err := StartServer(ServerConfig{
		BindAddr:  c.cfg.BindAddr,
		BasePort:  revBase,
		WSSPort:   revBase + 1,
		AsymPort:  revBase + 2,
		ObfsPort:  revBase + 3,
		EnableDNS: true,
	})
	if err != nil {
		c.fail("failed to start reverse probe server: " + err.Error())
		return
	}
	revPorts := revSrv.ProtocolPorts()
	if p := revSrv.ObfsPort(); p > 0 {
		revPorts["udp-obfs"] = p
	}
	if p := revSrv.AsymPort(); p > 0 && revSrv.AsymReady() {
		revPorts["asymmetric-quic"] = p
	} else {
		delete(revPorts, "asymmetric-quic")
	}
	c.peerMu.Lock()
	_ = enc.Encode(coordWireMsg{
		Type:      "run_reverse",
		BasePort:  revSrv.BasePort(),
		ProbeTok:  revSrv.Token(),
		Ports:     revPorts,
		Protocols: c.cfg.Protocols,
	})
	c.peerMu.Unlock()

	revDone := false
	for !revDone && c.ctx.Err() == nil {
		raw, rerr := br.ReadBytes('\n')
		if rerr != nil {
			revSrv.Close()
			c.fail("peer disconnected during reverse phase: " + rerr.Error())
			return
		}
		var msg coordWireMsg
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case "row":
			if msg.Row != nil {
				c.updateRow(*msg.Row, msg.MTU)
			}
		case "reverse_done":
			revDone = true
		case "error":
			revSrv.Close()
			c.fail(msg.Error)
			return
		}
	}
	revSrv.Close()
	if c.ctx.Err() != nil {
		return
	}

	// Phase B — Direct Logic: Kharej hosts ephemeral probe server, Iran dials Kharej.
	c.mu.Lock()
	c.snap.Phase = "direct"
	c.snap.Percent = 50
	c.broadcastLocked()
	c.mu.Unlock()

	c.peerMu.Lock()
	_ = enc.Encode(coordWireMsg{Type: "serve_direct"})
	c.peerMu.Unlock()

	var directReady coordWireMsg
	for c.ctx.Err() == nil {
		raw, rerr := br.ReadBytes('\n')
		if rerr != nil {
			c.fail("peer disconnected waiting for direct server: " + rerr.Error())
			return
		}
		var msg coordWireMsg
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		if msg.Type == "direct_ready" {
			directReady = msg
			break
		}
		if msg.Type == "error" {
			c.fail(msg.Error)
			return
		}
	}

	if c.ctx.Err() != nil {
		return
	}
	c.runProbeSuite(c.ctx, "direct", peerHost, directReady.BasePort, directReady.Ports, directReady.ProbeTok, func(row CoordRow, mtu int) {
		c.updateRow(row, mtu)
	})

	// Compute final BEST SETTINGS summary & broadcast completion BEFORE sending stop so Kharej always sees Done=true.
	c.mu.Lock()
	c.snap.Phase = "done"
	c.snap.Percent = 100
	c.snap.Done = true
	c.snap.Best = computeBestSummary(c.snap.ReverseRows, c.snap.DirectRows, c.snap.PathMTU, c.snap.TCPMSSClamp)
	c.broadcastLocked()
	c.mu.Unlock()

	c.peerMu.Lock()
	_ = enc.Encode(coordWireMsg{Type: "stop"})
	c.peerMu.Unlock()
}

func (c *Coordinator) updateRow(row CoordRow, mtu int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if mtu > 0 && (c.snap.PathMTU == 0 || mtu < c.snap.PathMTU) {
		c.snap.PathMTU = mtu
		if mss := recommendedMSS(mtu); mss > 0 {
			c.snap.TCPMSSClamp = mss
		}
	}
	list := c.snap.ReverseRows
	if row.Direction == "direct" {
		list = c.snap.DirectRows
	}
	replaced := false
	for i := range list {
		if list[i].Protocol == row.Protocol {
			list[i] = row
			replaced = true
			break
		}
	}
	if !replaced {
		list = append(list, row)
	}
	if row.Direction == "direct" {
		c.snap.DirectRows = list
	} else {
		c.snap.ReverseRows = list
	}
	// Progress estimate across both phases
	total := len(c.snap.ReverseRows) + len(c.snap.DirectRows)
	doneCount := 0
	for _, r := range c.snap.ReverseRows {
		if r.Status != "QUEUED" && r.Status != "TESTING" {
			doneCount++
		}
	}
	for _, r := range c.snap.DirectRows {
		if r.Status != "QUEUED" && r.Status != "TESTING" {
			doneCount++
		}
	}
	if total > 0 {
		c.snap.Percent = (doneCount * 100) / total
	}
	c.snap.Best = computeBestSummary(c.snap.ReverseRows, c.snap.DirectRows, c.snap.PathMTU, c.snap.TCPMSSClamp)
	c.broadcastLocked()
}

func (c *Coordinator) fail(msg string) {
	c.mu.Lock()
	c.snap.Phase = "error"
	c.snap.Done = true
	c.snap.Error = msg
	c.broadcastLocked()
	c.mu.Unlock()
}

// runProbeSuite probes every protocol against host using its dedicated ephemeral port map.
func (c *Coordinator) runProbeSuite(ctx context.Context, direction, host string, basePort int, ports map[string]int, probeTok string, emit func(CoordRow, int)) {
	runProbeList(ctx, direction, host, basePort, c.cfg.Protocols, ports, probeTok, c.cfg.Pings, c.cfg.Timeout, emit)
}

func runProbeList(ctx context.Context, direction, host string, basePort int, protos []string, ports map[string]int, probeTok string, pings int, timeout time.Duration, emit func(CoordRow, int)) {
	measuredMTU := 0
	if basePort > 0 {
		mtuCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		measuredMTU = probePathMTU(mtuCtx, RunConfig{TargetHost: host, BasePort: basePort, Token: probeTok, Timeout: timeout})
		cancel()
	}
	mtuSent := false
	for _, proto := range protos {
		if ctx.Err() != nil {
			return
		}
		if proto == "icmp" {
			emit(CoordRow{Direction: direction, Protocol: proto, Status: "SKIPPED", Detail: "requires Linux CAP_NET_RAW"}, 0)
			continue
		}
		port := ports[proto]
		if port <= 0 {
			emit(CoordRow{Direction: direction, Protocol: proto, Status: "SKIPPED", Detail: "listener unavailable"}, 0)
			continue
		}
		emit(CoordRow{Direction: direction, Protocol: proto, Status: "TESTING"}, 0)

		cfg := RunConfig{
			TargetHost:    host,
			Token:         probeTok,
			BasePort:      port,
			WSSPort:       port,
			AsymPort:      port,
			ObfsPort:      port,
			ProtocolPorts: map[string]int{proto: port},
			Protocols:     []string{proto},
			Timeout:       timeout,
			Direction:     "direct",
		}
		row, _ := probeProtocolSingle(ctx, direction, proto, cfg)
		mtu := 0
		if !mtuSent && measuredMTU > 0 {
			mtu = measuredMTU
			mtuSent = true
		}
		emit(row, mtu)
	}
}

// probeProtocolSingle runs a real handshake + RTT probe against the peer's dedicated ephemeral port.
func probeProtocolSingle(ctx context.Context, direction, proto string, cfg RunConfig) (CoordRow, int) {
	port := cfg.ProtocolPorts[proto]
	row := CoordRow{Direction: direction, Protocol: proto, Status: "DOWN"}
	pCtx, cancel := context.WithTimeout(ctx, max(cfg.Timeout, 4*time.Second))
	defer cancel()
	start := time.Now()
	conn, err := dialProtocol(pCtx, cfg, proto, port)
	if err != nil {
		row.Detail = err.Error()
		row.LossPct = 100
		if strings.HasPrefix(err.Error(), "SKIPPED:") {
			row.Status = "SKIPPED"
		}
		return row, 0
	}
	defer conn.Close()
	rtt := float64(time.Since(start).Microseconds()) / 1000.0
	row.Status = "OK"
	row.RTTMs = rtt
	row.Score = scoreFromMetrics(rtt, 0, 0)
	return row, 0
}

func findFreeBasePort(bind string, span int) (int, error) {
	if span < 1 {
		span = 16
	}
	for attempt := 0; attempt < 24; attempt++ {
		base := 31000 + attempt*span
		if base+span > 65000 {
			break
		}
		ok := true
		var lns []net.Listener
		var pcs []net.PacketConn
		for off := 0; off < span; off++ {
			addr := net.JoinHostPort(bind, strconv.Itoa(base+off))
			ln, err := net.Listen("tcp", addr)
			if err != nil {
				ok = false
				break
			}
			lns = append(lns, ln)
			pc, uerr := net.ListenPacket("udp", addr)
			if uerr != nil {
				ok = false
				break
			}
			pcs = append(pcs, pc)
		}
		for _, ln := range lns {
			_ = ln.Close()
		}
		for _, pc := range pcs {
			_ = pc.Close()
		}
		if ok {
			return base, nil
		}
	}
	return 0, errors.New("could not find a free contiguous probe port block")
}

func scoreFromMetrics(rttMs, jitterMs, lossPct float64) int {
	score := 100.0 - lossPct*1.5 - rttMs*0.15 - jitterMs*0.5
	if score < 0 {
		return 0
	}
	if score > 100 {
		return 100
	}
	return int(score)
}

func computeBestSummary(rev, dir []CoordRow, mtu, mss int) CoordBestSummary {
	pick := func(rows []CoordRow) *CoordRow {
		var best *CoordRow
		for i := range rows {
			r := rows[i]
			if r.Status != "OK" && r.Status != "UNSTABLE" {
				continue
			}
			if best == nil || (r.Status == "OK" && best.Status != "OK") || (r.Status == best.Status && r.Score > best.Score) {
				cp := r
				best = &cp
			}
		}
		return best
	}
	bRev := pick(rev)
	bDir := pick(dir)
	preset := "balance"
	if bRev != nil && bRev.LossPct > 5 {
		preset = "aggressive"
	} else if bRev != nil && bRev.RTTMs < 60 && bRev.LossPct == 0 {
		preset = "turbo"
	}
	return CoordBestSummary{
		BestReverse:       bRev,
		BestDirect:        bDir,
		RecommendedPreset: preset,
		PathMTU:           mtu,
		TCPMSSClamp:       mss,
		HeartbeatSec:      3,
	}
}

func cloneSnapshot(s CoordSnapshot) CoordSnapshot {
	cp := s
	if s.ReverseRows != nil {
		cp.ReverseRows = append([]CoordRow(nil), s.ReverseRows...)
	}
	if s.DirectRows != nil {
		cp.DirectRows = append([]CoordRow(nil), s.DirectRows...)
	}
	if s.Best.BestReverse != nil {
		r := *s.Best.BestReverse
		cp.Best.BestReverse = &r
	}
	if s.Best.BestDirect != nil {
		r := *s.Best.BestDirect
		cp.Best.BestDirect = &r
	}
	return cp
}

// JoinCoordinator connects Kharej to Iran's coordinator, executes both Reverse (dial) and Direct (serve)
// phases, and calls onUpdate on every synchronized snapshot streamed back by Iran.
func JoinCoordinator(ctx context.Context, code, localBind string, onUpdate func(CoordSnapshot)) (CoordSnapshot, error) {
	host, port, token, err := ParseCoordinatorCode(code)
	if err != nil {
		return CoordSnapshot{}, err
	}
	if strings.TrimSpace(localBind) == "" {
		localBind = "0.0.0.0"
	}
	d := net.Dialer{Timeout: 10 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return CoordSnapshot{}, fmt.Errorf("connect to coordinator %s:%d: %w", host, port, err)
	}
	defer conn.Close()

	enc := json.NewEncoder(conn)
	br := bufio.NewReader(conn)
	if err := enc.Encode(coordWireMsg{Type: "auth", Token: token}); err != nil {
		return CoordSnapshot{}, err
	}

	var last CoordSnapshot
	var dirSrv *Server
	defer func() {
		if dirSrv != nil {
			dirSrv.Close()
		}
	}()

	for ctx.Err() == nil {
		raw, rerr := br.ReadBytes('\n')
		if rerr != nil {
			if last.Done {
				return last, nil
			}
			return last, rerr
		}
		var msg coordWireMsg
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case "snapshot":
			if msg.Snapshot != nil {
				last = *msg.Snapshot
				if onUpdate != nil {
					onUpdate(cloneSnapshot(last))
				}
				if last.Done {
					if last.Error != "" {
						return last, errors.New(last.Error)
					}
					return last, nil
				}
			}
		case "run_reverse":
			protos := msg.Protocols
			if len(protos) == 0 {
				protos = []string{"tcp-tls", "wss-tls", "h2-tls", "split-http", "quic", "udp-obfs", "wg-udp", "asymmetric-quic", "dnstt", "icmp"}
			}
			go func(base int, ports map[string]int, list []string, ptok string) {
				runProbeList(ctx, "reverse", host, base, list, ports, ptok, 4, 4*time.Second, func(row CoordRow, mtu int) {
					_ = enc.Encode(coordWireMsg{Type: "row", Row: &row, MTU: mtu})
				})
				_ = enc.Encode(coordWireMsg{Type: "reverse_done"})
			}(msg.BasePort, msg.Ports, protos, msg.ProbeTok)
		case "serve_direct":
			dirBase, berr := findFreeBasePort(localBind, 16)
			if berr != nil {
				_ = enc.Encode(coordWireMsg{Type: "error", Error: berr.Error()})
				return last, berr
			}
			srv, serr := StartServer(ServerConfig{
				BindAddr:  localBind,
				BasePort:  dirBase,
				WSSPort:   dirBase + 1,
				AsymPort:  dirBase + 2,
				ObfsPort:  dirBase + 3,
				EnableDNS: true,
			})
			if serr != nil {
				_ = enc.Encode(coordWireMsg{Type: "error", Error: serr.Error()})
				return last, serr
			}
			dirSrv = srv
			dirPorts := srv.ProtocolPorts()
			if p := srv.ObfsPort(); p > 0 {
				dirPorts["udp-obfs"] = p
			}
			if p := srv.AsymPort(); p > 0 && srv.AsymReady() {
				dirPorts["asymmetric-quic"] = p
			} else {
				delete(dirPorts, "asymmetric-quic")
			}
			_ = enc.Encode(coordWireMsg{
				Type:     "direct_ready",
				BasePort: srv.BasePort(),
				ProbeTok: srv.Token(),
				Ports:    dirPorts,
			})
		case "stop":
			return last, nil
		case "error":
			return last, errors.New(msg.Error)
		}
	}
	return last, ctx.Err()
}
