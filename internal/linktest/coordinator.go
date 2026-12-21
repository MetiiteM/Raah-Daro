package linktest

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"runtime"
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
	BestReverse          *CoordRow `json:"best_reverse,omitempty"`
	BestDirect           *CoordRow `json:"best_direct,omitempty"`
	RecommendedDirection string    `json:"recommended_direction,omitempty"`
	RecommendedPreset    string    `json:"recommended_preset"`
	PathMTU              int       `json:"path_mtu"`
	TCPMSSClamp          int       `json:"tcp_mss_clamp"`
	HeartbeatSec         int       `json:"heartbeat_sec"`
}

// CoordSnapshot is the complete synchronized state for both CLI and Web Panel SSE.
type CoordSnapshot struct {
	Code           string           `json:"code"`
	JoinCommand    string           `json:"join_command"`
	Host           string           `json:"host"`
	Port           int              `json:"port"`
	Pin            string           `json:"pin,omitempty"`
	Depth          string           `json:"depth"`           // "quick" | "standard" | "deep"
	DirectionScope string           `json:"direction_scope"` // "both" | "reverse" | "direct"
	Phase          string           `json:"phase"`           // "waiting_peer" | "reverse" | "direct" | "done" | "error"
	Percent        int              `json:"percent"`
	Done           bool             `json:"done"`
	Error          string           `json:"error,omitempty"`
	PeerConnected  bool             `json:"peer_connected"`
	PeerAddr       string           `json:"peer_addr,omitempty"`
	ReverseRows    []CoordRow       `json:"reverse_rows"`
	DirectRows     []CoordRow       `json:"direct_rows"`
	PathMTU        int              `json:"path_mtu"`
	TCPMSSClamp    int              `json:"tcp_mss_clamp"`
	Best           CoordBestSummary `json:"best"`
	StartedAt      time.Time        `json:"started_at,omitempty"`
	ElapsedSec     int              `json:"elapsed_sec"`
	UpdatedAt      time.Time        `json:"updated_at"`
}

type coordWireMsg struct {
	Type           string            `json:"type"` // "auth" | "snapshot" | "run_reverse" | "reverse_done" | "serve_direct" | "direct_ready" | "row" | "stop" | "error"
	Token          string            `json:"token,omitempty"`
	BasePort       int               `json:"base_port,omitempty"`
	ProbeTok       string            `json:"probe_tok,omitempty"`
	Ports          map[string]int    `json:"ports,omitempty"`
	Protocols      []string          `json:"protocols,omitempty"`
	Pings          int               `json:"pings,omitempty"`
	SpeedMs        int64             `json:"speed_ms,omitempty"`
	Depth          string            `json:"depth,omitempty"`
	DirectionScope string            `json:"direction_scope,omitempty"`
	Row            *CoordRow         `json:"row,omitempty"`
	Snapshot       *CoordSnapshot    `json:"snapshot,omitempty"`
	MTU            int               `json:"mtu,omitempty"`
	Error          string            `json:"error,omitempty"`
	Meta           map[string]string `json:"meta,omitempty"`
}

// CoordinatorConfig configures an Iran-hosted dual-side benchmark coordinator.
type CoordinatorConfig struct {
	BindAddr       string // e.g. "0.0.0.0" or "127.0.0.1"
	PublicHost     string // IP/host embedded in RD-TEST1| code
	Port           int    // 0 picks a free ephemeral TCP port
	Protocols      []string
	Depth          string // "quick" | "standard" | "deep"
	DirectionScope string // "both" | "reverse" | "direct"
	Pings          int
	SpeedTime      time.Duration
	Timeout        time.Duration
}

// NormalizeDepth maps user input into ("quick"|"standard"|"deep", pings, speedDuration).
func NormalizeDepth(raw string) (string, int, time.Duration) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "quick":
		return "quick", 3, 0
	case "deep":
		return "deep", 10, 6 * time.Second
	default:
		return "standard", 6, 3 * time.Second
	}
}

// NormalizeDirectionScope maps user input into "both" | "reverse" | "direct".
func NormalizeDirectionScope(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "reverse":
		return "reverse"
	case "direct":
		return "direct"
	default:
		return "both"
	}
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
	depth, defPings, defSpeed := NormalizeDepth(c.Depth)
	c.Depth = depth
	c.DirectionScope = NormalizeDirectionScope(c.DirectionScope)
	if c.Pings <= 0 {
		c.Pings = defPings
	}
	if depth == "quick" {
		c.SpeedTime = 0
	} else if c.SpeedTime == 0 {
		c.SpeedTime = defSpeed
	}
	if c.Timeout <= 0 {
		c.Timeout = 5 * time.Second
	}
	return c
}

// canProbeRawICMP checks actual runtime privilege for raw ICMP sockets (never hardcoded SKIPPED).
func canProbeRawICMP() (bool, string) {
	if runtime.GOOS != "linux" {
		return false, "icmp requires Linux raw sockets"
	}
	if os.Geteuid() != 0 {
		pc, err := net.ListenPacket("ip4:icmp", "0.0.0.0")
		if err != nil {
			return false, "requires Linux CAP_NET_RAW or root"
		}
		_ = pc.Close()
		return true, ""
	}
	pc, err := net.ListenPacket("ip4:icmp", "0.0.0.0")
	if err != nil {
		return false, "raw ICMP unavailable: " + err.Error()
	}
	_ = pc.Close()
	return true, ""
}

// FormatCoordinatorCode builds the compact join token for Kharej (without pin for backwards compat).
func FormatCoordinatorCode(host string, port int, token string) string {
	return fmt.Sprintf("%s%s|%d|%s", CoordinatorCodePrefix, strings.TrimSpace(host), port, strings.TrimSpace(token))
}

// FormatPinnedCoordinatorCode builds a TLS 1.3 pinned RD-TEST1|host|port|token|pin join code.
func FormatPinnedCoordinatorCode(host string, port int, token, certPin string) string {
	return fmt.Sprintf("%s%s|%d|%s|%s", CoordinatorCodePrefix, strings.TrimSpace(host), port, strings.TrimSpace(token), strings.TrimSpace(certPin))
}

// ParseCoordinatorCode parses an RD-TEST1|host|port|token[|pin] string.
func ParseCoordinatorCode(raw string) (host string, port int, token string, err error) {
	host, port, token, _, err = ParsePinnedCoordinatorCode(raw)
	return host, port, token, err
}

// ParsePinnedCoordinatorCode parses host, port, token, and optional SHA-256 TLS cert pin.
func ParsePinnedCoordinatorCode(raw string) (host string, port int, token string, pin string, err error) {
	s := strings.TrimSpace(strings.Trim(raw, `"'`))
	if !strings.HasPrefix(s, CoordinatorCodePrefix) {
		return "", 0, "", "", errors.New("invalid coordinator code (expected RD-TEST1|host|port|token[|pin])")
	}
	parts := strings.Split(strings.TrimPrefix(s, CoordinatorCodePrefix), "|")
	if len(parts) < 3 {
		return "", 0, "", "", errors.New("incomplete coordinator code (expected host|port|token)")
	}
	host = strings.TrimSpace(parts[0])
	port, err = strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil || port < 1 || port > 65535 {
		return "", 0, "", "", errors.New("invalid coordinator port")
	}
	token = strings.TrimSpace(parts[2])
	if len(parts) >= 4 {
		pin = strings.ToLower(strings.TrimSpace(parts[3]))
	}
	if host == "" || token == "" {
		return "", 0, "", "", errors.New("coordinator host and token are required")
	}
	return host, port, token, pin, nil
}

// Coordinator runs on Iran over ephemeral pinned TLS 1.3, orchestrating Reverse & Direct phases
// and syncing live benchmark results to both ends simultaneously.
type Coordinator struct {
	cfg    CoordinatorConfig
	token  string
	pin    string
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

// StartCoordinator opens a TLS 1.3 coordinator on Iran with an ephemeral pinned certificate.
func StartCoordinator(parent context.Context, rawCfg CoordinatorConfig) (*Coordinator, error) {
	cfg := rawCfg.withDefaults()
	cert, err := generateEphemeralCert()
	if err != nil {
		return nil, fmt.Errorf("generate coordinator TLS cert: %w", err)
	}
	leafSum := sha256.Sum256(cert.Certificate[0])
	pin := hex.EncodeToString(leafSum[:])

	tlsCfg := &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS13,
	}
	addr := net.JoinHostPort(cfg.BindAddr, strconv.Itoa(cfg.Port))
	ln, err := tls.Listen("tcp", addr, tlsCfg)
	if err != nil {
		return nil, fmt.Errorf("start linktest coordinator on %s: %w", addr, err)
	}
	actualPort := ln.Addr().(*net.TCPAddr).Port
	tokBytes := make([]byte, 8)
	_, _ = rand.Read(tokBytes)
	token := "CT-" + hex.EncodeToString(tokBytes)

	ctx, cancel := context.WithCancel(parent)
	code := FormatPinnedCoordinatorCode(cfg.PublicHost, actualPort, token, pin)

	icmpOK, icmpReason := canProbeRawICMP()
	initRows := func(dir string) []CoordRow {
		if cfg.DirectionScope != "both" && cfg.DirectionScope != dir {
			return nil
		}
		out := make([]CoordRow, 0, len(cfg.Protocols))
		for _, p := range cfg.Protocols {
			st := "QUEUED"
			det := ""
			if p == "icmp" && !icmpOK {
				st = "SKIPPED"
				det = icmpReason
			}
			out = append(out, CoordRow{Direction: dir, Protocol: p, Status: st, Detail: det})
		}
		return out
	}

	c := &Coordinator{
		cfg:    cfg,
		token:  token,
		pin:    pin,
		ln:     ln,
		ctx:    ctx,
		cancel: cancel,
		subs:   make(map[chan CoordSnapshot]struct{}),
		snap: CoordSnapshot{
			Code:           code,
			JoinCommand:    fmt.Sprintf("rd test join '%s'", code),
			Host:           cfg.PublicHost,
			Port:           actualPort,
			Pin:            pin,
			Depth:          cfg.Depth,
			DirectionScope: cfg.DirectionScope,
			Phase:          "waiting_peer",
			ReverseRows:    initRows("reverse"),
			DirectRows:     initRows("direct"),
			Best: CoordBestSummary{

				HeartbeatSec: 3,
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
	ch := make(chan CoordSnapshot, 64)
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
			if cp.Done {
				// Keep the terminal event even for a slow subscriber.
				select {
				case <-ch:
				default:
				}
				ch <- cp
			}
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
	stop := context.AfterFunc(c.ctx, func() { _ = c.ln.Close() })
	defer stop()
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.ctx.Err() != nil && !c.snap.Done {
			c.snap.Done, c.snap.Phase, c.snap.Error = true, "cancelled", ""
			c.snap.Best = CoordBestSummary{}
			c.broadcastLocked()
		}
	}()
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
		if c.Snapshot().Done {
			_ = c.ln.Close()
			return
		}
	}
}

func (c *Coordinator) handlePeer(conn net.Conn) {
	defer conn.Close()
	interrupt := context.AfterFunc(c.ctx, func() { _ = conn.Close() })
	defer interrupt()
	br := bufio.NewReader(conn)
	enc := json.NewEncoder(conn)

	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	line, err := br.ReadBytes('\n')
	if err != nil {
		return
	}
	var auth coordWireMsg
	if err := json.Unmarshal(line, &auth); err != nil || auth.Type != "auth" ||
		subtle.ConstantTimeCompare([]byte(auth.Token), []byte(c.token)) != 1 {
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
	runRev := c.cfg.DirectionScope != "direct"
	runDir := c.cfg.DirectionScope != "reverse"
	c.snap.StartedAt = time.Now().UTC()
	c.snap.PeerConnected = true
	c.snap.PeerAddr = conn.RemoteAddr().String()
	if runRev {
		c.snap.Phase = "reverse"
	} else {
		c.snap.Phase = "direct"
	}
	c.snap.Percent = 5
	c.broadcastLocked()
	c.mu.Unlock()

	if runRev {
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
			Type:           "run_reverse",
			BasePort:       revSrv.BasePort(),
			ProbeTok:       revSrv.Token(),
			Ports:          revPorts,
			Protocols:      c.cfg.Protocols,
			Pings:          c.cfg.Pings,
			SpeedMs:        c.cfg.SpeedTime.Milliseconds(),
			Depth:          c.cfg.Depth,
			DirectionScope: c.cfg.DirectionScope,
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
	}
	if c.ctx.Err() != nil {
		return
	}

	if runDir {
		// Phase B — Direct Logic: Kharej hosts ephemeral probe server, Iran dials Kharej.
		c.mu.Lock()
		c.snap.Phase = "direct"
		if runRev {
			c.snap.Percent = 50
		} else {
			c.snap.Percent = 10
		}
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
	}

	if c.ctx.Err() != nil {
		return
	}
	// Broadcast final Done snapshot BEFORE sending stop so Kharej always sees Done=true.
	c.mu.Lock()
	c.snap.Phase = "done"
	c.snap.Percent = 100
	c.snap.Done = true
	if !c.snap.StartedAt.IsZero() {
		c.snap.ElapsedSec = int(time.Since(c.snap.StartedAt).Seconds())
	}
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
	if !c.snap.StartedAt.IsZero() {
		c.snap.ElapsedSec = int(time.Since(c.snap.StartedAt).Seconds())
	}
	c.snap.Best = computeBestSummary(c.snap.ReverseRows, c.snap.DirectRows, c.snap.PathMTU, c.snap.TCPMSSClamp)
	c.broadcastLocked()
}

func (c *Coordinator) fail(msg string) {
	if c.ctx.Err() != nil {
		return
	}
	c.mu.Lock()
	c.snap.Best = CoordBestSummary{}
	c.snap.Phase = "error"
	c.snap.Done = true
	c.snap.Error = msg
	c.broadcastLocked()
	c.mu.Unlock()
}

func (c *Coordinator) runProbeSuite(ctx context.Context, direction, host string, basePort int, ports map[string]int, probeTok string, emit func(CoordRow, int)) {
	runProbeList(ctx, direction, host, basePort, c.cfg.Protocols, ports, probeTok, c.cfg.Pings, c.cfg.SpeedTime, c.cfg.Timeout, emit)
}

func runProbeList(ctx context.Context, direction, host string, basePort int, protos []string, ports map[string]int, probeTok string, pings int, speedDur, timeout time.Duration, emit func(CoordRow, int)) {
	measuredMTU := 0
	if basePort > 0 {
		mtuCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		measuredMTU = probePathMTU(mtuCtx, RunConfig{TargetHost: host, BasePort: basePort, Token: probeTok, Timeout: timeout})
		cancel()
	}
	mtuSent := false
	icmpOK, icmpReason := canProbeRawICMP()
	for _, proto := range protos {
		if ctx.Err() != nil {
			return
		}
		if proto == "icmp" && !icmpOK {
			emit(CoordRow{Direction: direction, Protocol: proto, Status: "SKIPPED", Detail: icmpReason}, 0)
			continue
		}
		port := ports[proto]
		if port <= 0 {
			reason := "listener unavailable"
			if proto == "asymmetric-quic" {
				reason = "needs CAP_NET_RAW (enable in Manage -> System)"
			}
			emit(CoordRow{Direction: direction, Protocol: proto, Status: "SKIPPED", Detail: reason}, 0)
			continue
		}
		emit(CoordRow{Direction: direction, Protocol: proto, Status: "TESTING"}, 0)

		payloadCap := 64 * 1024 * 1024
		if speedDur <= 0 {
			payloadCap = 0
		}
		cfg := RunConfig{
			TargetHost:    host,
			Token:         probeTok,
			BasePort:      port,
			WSSPort:       port,
			AsymPort:      port,
			ObfsPort:      port,
			ProtocolPorts: map[string]int{proto: port},
			Protocols:     []string{proto},
			PingCount:     pings,
			Timeout:       timeout,
			Direction:     "direct",
			PayloadBytes:  payloadCap,
			SpeedDuration: speedDur,
			skipMTU:       true,
			echoOnly:      speedDur <= 0,
		}
		row := probeProtocolReal(ctx, direction, proto, cfg)
		mtu := 0
		if !mtuSent && measuredMTU > 0 {
			mtu = measuredMTU
			mtuSent = true
		}
		emit(row, mtu)
	}
}

// probeProtocolReal runs real multi-sample echo pings (RTT, Jitter, Loss) and a brief
// upload/download throughput burst via the existing battle-tested linktest.Run engine.
func probeProtocolReal(ctx context.Context, direction, proto string, cfg RunConfig) CoordRow {
	row := CoordRow{Direction: direction, Protocol: proto, Status: "DOWN"}
	pCtx, cancel := context.WithTimeout(ctx, max(cfg.Timeout*3, 18*time.Second))
	defer cancel()

	rep, err := Run(pCtx, cfg)
	if err != nil {
		row.LossPct = 100
		row.Detail = err.Error()
		if strings.HasPrefix(err.Error(), "SKIPPED:") {
			row.Status = "SKIPPED"
		}
		return row
	}
	if len(rep.Results) == 0 {
		row.LossPct = 100
		row.Detail = "no probe result returned"
		return row
	}
	return measuredRow(row, rep.Results[0], cfg.echoOnly)
}

func measuredRow(row CoordRow, res ProtocolResult, echoOnly bool) CoordRow {
	row.RTTMs = res.AvgRTTMs
	row.JitterMs = res.JitterMs
	row.LossPct = res.LossPct
	row.UpMbps = res.Upload.Mbps
	row.DownMbps = res.Download.Mbps
	row.Score = int(res.Score)
	if echoOnly && (res.Status == StatusPass || res.Status == StatusLossy || res.Status == StatusUnstable) && row.LossPct < 100 {
		row.Score = scoreFromMetrics(row.RTTMs, row.JitterMs, row.LossPct)
	}
	row.Detail = res.Error
	incomplete := !echoOnly && (res.Upload.Status != DirectionPass || res.Download.Status != DirectionPass || row.UpMbps <= 0 || row.DownMbps <= 0)
	if echoOnly && (res.Status == StatusPass || res.Status == StatusLossy) {
		row.Detail = "Echo only"
	}
	if incomplete && (res.Status == StatusPass || res.Status == StatusLossy || res.Status == StatusUnstable) {
		if row.Detail == "" {
			row.Detail = fmt.Sprintf("Incomplete speed test: upload %s, download %s", res.Upload.Status, res.Download.Status)
		}
	}
	switch res.Status {
	case StatusSkipped:
		row.Status = "SKIPPED"
		row.Score = 0
	case StatusCancelled:
		row.Status = "UNSTABLE"
		row.Score = 0
		if row.Detail == "" {
			row.Detail = "Test cancelled or timed out"
		}
	case StatusBlocked:
		if row.LossPct < 50 && row.RTTMs > 0 && incomplete {
			row.Status = "UNSTABLE"
			if row.Detail == "" {
				row.Detail = "ping ok, speed timeout"
			}
		} else {
			row.Status = "DOWN"
			row.Score = 0
			if row.Detail == "" {
				row.Detail = "handshake timeout"
			}
		}
	case StatusUnstable, StatusLossy:
		row.Status = "UNSTABLE"
		if row.Detail == "" && incomplete {
			row.Detail = "ping ok, speed timeout"
		}
	default:
		if row.LossPct >= 99.9 {
			row.Status = "DOWN"
			row.Score = 0
		} else if incomplete {
			row.Status = "UNSTABLE"
			if row.Detail == "" {
				row.Detail = "ping ok, speed timeout"
			}
		} else if row.LossPct > 5 || row.JitterMs > 30 {
			row.Status = "UNSTABLE"
		} else {
			row.Status = "OK"
		}
	}
	// Hard invariant: DOWN or SKIPPED rows can never display a non-zero score.
	if row.Status == "DOWN" || row.Status == "SKIPPED" || incomplete {
		row.Score = 0
	}
	return row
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

// Winner returns the preferred row for the measured direction.
func (b CoordBestSummary) Winner() *CoordRow {
	if b.RecommendedDirection == "direct" {
		return b.BestDirect
	}
	if b.BestReverse != nil {
		return b.BestReverse
	}
	return b.BestDirect
}

func computeBestSummary(rev, dir []CoordRow, mtu, mss int) CoordBestSummary {
	pick := func(rows []CoordRow) *CoordRow {
		var best *CoordRow
		for i := range rows {
			r := rows[i]
			if r.Score <= 0 || (r.Status != "OK" && r.Status != "UNSTABLE") {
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
	winner := bRev
	direction, preset := "", ""
	if winner != nil {
		direction = "reverse"
	}
	if bDir != nil && (winner == nil || (bDir.Status == "OK" && winner.Status != "OK") || (bDir.Status == winner.Status && bDir.Score > winner.Score)) {
		winner, direction = bDir, "direct"
	}
	if winner != nil {
		preset = "balance"
		if winner.LossPct > 5 {
			preset = "aggressive"
		} else if winner.Status == "OK" && winner.RTTMs < 60 && winner.LossPct == 0 {
			preset = "turbo"
		}
	}
	return CoordBestSummary{
		BestReverse:          bRev,
		BestDirect:           bDir,
		RecommendedPreset:    preset,
		RecommendedDirection: direction,
		PathMTU:              mtu,
		TCPMSSClamp:          mss,
		HeartbeatSec:         3,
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

// JoinCoordinator connects Kharej to Iran's TLS 1.3 pinned coordinator, executes both
// Reverse (dial) and Direct (serve) phases with mutex-protected JSON writes, and calls
// onUpdate on every synchronized snapshot streamed back by Iran.
func JoinCoordinator(ctx context.Context, code, localBind string, onUpdate func(CoordSnapshot)) (CoordSnapshot, error) {
	host, port, token, pin, err := ParsePinnedCoordinatorCode(code)
	if err != nil {
		return CoordSnapshot{}, err
	}
	if strings.TrimSpace(localBind) == "" {
		localBind = "0.0.0.0"
	}
	tlsCfg := coordinatorClientTLS(pin)
	d := tls.Dialer{
		NetDialer: &net.Dialer{Timeout: 10 * time.Second},
		Config:    tlsCfg,
	}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return CoordSnapshot{}, fmt.Errorf("connect to coordinator %s:%d: %w", host, port, err)
	}
	ctx, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	interrupt := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer func() {
		cancel()
		interrupt()
		_ = conn.Close()
		workers.Wait()
	}()

	var encMu sync.Mutex
	enc := json.NewEncoder(conn)
	sendMsg := func(m coordWireMsg) error {
		encMu.Lock()
		defer encMu.Unlock()
		return enc.Encode(m)
	}

	br := bufio.NewReader(conn)
	if err := sendMsg(coordWireMsg{Type: "auth", Token: token}); err != nil {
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
			if ctx.Err() != nil {
				return last, ctx.Err()
			}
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
			pings := msg.Pings
			if pings <= 0 {
				pings = 6
			}
			speed := time.Duration(msg.SpeedMs) * time.Millisecond
			if msg.Depth == "" && speed == 0 {
				speed = 3 * time.Second
			}
			workers.Add(1)
			go func(base int, ports map[string]int, list []string, ptok string, np int, sd time.Duration) {
				defer workers.Done()
				runProbeList(ctx, "reverse", host, base, list, ports, ptok, np, sd, 5*time.Second, func(row CoordRow, mtu int) {
					_ = sendMsg(coordWireMsg{Type: "row", Row: &row, MTU: mtu})
				})
				_ = sendMsg(coordWireMsg{Type: "reverse_done"})
			}(msg.BasePort, msg.Ports, protos, msg.ProbeTok, pings, speed)
		case "serve_direct":
			dirBase, berr := findFreeBasePort(localBind, 16)
			if berr != nil {
				_ = sendMsg(coordWireMsg{Type: "error", Error: berr.Error()})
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
				_ = sendMsg(coordWireMsg{Type: "error", Error: serr.Error()})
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
			_ = sendMsg(coordWireMsg{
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

func coordinatorClientTLS(pin string) *tls.Config {
	tlsCfg := &tls.Config{
		InsecureSkipVerify: true, // Strictly verified by SHA-256 cert pin when provided.
		MinVersion:         tls.VersionTLS13,
	}
	if pin != "" {
		tlsCfg.VerifyPeerCertificate = func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return errors.New("coordinator certificate missing")
			}
			sum := sha256.Sum256(rawCerts[0])
			got := hex.EncodeToString(sum[:])
			if subtle.ConstantTimeCompare([]byte(got), []byte(pin)) != 1 {
				return errors.New("coordinator TLS certificate pin mismatch")
			}
			return nil
		}
	}
	return tlsCfg
}
