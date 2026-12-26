package session

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"raah-daro/internal/control"
	"sync"
	"sync/atomic"
	"time"

	"raah-daro/internal/health"
	"raah-daro/internal/identity"
	"raah-daro/internal/mux"
	"raah-daro/internal/perf"
)

// Config tunes session handshake, heartbeat, health monitoring, and dead-peer detection timeouts.
type Config struct {
	Traffic             *Traffic
	Exchange            *control.Exchange
	EnableTCPResume     bool
	Carrier             string
	PerfProfile         perf.Profile
	HandshakeTimeout    time.Duration
	HeartbeatInterval   time.Duration
	DegradedAfter       time.Duration
	DeadTimeout         time.Duration
	ControlWriteTimeout time.Duration
	AdaptiveTimers      bool
	StallTimeout        time.Duration
	OneWayMisses        int
	HealthWeights       health.Weights
	OnStateChange       func(PathInfo)
}

// DefaultConfig returns the standard operational timeouts and adaptive health defaults for sessions.
func DefaultConfig() Config {
	return Config{
		Carrier:             "tcp-tls",
		PerfProfile:         perf.ProfileBalanced,
		HandshakeTimeout:    10 * time.Second,
		HeartbeatInterval:   3 * time.Second,
		DegradedAfter:       6 * time.Second,
		DeadTimeout:         12 * time.Second,
		ControlWriteTimeout: 5 * time.Second,
		AdaptiveTimers:      true,
		StallTimeout:        6 * time.Second,
		OneWayMisses:        3,
		HealthWeights:       health.DefaultWeights(),
	}
}

func (c Config) withDefaults() Config {
	if c.Carrier == "" {
		c.Carrier = "tcp-tls"
	}
	if normProf, err := perf.NormalizeProfile(string(c.PerfProfile)); err == nil {
		c.PerfProfile = normProf
	} else {
		c.PerfProfile = perf.ProfileBalanced
	}
	if c.HandshakeTimeout <= 0 {
		c.HandshakeTimeout = 10 * time.Second
	}
	if c.HeartbeatInterval <= 0 {
		c.HeartbeatInterval = 3 * time.Second
	}
	if c.DeadTimeout <= 0 {
		c.DeadTimeout = 4 * c.HeartbeatInterval
	}
	if c.DegradedAfter <= 0 {
		c.DegradedAfter = c.DeadTimeout / 2
	}
	if c.DegradedAfter >= c.DeadTimeout {
		c.DegradedAfter = (c.DeadTimeout * 2) / 3
		if c.DegradedAfter <= 0 {
			c.DegradedAfter = c.DeadTimeout
		}
	}
	if c.ControlWriteTimeout <= 0 {
		half := c.DeadTimeout / 2
		if half > 5*time.Second {
			half = 5 * time.Second
		}
		if half < 50*time.Millisecond {
			half = 50 * time.Millisecond
		}
		if half > c.DeadTimeout {
			half = c.DeadTimeout
		}
		c.ControlWriteTimeout = half
	}
	if c.StallTimeout <= 0 {
		if c.DeadTimeout > 0 && c.DeadTimeout < 12*time.Second {
			st := c.DeadTimeout / 2
			if st < 150*time.Millisecond {
				st = 150 * time.Millisecond
			}
			c.StallTimeout = st
		} else {
			c.StallTimeout = 6 * time.Second
		}
	}
	if c.OneWayMisses <= 0 {
		c.OneWayMisses = 3
	}
	if c.HealthWeights.RTT+c.HealthWeights.Loss == 0 {
		c.HealthWeights = health.DefaultWeights()
	}
	return c
}

func healthThresholdsForConfig(cfg Config) health.Thresholds {
	th := health.DefaultThresholds()
	th.StallTimeout = cfg.StallTimeout
	th.OneWayMisses = cfg.OneWayMisses
	if cfg.HeartbeatInterval > 0 && cfg.HeartbeatInterval < th.MinHeartbeat {
		th.MinHeartbeat = cfg.HeartbeatInterval
	}
	if cfg.DeadTimeout > 0 && cfg.DeadTimeout < th.MinDeadTimeout {
		th.MinDeadTimeout = cfg.DeadTimeout
	}
	return th
}

// StreamMux abstracts the underlying stream multiplexer (smux over TCP/WSS TLS, or native QUIC streams).
type StreamMux interface {
	OpenStream() (net.Conn, error)
	AcceptStream() (net.Conn, error)
	Close() error
	SetDeadline(time.Time) error
	SetResetEnabled(bool)
}

type smuxAdapter struct {
	*mux.Session
}

func (a smuxAdapter) OpenStream() (net.Conn, error)   { return a.Session.OpenStream() }
func (a smuxAdapter) AcceptStream() (net.Conn, error) { return a.Session.AcceptStream() }

// PerfProfile returns the active performance profile configured for this session.
func (s *Session) PerfProfile() perf.Profile {
	if s == nil {
		return perf.ProfileBalanced
	}
	if s.cfg.PerfProfile == "" {
		return perf.ProfileBalanced
	}
	return s.cfg.PerfProfile
}

// Session represents an established, authenticated, multiplexed Raah-Daro tunnel session.
type Session struct {
	myID            *identity.Identity
	cfg             Config
	carrier         string
	rawConn         net.Conn
	muxSession      StreamMux
	isDialer        bool
	dialerNodeID    string
	remoteNodeID    string
	remoteRole      string
	remoteFP        string
	remoteTCPResume bool
	remoteAddr      string
	sessionID       string
	pathID          string
	createdAt       time.Time

	controlStream  net.Conn
	controlWriteMu sync.Mutex
	controlEnc     *json.Encoder
	controlDec     *boundedControlDecoder

	monitor *health.Monitor

	mu               sync.RWMutex
	state            PathState
	lastRTT          time.Duration
	ewmaRTT          time.Duration
	lastSeen         time.Time
	activeHeartbeat  time.Duration
	activeDegraded   time.Duration
	activeDead       time.Duration
	healthMetrics    health.Metrics
	confirmedUpSince time.Time
	unhealthySince   time.Time
	closed           bool
	closeReason      string
	stopChan         chan struct{}

	pingSeq            uint64
	inFlightWriteBytes atomic.Int64
	dataConfirmedDelta atomic.Uint64
	lastPayloadRead    atomic.Int64
	explicitPending    atomic.Uint64
	explicitConfirmed  atomic.Uint64
}

// MaxControlMessageBytes caps the maximum size of any single JSON control message
// decoded from the control stream without altering the wire protocol.
const MaxControlMessageBytes = 64 * 1024

// ErrControlMessageTooLarge is returned when a peer sends a control message exceeding MaxControlMessageBytes.
var ErrControlMessageTooLarge = errors.New("control message exceeds maximum allowed size")

type resettableLimitReader struct {
	r   io.Reader
	rem int64
	max int64
}

func (l *resettableLimitReader) Read(p []byte) (int, error) {
	if l.rem <= 0 {
		return 0, ErrControlMessageTooLarge
	}
	if int64(len(p)) > l.rem {
		p = p[:l.rem]
	}
	n, err := l.r.Read(p)
	l.rem -= int64(n)
	return n, err
}

func (l *resettableLimitReader) Reset() {
	l.rem = l.max
}

type boundedControlDecoder struct {
	lim *resettableLimitReader
	dec *json.Decoder
}

func newBoundedControlDecoder(r io.Reader, maxBytes int64) *boundedControlDecoder {
	if maxBytes <= 0 {
		maxBytes = MaxControlMessageBytes
	}
	lim := &resettableLimitReader{r: r, rem: maxBytes, max: maxBytes}
	return &boundedControlDecoder{
		lim: lim,
		dec: json.NewDecoder(lim),
	}
}

func (d *boundedControlDecoder) Decode(v any) error {
	d.lim.Reset()
	return d.dec.Decode(v)
}

// NewServerSession sets up the session from an incoming server-side TLS connection using default timeouts.
func NewServerSession(myID *identity.Identity, tlsConn net.Conn) (*Session, error) {
	return NewServerSessionWithConfig(myID, tlsConn, DefaultConfig())
}

// NewServerSessionWithConfig sets up the server-side session with custom timeouts.
func NewServerSessionWithConfig(myID *identity.Identity, tlsConn net.Conn, cfg Config) (*Session, error) {
	cfg = cfg.withDefaults()
	perf.TuneTCPConn(tlsConn, cfg.PerfProfile)
	params := perf.ParamsFor(cfg.PerfProfile)

	muxConfig := mux.DefaultConfig()
	muxConfig.Version = 2
	muxConfig.MaxFrameSize = params.MuxMaxFrameSize
	muxConfig.MaxReceiveBuffer = params.MuxMaxReceiveBuffer
	muxConfig.MaxStreamBuffer = params.MuxMaxStreamBuffer
	muxConfig.KeepAliveDisabled = true

	muxSess, err := mux.Server(tlsConn, muxConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize mux server: %w", err)
	}
	return NewServerSessionWithMux(myID, tlsConn, smuxAdapter{muxSess}, cfg)
}

// NewServerSessionWithMux sets up a server-side session using an explicit StreamMux implementation
// (such as smuxAdapter or a native QUIC stream multiplexer).
func NewServerSessionWithMux(myID *identity.Identity, rawConn net.Conn, muxSess StreamMux, cfg Config) (*Session, error) {
	cfg = cfg.withDefaults()
	if muxSess == nil {
		return nil, errors.New("stream mux cannot be nil")
	}

	now := time.Now().UTC()
	remoteAddr := ""
	if rawConn != nil && rawConn.RemoteAddr() != nil {
		remoteAddr = rawConn.RemoteAddr().String()
	}

	th := healthThresholdsForConfig(cfg)
	mon := health.NewMonitor(cfg.HealthWeights, th)

	sess := &Session{
		myID:            myID,
		cfg:             cfg,
		carrier:         cfg.Carrier,
		rawConn:         rawConn,
		muxSession:      muxSess,
		isDialer:        false,
		remoteAddr:      remoteAddr,
		createdAt:       now,
		monitor:         mon,
		state:           PathStateUp,
		lastSeen:        now,
		activeHeartbeat: cfg.HeartbeatInterval,
		activeDegraded:  cfg.DegradedAfter,
		activeDead:      cfg.DeadTimeout,
		healthMetrics:   mon.Snapshot(),
		stopChan:        make(chan struct{}),
	}

	// Server accepts the control stream opened by dialer within HandshakeTimeout
	_ = muxSess.SetDeadline(time.Now().Add(cfg.HandshakeTimeout))
	ctrlStream, err := muxSess.AcceptStream()
	_ = muxSess.SetDeadline(time.Time{})
	if err != nil {
		_ = muxSess.Close()
		return nil, fmt.Errorf("failed to accept control stream: %w", err)
	}

	sess.controlStream = ctrlStream
	sess.controlEnc = json.NewEncoder(ctrlStream)
	sess.controlDec = newBoundedControlDecoder(ctrlStream, MaxControlMessageBytes)

	// Perform Hello handshake (Server reads Hello, answers HelloAck)
	_ = ctrlStream.SetDeadline(time.Now().Add(cfg.HandshakeTimeout))
	if err := sess.serverHandshake(); err != nil {
		_ = sess.CloseWithReason(fmt.Sprintf("handshake failed: %v", err))
		return nil, fmt.Errorf("session control handshake failed: %w", err)
	}
	_ = ctrlStream.SetDeadline(time.Time{})

	now = time.Now().UTC()
	sess.mu.Lock()
	sess.lastSeen = now
	sess.mu.Unlock()
	sess.monitor.RecordActivity(now)
	_ = sess.sampleAndApplyHealth(now)

	go sess.controlLoop()
	go sess.heartbeatLoop()
	return sess, nil
}

// NewClientSession sets up the session from an outgoing client-side TLS connection using default timeouts.
func NewClientSession(myID *identity.Identity, tlsConn net.Conn) (*Session, error) {
	return NewClientSessionWithConfig(myID, tlsConn, DefaultConfig())
}

// NewClientSessionWithConfig sets up the client-side session with custom timeouts.
func NewClientSessionWithConfig(myID *identity.Identity, tlsConn net.Conn, cfg Config) (*Session, error) {
	cfg = cfg.withDefaults()
	perf.TuneTCPConn(tlsConn, cfg.PerfProfile)
	params := perf.ParamsFor(cfg.PerfProfile)

	muxConfig := mux.DefaultConfig()
	muxConfig.Version = 2
	muxConfig.MaxFrameSize = params.MuxMaxFrameSize
	muxConfig.MaxReceiveBuffer = params.MuxMaxReceiveBuffer
	muxConfig.MaxStreamBuffer = params.MuxMaxStreamBuffer
	muxConfig.KeepAliveDisabled = true

	muxSess, err := mux.Client(tlsConn, muxConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize mux client: %w", err)
	}
	return NewClientSessionWithMux(myID, tlsConn, smuxAdapter{muxSess}, cfg)
}

// NewClientSessionWithMux sets up a client-side session using an explicit StreamMux implementation
// (such as smuxAdapter or a native QUIC stream multiplexer).
func NewClientSessionWithMux(myID *identity.Identity, rawConn net.Conn, muxSess StreamMux, cfg Config) (*Session, error) {
	cfg = cfg.withDefaults()
	if muxSess == nil {
		return nil, errors.New("stream mux cannot be nil")
	}

	sessIDBytes := make([]byte, 8)
	_, _ = rand.Read(sessIDBytes)
	sessionID := hex.EncodeToString(sessIDBytes)

	now := time.Now().UTC()
	remoteAddr := ""
	if rawConn != nil && rawConn.RemoteAddr() != nil {
		remoteAddr = rawConn.RemoteAddr().String()
	}

	th := healthThresholdsForConfig(cfg)
	mon := health.NewMonitor(cfg.HealthWeights, th)

	sess := &Session{
		myID:            myID,
		cfg:             cfg,
		carrier:         cfg.Carrier,
		rawConn:         rawConn,
		muxSession:      muxSess,
		isDialer:        true,
		dialerNodeID:    myID.NodeID,
		remoteAddr:      remoteAddr,
		sessionID:       sessionID,
		createdAt:       now,
		monitor:         mon,
		state:           PathStateUp,
		lastSeen:        now,
		activeHeartbeat: cfg.HeartbeatInterval,
		activeDegraded:  cfg.DegradedAfter,
		activeDead:      cfg.DeadTimeout,
		healthMetrics:   mon.Snapshot(),
		stopChan:        make(chan struct{}),
	}

	// Dialer opens the control stream
	ctrlStream, err := muxSess.OpenStream()
	if err != nil {
		_ = muxSess.Close()
		return nil, fmt.Errorf("failed to open control stream: %w", err)
	}

	sess.controlStream = ctrlStream
	sess.controlEnc = json.NewEncoder(ctrlStream)
	sess.controlDec = newBoundedControlDecoder(ctrlStream, MaxControlMessageBytes)

	// Perform Hello handshake (Client sends Hello, reads HelloAck)
	_ = ctrlStream.SetDeadline(time.Now().Add(cfg.HandshakeTimeout))
	if err := sess.clientHandshake(); err != nil {
		_ = sess.CloseWithReason(fmt.Sprintf("handshake failed: %v", err))
		return nil, fmt.Errorf("session control handshake failed: %w", err)
	}
	_ = ctrlStream.SetDeadline(time.Time{})

	now = time.Now().UTC()
	sess.mu.Lock()
	sess.lastSeen = now
	sess.mu.Unlock()
	sess.monitor.RecordActivity(now)
	_ = sess.sampleAndApplyHealth(now)

	go sess.controlLoop()
	go sess.heartbeatLoop()
	return sess, nil
}

func (s *Session) serverHandshake() error {
	var msg ControlMessage
	if err := s.controlDec.Decode(&msg); err != nil {
		return fmt.Errorf("failed to read hello: %w", err)
	}

	if msg.Type != MsgTypeHello || msg.Hello == nil {
		return errors.New("expected hello message")
	}

	hello := msg.Hello
	s.dialerNodeID = hello.NodeID
	s.remoteNodeID = hello.NodeID
	s.remoteRole = hello.Role
	s.remoteFP = hello.Fingerprint
	s.sessionID = hello.SessionID
	carrier := s.carrier
	if carrier == "" {
		carrier = "tcp-tls"
	}
	s.pathID = fmt.Sprintf("%s:%s:%s", carrier, hello.NodeID, hello.SessionID)
	s.muxSession.SetResetEnabled(hasCapability(hello.Capabilities, CapMuxReset))
	s.remoteTCPResume = hasCapability(hello.Capabilities, CapTCPResume)

	ack := ControlMessage{
		Type: MsgTypeHelloAck,
		Hello: &HelloPayload{
			Version:      ProtocolVersion,
			Carrier:      carrier,
			NodeID:       s.myID.NodeID,
			Role:         s.myID.Role,
			Fingerprint:  s.myID.Fingerprint,
			SessionID:    s.sessionID,
			Timestamp:    time.Now().UTC(),
			Capabilities: s.capabilities(),
		},
	}

	if err := s.controlEnc.Encode(ack); err != nil {
		return fmt.Errorf("failed to send hello_ack: %w", err)
	}

	return nil
}

func (s *Session) clientHandshake() error {
	carrier := s.carrier
	if carrier == "" {
		carrier = "tcp-tls"
	}
	hello := ControlMessage{
		Type: MsgTypeHello,
		Hello: &HelloPayload{
			Version:      ProtocolVersion,
			Carrier:      carrier,
			NodeID:       s.myID.NodeID,
			Role:         s.myID.Role,
			Fingerprint:  s.myID.Fingerprint,
			SessionID:    s.sessionID,
			Timestamp:    time.Now().UTC(),
			Capabilities: s.capabilities(),
		},
	}

	if err := s.controlEnc.Encode(hello); err != nil {
		return fmt.Errorf("failed to send hello: %w", err)
	}

	var ack ControlMessage
	if err := s.controlDec.Decode(&ack); err != nil {
		return fmt.Errorf("failed to read hello_ack: %w", err)
	}

	if ack.Type != MsgTypeHelloAck || ack.Hello == nil {
		return errors.New("expected hello_ack message")
	}

	s.remoteNodeID = ack.Hello.NodeID
	s.remoteRole = ack.Hello.Role
	s.remoteFP = ack.Hello.Fingerprint
	s.pathID = fmt.Sprintf("%s:%s:%s", carrier, s.myID.NodeID, s.sessionID)
	s.muxSession.SetResetEnabled(hasCapability(ack.Hello.Capabilities, CapMuxReset))
	s.remoteTCPResume = hasCapability(ack.Hello.Capabilities, CapTCPResume)

	return nil
}

func hasCapability(caps []string, target string) bool {
	for _, c := range caps {
		if c == target {
			return true
		}
	}
	return false
}

func (s *Session) allowsTCPResume() bool {
	return s.cfg.EnableTCPResume && (s.carrier == "tcp-tls" || s.carrier == "wss-tls")
}

func (s *Session) capabilities() []string {
	caps := []string{"tcp-forward", "mux-smux", "heartbeat", "health-probe-v2", CapMuxReset}
	if s.allowsTCPResume() {
		caps = append(caps, CapTCPResume)
	}
	return caps
}

// ResumePath identifies the peer and capability negotiated during session setup.
func (s *Session) ResumePath() (peerID, pathID string, capable bool) {
	return s.remoteNodeID + "|" + s.remoteFP, s.pathID,
		s.allowsTCPResume() && s.remoteTCPResume && s.remoteNodeID != "" && s.remoteFP != ""
}

func mapHealthState(st health.State) PathState {
	switch st {
	case health.StateUp:
		return PathStateUp
	case health.StateDegraded:
		return PathStateDegraded
	case health.StateOneWay:
		return PathStateOneWay
	case health.StateStalled:
		return PathStateStalled
	case health.StateDown:
		return PathStateDown
	default:
		return PathStateDegraded
	}
}

func (s *Session) currentTimers() (hb, degraded, dead time.Duration) {
	s.mu.RLock()
	hb = s.activeHeartbeat
	degraded = s.activeDegraded
	dead = s.activeDead
	s.mu.RUnlock()
	if hb <= 0 {
		hb = s.cfg.HeartbeatInterval
	}
	if degraded <= 0 {
		degraded = s.cfg.DegradedAfter
	}
	if dead <= 0 {
		dead = s.cfg.DeadTimeout
	}
	return hb, degraded, dead
}

func (s *Session) sendControlMsg(msg ControlMessage) error {
	s.controlWriteMu.Lock()
	defer s.controlWriteMu.Unlock()

	s.mu.RLock()
	closed := s.closed
	dead := s.activeDead
	s.mu.RUnlock()
	if closed || s.controlStream == nil {
		return errors.New("session closed")
	}

	writeTimeout := s.cfg.ControlWriteTimeout
	if s.cfg.AdaptiveTimers && dead > 0 {
		half := dead / 2
		if half > 10*time.Second {
			half = 10 * time.Second
		}
		if half > writeTimeout {
			writeTimeout = half
		}
	}

	_ = s.controlStream.SetWriteDeadline(time.Now().Add(writeTimeout))
	err := s.controlEnc.Encode(msg)
	_ = s.controlStream.SetWriteDeadline(time.Time{})
	return err
}

func (s *Session) sampleAndApplyHealth(now time.Time) health.Metrics {
	s.mu.RLock()
	closed := s.closed
	degAfter := s.activeDegraded
	deadTimeout := s.activeDead
	s.mu.RUnlock()
	if closed || s.monitor == nil {
		return s.HealthMetrics()
	}

	inFlight := s.inFlightWriteBytes.Load()
	if inFlight < 0 {
		inFlight = 0
	}
	pending := uint64(inFlight) + s.explicitPending.Load()
	confirmedDelta := s.dataConfirmedDelta.Swap(0) + s.explicitConfirmed.Swap(0)
	s.monitor.RecordStreamProgress(pending, confirmedDelta)

	metrics := s.monitor.Sample(s.rawConn, degAfter, deadTimeout, now)

	var (
		cb                   func(PathInfo)
		infoSnap             PathInfo
		shouldNotify         bool
		shouldCloseUnhealthy bool
		closeReason          string
	)

	s.mu.Lock()
	if !s.closed && !metrics.SampledAt.Before(s.healthMetrics.SampledAt) {
		prevState := s.state
		_, previousEvidenceFresh := s.healthEvidenceLocked().BidirectionalEvidence(metrics.SampledAt)
		s.healthMetrics = metrics
		s.state = mapHealthState(metrics.State)

		if metrics.RTT > 0 {
			s.lastRTT = metrics.RTT
		}
		if metrics.EWMARTT > 0 {
			s.ewmaRTT = metrics.EWMARTT
		}

		if s.cfg.AdaptiveTimers && metrics.EWMARTT > 0 && metrics.AdaptiveHeartbeat > 0 && metrics.AdaptiveDeadTimeout > 0 {
			s.activeHeartbeat = metrics.AdaptiveHeartbeat
			s.activeDegraded = metrics.AdaptiveDegraded
			s.activeDead = metrics.AdaptiveDeadTimeout
		}

		_, evidenceFresh := s.healthEvidenceLocked().BidirectionalEvidence(metrics.SampledAt)
		switch {
		case s.state != PathStateUp || !evidenceFresh:
			s.confirmedUpSince = time.Time{}
		case prevState != PathStateUp || s.confirmedUpSince.IsZero() || !previousEvidenceFresh:
			s.confirmedUpSince = metrics.SampledAt
		}

		isPersistentTransportFault := s.state == PathStateOneWay || (s.state == PathStateStalled && metrics.TransportStalled)
		if isPersistentTransportFault {
			if s.unhealthySince.IsZero() {
				s.unhealthySince = now
			} else if deadTimeout > 0 && now.Sub(s.unhealthySince) >= deadTimeout {
				shouldCloseUnhealthy = true
				closeReason = fmt.Sprintf("persistent %s (%s)", s.state, metrics.Reason)
			}
		} else {
			s.unhealthySince = time.Time{}
		}

		if s.state != prevState && s.cfg.OnStateChange != nil {
			shouldNotify = true
			cb = s.cfg.OnStateChange
			infoSnap = s.pathInfoLocked()
		}
	}
	s.mu.Unlock()

	if shouldNotify && cb != nil {
		cb(infoSnap)
	}
	if shouldCloseUnhealthy {
		_ = s.CloseWithReason(closeReason)
	}

	return metrics
}

func (s *Session) controlLoop() {
	var lastSeq uint64
	var closeReason string
	defer func() {
		if closeReason == "" {
			closeReason = "control loop stopped"
		}
		_ = s.CloseWithReason(closeReason)
	}()

	for {
		var msg ControlMessage
		if err := s.controlDec.Decode(&msg); err != nil {
			closeReason = fmt.Sprintf("control stream closed: %v", err)
			return
		}

		now := time.Now().UTC()
		s.mu.Lock()
		s.lastSeen = now
		s.mu.Unlock()

		switch msg.Type {
		case MsgTypePing:
			if msg.Ping != nil {
				if x := s.cfg.Exchange; x != nil && msg.Sync.Valid() && msg.Sync.Seq > lastSeq {
					lastSeq = msg.Sync.Seq
					x.Receive(msg.Sync)
				}
				if msg.Ping.Probe != nil {
					s.monitor.RecordProbeAck(*msg.Ping.Probe, 0, now)
				} else {
					s.monitor.RecordActivity(now)
				}
				_ = s.sampleAndApplyHealth(now)

				ackProbe := s.monitor.AckProbe()
				pong := ControlMessage{
					Type: MsgTypePong,
					Pong: &PongPayload{
						Seq:       msg.Ping.Seq,
						Timestamp: msg.Ping.Timestamp,
						Probe:     &ackProbe,
					},
				}
				if err := s.sendControlMsg(pong); err != nil {
					closeReason = fmt.Sprintf("failed to write pong: %v", err)
					return
				}
			}
		case MsgTypePong:
			if msg.Pong != nil {
				rtt := time.Since(msg.Pong.Timestamp)
				if rtt <= 0 {
					rtt = time.Microsecond
				}
				if msg.Pong.Probe != nil {
					s.monitor.RecordProbeAck(*msg.Pong.Probe, rtt, now)
				} else {
					s.monitor.RecordProbeAck(health.ProbeHeader{}, rtt, now)
				}
				_ = s.sampleAndApplyHealth(now)
			}
		}
	}
}

// silenceExpiredLocked controls teardown only. Recent payload reads are
// never proof of reverse reachability and must not refresh probe health.
// With an older peer, a late control frame may trail active smux streams.
// Grant at most one additional adaptive window, capped by the configured
// timeout. Static deadlines and wholly silent sessions are unchanged.
func (s *Session) silenceExpiredLocked(now time.Time) bool {
	dead := s.activeDead
	if dead <= 0 {
		dead = s.cfg.DeadTimeout
	}
	elapsed := now.Sub(s.lastSeen)
	if elapsed < dead {
		return false
	}
	if s.cfg.AdaptiveTimers && s.carrier == "tcp-tls" && elapsed < min(2*dead, s.cfg.DeadTimeout) {
		at := s.lastPayloadRead.Load()
		age := now.UnixNano() - at
		if at > 0 && age >= 0 && age < int64(dead/2) {
			return false
		}
	}
	return true
}

func (s *Session) checkLiveness() bool {
	now := time.Now().UTC()
	s.mu.RLock()
	closed := s.closed
	expired := s.silenceExpiredLocked(now)
	s.mu.RUnlock()
	if closed {
		return true
	}
	if expired {
		// Recheck while committing the close. A concurrently decoded control
		// frame may have refreshed lastSeen since the initial snapshot.
		_ = s.closeWithReason("", true)
		s.mu.RLock()
		defer s.mu.RUnlock()
		return s.closed
	}

	_ = s.sampleAndApplyHealth(now)
	s.mu.RLock()
	closedAfter := s.closed
	s.mu.RUnlock()
	return closedAfter
}

func (s *Session) heartbeatLoop() {
	curHB, _, _ := s.currentTimers()
	checkInterval := curHB / 2
	if checkInterval > 500*time.Millisecond {
		checkInterval = 500 * time.Millisecond
	}
	if checkInterval < 10*time.Millisecond {
		checkInterval = 10 * time.Millisecond
	}

	// Re-evaluate the period after each dispatch. Repeatedly resetting
	// a pending ticker on RTT changes could starve the peer of probes.
	tickerPing := time.NewTimer(curHB)
	tickerCheck := time.NewTicker(checkInterval)
	defer tickerPing.Stop()
	defer tickerCheck.Stop()

	for {
		select {
		case <-s.stopChan:
			return
		case <-tickerCheck.C:
			if s.checkLiveness() {
				return
			}
		case <-tickerPing.C:
			if s.checkLiveness() {
				return
			}
			curHB, _, _ = s.currentTimers()
			tickerPing.Reset(curHB)
			seq := atomic.AddUint64(&s.pingSeq, 1)
			now := time.Now().UTC()
			probe := s.monitor.NextProbe(now)
			ping := ControlMessage{
				Type: MsgTypePing,
				Ping: &PingPayload{
					Seq:       seq,
					Timestamp: now,
					Probe:     &probe,
				},
			}
			if s.cfg.Exchange != nil {
				ping.Sync = s.cfg.Exchange.Send()
			}
			if err := s.sendControlMsg(ping); err != nil {
				_ = s.CloseWithReason(fmt.Sprintf("heartbeat ping write failed: %v", err))
				return
			}
		}
	}
}

type trackedDataConn struct {
	net.Conn
	sess *Session
}

func (c *trackedDataConn) Write(p []byte) (int, error) {
	want := len(p)
	meter := c.sess.cfg.Traffic
	if meter != nil && want > 0 {
		p = p[:meter.take(want)]
		if len(p) == 0 {
			return 0, errLimit
		}
	}
	nLen := int64(len(p))
	c.sess.inFlightWriteBytes.Add(nLen)
	n, err := c.Conn.Write(p)
	c.sess.inFlightWriteBytes.Add(-nLen)
	if meter != nil && n < len(p) {
		meter.refund(len(p) - n)
	}
	if n < want && err == nil {
		err = errLimit
	}
	if n > 0 {
		c.sess.dataConfirmedDelta.Add(uint64(n))
	}
	return n, err
}

func (c *trackedDataConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if meter := c.sess.cfg.Traffic; meter != nil && n > 0 {
		if taken := meter.take(n); taken < n {
			n, err = taken, errLimit
		}
	}
	if n > 0 {
		if c.sess.cfg.AdaptiveTimers && c.sess.carrier == "tcp-tls" {
			c.sess.lastPayloadRead.Store(time.Now().UnixNano())
		}
		c.sess.dataConfirmedDelta.Add(uint64(n))
	}
	return n, err
}

// TraceStreamID exposes the underlying multiplexed stream ID where available.
func (c *trackedDataConn) TraceStreamID() uint32 {
	if stream, ok := c.Conn.(interface{ ID() uint32 }); ok {
		return stream.ID()
	}
	return 0
}

func (c *trackedDataConn) CloseWrite() error {
	if wc, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return wc.CloseWrite()
	}
	return c.Conn.Close()
}

func (c *trackedDataConn) ResumePath() (peerID, pathID string, capable bool) {
	return c.sess.ResumePath()
}

// ResumeTransportFailed reports a directional or terminal fault on the
// primary TCP carrier. Degraded latency alone does not trigger a handoff.
func (c *trackedDataConn) ResumeTransportFailed() bool {
	s := c.sess
	if s.carrier != "tcp-tls" {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state == PathStateOneWay || s.state == PathStateDown
}

// OpenDataStream opens a new bidirectional multiplexed data stream on the session.
func (s *Session) OpenDataStream() (net.Conn, error) {
	start := time.Now()
	st, err := s.muxSession.OpenStream()
	if s.monitor != nil {
		s.monitor.RecordStreamOpen(time.Since(start), err)
	}
	if err != nil {
		return nil, err
	}
	return &trackedDataConn{Conn: st, sess: s}, nil
}

// AcceptDataStream accepts an incoming multiplexed data stream on the session.
func (s *Session) AcceptDataStream() (net.Conn, error) {
	st, err := s.muxSession.AcceptStream()
	if err != nil {
		return nil, err
	}
	return &trackedDataConn{Conn: st, sess: s}, nil
}

// RecordDataProgress feeds explicit pending and confirmed outbound byte counters into the session health watchdog.
func (s *Session) RecordDataProgress(pendingBytes, confirmedDelta uint64) {
	s.explicitPending.Store(pendingBytes)
	if confirmedDelta > 0 {
		s.explicitConfirmed.Add(confirmedDelta)
	}
}

// SampleHealthNow polls passive kernel TCP_INFO and evaluates current session health metrics immediately.
func (s *Session) SampleHealthNow() health.Metrics {
	return s.sampleAndApplyHealth(time.Now().UTC())
}

// HealthMetrics returns the most recent health engine Metrics snapshot for this session.
func (s *Session) HealthMetrics() health.Metrics {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.healthMetrics
}

func (s *Session) healthEvidenceLocked() PathInfo {
	return PathInfo{
		AdaptiveHeartbeat:   s.activeHeartbeat,
		AdaptiveDeadAfter:   s.activeDead,
		HealthSampledAt:     s.healthMetrics.SampledAt,
		LastProbeReceivedAt: s.healthMetrics.LastProbeReceivedAt,
		LastProbeAckedAt:    s.healthMetrics.LastProbeAckedAt,
	}
}

func (s *Session) pathInfoLocked() PathInfo {
	m := s.healthMetrics
	score := m.Score
	if s.state == PathStateDown {
		score = 0
	}
	carrier := s.carrier
	if carrier == "" {
		carrier = "tcp-tls"
	}
	return PathInfo{
		PathID:              s.pathID,
		Carrier:             carrier,
		DialerNodeID:        s.dialerNodeID,
		RemoteNodeID:        s.remoteNodeID,
		RemoteAddr:          s.remoteAddr,
		State:               s.state,
		Reason:              m.Reason,
		OneWayDirection:     string(m.OneWayDir),
		LastRTT:             s.lastRTT,
		EWMARTT:             s.ewmaRTT,
		RTTVar:              m.RTTVar,
		Jitter:              m.Jitter,
		MinRTT:              m.MinRTT,
		LossRate:            m.LossRate,
		TxLossRate:          m.TxLossRate,
		RxLossRate:          m.RxLossRate,
		BurstLoss:           m.BurstLoss,
		GoodputBps:          m.GoodputBps,
		RetransRate:         m.RetransRate,
		TotalRetrans:        m.TotalRetrans,
		StreamResets:        m.StreamResets,
		Score:               score,
		AdaptiveHeartbeat:   s.activeHeartbeat,
		AdaptiveDeadAfter:   s.activeDead,
		LastSeen:            s.lastSeen,
		HealthSampledAt:     m.SampledAt,
		ConfirmedUpSince:    s.confirmedUpSince,
		LastProbeReceivedAt: m.LastProbeReceivedAt,
		LastProbeAckedAt:    m.LastProbeAckedAt,
		CreatedAt:           s.createdAt,
		CloseReason:         s.closeReason,
	}
}

// PathInfo returns the operational status and metrics of the path.
func (s *Session) PathInfo() PathInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pathInfoLocked()
}

// Done returns a channel that is closed when the session terminates.
func (s *Session) Done() <-chan struct{} {
	return s.stopChan
}

// Close gracefully terminates the session and multiplexer.
func (s *Session) Close() error {
	return s.CloseWithReason("closed by local shutdown")
}

// CloseWithReason terminates the session while recording the root reason if not already closed.
func (s *Session) CloseWithReason(reason string) error {
	return s.closeWithReason(reason, false)
}

func (s *Session) closeWithReason(reason string, silence bool) error {
	var (
		cb       func(PathInfo)
		infoSnap PathInfo
		notify   bool
	)

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	if silence {
		now := time.Now().UTC()
		if !s.silenceExpiredLocked(now) {
			s.mu.Unlock()
			return nil
		}
		reason = fmt.Sprintf("dead peer timeout (silent for %v)", now.Sub(s.lastSeen).Round(time.Millisecond))
	}
	prevState := s.state
	s.closed = true
	s.state = PathStateDown
	s.healthMetrics.State = health.StateDown
	s.confirmedUpSince = time.Time{}
	s.healthMetrics.Score = 0
	if s.closeReason == "" && reason != "" {
		s.closeReason = reason
	}
	if prevState != PathStateDown && s.cfg.OnStateChange != nil {
		notify = true
		cb = s.cfg.OnStateChange
		infoSnap = s.pathInfoLocked()
	}
	close(s.stopChan)
	s.mu.Unlock()

	if s.monitor != nil {
		s.monitor.MarkDisconnected(silence)
	}
	if notify && cb != nil {
		cb(infoSnap)
	}

	if s.controlStream != nil {
		_ = s.controlStream.Close()
	}
	if s.muxSession != nil {
		_ = s.muxSession.Close()
	}
	if s.rawConn != nil {
		return s.rawConn.Close()
	}
	return nil
}
