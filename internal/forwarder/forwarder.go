package forwarder

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"raah-daro/internal/perf"
	"raah-daro/internal/session"
)

const (
	MappingsFileName       = "mappings.json"
	MappingsBackupFileName = "mappings.json.bak"
)

// AddRuleOptions configures a TCP or UDP port forwarding mapping rule.
type AddRuleOptions struct {
	Protocol      string
	ListenAddr    string
	TargetAddr    string
	ProxyProtocol string
	QuotaBytes    int64
	RateLimitMbps float64
}

// MappingRule defines a port forwarding tunnel mapping.
type MappingRule struct {
	ID            string    `json:"id"`
	Protocol      string    `json:"protocol"` // "tcp" or "udp"
	ListenAddr    string    `json:"listen_addr"`
	TargetAddr    string    `json:"target_addr"`
	ProxyProtocol string    `json:"proxy_protocol,omitempty"`  // "", "v1" or "v2" (tcp only)
	QuotaBytes    int64     `json:"quota_bytes,omitempty"`     // 0 = unlimited
	RateLimitMbps float64   `json:"rate_limit_mbps,omitempty"` // 0 = unlimited
	Enabled       bool      `json:"enabled"`
	CreatedAt     time.Time `json:"created_at"`
}

// MapStore persists port forwarding rules inside node directory.
type MapStore struct {
	mu       sync.RWMutex
	filePath string
	rules    map[string]*MappingRule
}

// NewMapStore initializes a persistent store for port mappings.
func NewMapStore(baseDir string) (*MapStore, error) {
	if baseDir == "" {
		return nil, errors.New("base directory cannot be empty")
	}

	s := &MapStore{
		filePath: filepath.Join(baseDir, MappingsFileName),
		rules:    make(map[string]*MappingRule),
	}

	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *MapStore) load() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := os.ReadFile(s.filePath)
	if err != nil {
		if os.IsNotExist(err) {
			s.rules = make(map[string]*MappingRule)
			return nil
		}
		return fmt.Errorf("failed to read mappings file: %w", err)
	}

	var list []*MappingRule
	if err := json.Unmarshal(data, &list); err != nil {
		return fmt.Errorf("failed to parse mappings file: %w", err)
	}

	s.rules = make(map[string]*MappingRule, len(list))
	for _, r := range list {
		if normP, perr := NormalizeProtocol(r.Protocol); perr == nil {
			r.Protocol = normP
		}
		s.rules[r.ID] = r
	}
	return nil
}

func (s *MapStore) save() error {
	if err := os.MkdirAll(filepath.Dir(s.filePath), 0700); err != nil {
		return fmt.Errorf("failed to create mappings directory: %w", err)
	}

	list := make([]*MappingRule, 0, len(s.rules))
	for _, r := range s.rules {
		list = append(list, r)
	}
	sort.Slice(list, func(i, j int) bool {
		if !list[i].CreatedAt.Equal(list[j].CreatedAt) {
			return list[i].CreatedAt.Before(list[j].CreatedAt)
		}
		if list[i].Protocol != list[j].Protocol {
			return list[i].Protocol < list[j].Protocol
		}
		if list[i].ListenAddr != list[j].ListenAddr {
			return list[i].ListenAddr < list[j].ListenAddr
		}
		return list[i].ID < list[j].ID
	})

	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to serialize mappings: %w", err)
	}

	if existing, err := os.ReadFile(s.filePath); err == nil {
		bakPath := s.filePath + ".bak"
		tmpBak := bakPath + ".tmp"
		if os.WriteFile(tmpBak, existing, 0600) == nil {
			_ = os.Chmod(tmpBak, 0600)
			_ = os.Rename(tmpBak, bakPath)
		}
	}

	tmpFile := s.filePath + ".tmp"
	if err := os.WriteFile(tmpFile, data, 0600); err != nil {
		return fmt.Errorf("failed to write tmp mappings file: %w", err)
	}
	_ = os.Chmod(tmpFile, 0600)

	return os.Rename(tmpFile, s.filePath)
}

// FilePath returns the path to the persisted mappings.json file.
func (s *MapStore) FilePath() string {
	return s.filePath
}

// AddRule creates and persists a new TCP port mapping rule.
func (s *MapStore) AddRule(listenAddr, targetAddr string) (*MappingRule, error) {
	return s.AddRuleWithOptions(AddRuleOptions{
		Protocol:   ProtoTCP,
		ListenAddr: listenAddr,
		TargetAddr: targetAddr,
	})
}

func validateRuleOptions(opts AddRuleOptions) (proto string, proxyProto string, err error) {
	proto, err = NormalizeProtocol(opts.Protocol)
	if err != nil {
		return "", "", err
	}
	proxyProto, err = NormalizeProxyProtocol(opts.ProxyProtocol)
	if err != nil {
		return "", "", err
	}
	if proto == ProtoUDP && proxyProto != ProxyProtocolNone {
		return "", "", errors.New("proxy_protocol is only supported for tcp mappings")
	}

	if _, _, err := net.SplitHostPort(opts.ListenAddr); err != nil {
		return "", "", fmt.Errorf("invalid listen address %q (for IPv6 use [addr]:port): %w", opts.ListenAddr, err)
	}
	if err := ValidateBackends(opts.TargetAddr); err != nil {
		return "", "", fmt.Errorf("invalid target address %q (for IPv6 use [addr]:port): %w", opts.TargetAddr, err)
	}
	if opts.QuotaBytes < 0 {
		return "", "", errors.New("quota_bytes cannot be negative")
	}
	if opts.RateLimitMbps < 0 {
		return "", "", errors.New("rate_limit_mbps cannot be negative")
	}
	return proto, proxyProto, nil
}

// AddRuleWithOptions validates, creates, and persists a TCP or UDP mapping rule (with optional PROXY protocol v2).
func (s *MapStore) AddRuleWithOptions(opts AddRuleOptions) (*MappingRule, error) {
	added, err := s.AddRulesBatch([]AddRuleOptions{opts})
	if err != nil {
		return nil, err
	}
	return added[0], nil
}

// AddRulesBatch atomically validates and persists a batch of mapping rules in one save() call,
// ensuring mappings.json.bak preserves the exact pre-batch file contents and rolling back on error.
func (s *MapStore) AddRulesBatch(items []AddRuleOptions) ([]*MappingRule, error) {
	if len(items) == 0 {
		return nil, nil
	}

	type validatedItem struct {
		proto      string
		proxyProto string
		opts       AddRuleOptions
	}
	validated := make([]validatedItem, 0, len(items))
	seenBatch := make(map[string]string, len(items))

	for _, opts := range items {
		proto, proxyProto, err := validateRuleOptions(opts)
		if err != nil {
			return nil, err
		}
		key := proto + "|" + opts.ListenAddr
		if prevTarget, dup := seenBatch[key]; dup {
			return nil, fmt.Errorf("duplicate %s listen address %s within batch (targets: %s, %s)",
				proto, opts.ListenAddr, prevTarget, opts.TargetAddr)
		}
		seenBatch[key] = opts.TargetAddr
		validated = append(validated, validatedItem{
			proto:      proto,
			proxyProto: proxyProto,
			opts:       opts,
		})
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, item := range validated {
		for _, existing := range s.rules {
			exProto, _ := NormalizeProtocol(existing.Protocol)
			if exProto == item.proto && existing.ListenAddr == item.opts.ListenAddr {
				return nil, fmt.Errorf("%s listen address %s is already mapped to %s (id: %s)",
					item.proto, item.opts.ListenAddr, existing.TargetAddr, existing.ID)
			}
		}
	}

	now := time.Now().UTC()
	created := make([]*MappingRule, 0, len(validated))
	for _, item := range validated {
		var idBytes [4]byte
		_, _ = rand.Read(idBytes[:])
		id := hex.EncodeToString(idBytes[:])
		for _, exists := s.rules[id]; exists; _, exists = s.rules[id] {
			_, _ = rand.Read(idBytes[:])
			id = hex.EncodeToString(idBytes[:])
		}

		rule := &MappingRule{
			ID:            id,
			Protocol:      item.proto,
			ListenAddr:    item.opts.ListenAddr,
			TargetAddr:    item.opts.TargetAddr,
			ProxyProtocol: item.proxyProto,
			QuotaBytes:    item.opts.QuotaBytes,
			RateLimitMbps: item.opts.RateLimitMbps,
			Enabled:       true,
			CreatedAt:     now,
		}
		s.rules[id] = rule
		created = append(created, rule)
	}

	if err := s.save(); err != nil {
		for _, r := range created {
			delete(s.rules, r.ID)
		}
		return nil, err
	}

	return created, nil
}

// ListRules returns all configured port mapping rules.
func (s *MapStore) ListRules() []*MappingRule {
	s.mu.RLock()
	defer s.mu.RUnlock()

	list := make([]*MappingRule, 0, len(s.rules))
	for _, r := range s.rules {
		list = append(list, r)
	}
	return list
}

// RemoveRule deletes a mapping rule by ID.
func (s *MapStore) RemoveRule(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.rules[id]; !ok {
		return fmt.Errorf("mapping rule %q not found", id)
	}

	delete(s.rules, id)
	return s.save()
}

// UpdateRuleLimits modifies per-port traffic quota and Mbps rate limit and persists mappings.json.
func (s *MapStore) UpdateRuleLimits(id string, quotaBytes int64, rateMbps float64) (*MappingRule, error) {
	if quotaBytes < 0 {
		return nil, errors.New("quota_bytes cannot be negative")
	}
	if rateMbps < 0 {
		return nil, errors.New("rate_limit_mbps cannot be negative")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	r, ok := s.rules[id]
	if !ok {
		return nil, fmt.Errorf("mapping rule %q not found", id)
	}
	prevQ, prevR := r.QuotaBytes, r.RateLimitMbps
	r.QuotaBytes = quotaBytes
	r.RateLimitMbps = rateMbps
	if err := s.save(); err != nil {
		r.QuotaBytes, r.RateLimitMbps = prevQ, prevR
		return nil, err
	}
	cp := *r
	return &cp, nil
}

// StreamOpener opens multiplexed data streams across an active tunnel session or path manager.
type StreamOpener interface {
	OpenDataStream() (net.Conn, error)
}

// ForwarderStats tracks live active streams/UDP sessions and transferred bytes/datagrams.
type ForwarderStats struct {
	ActiveStreams   int64
	TotalStreams    int64
	BytesSent       int64
	BytesReceived   int64
	PacketsSent     int64
	PacketsReceived int64
	PacketsDropped  int64
	ResumedStreams  int64
	MaxResumeMS     int64
	MaxResumeGapMS  int64
	QuotaExceeded   bool
}

// IngressListener listens on a local TCP or UDP port and forwards accepted traffic through opener.
type IngressListener struct {
	rule        MappingRule
	opener      StreamOpener
	listener    net.Listener
	pktConn     net.PacketConn
	cancel      context.CancelFunc
	done        <-chan struct{}
	stats       ForwarderStats
	budget      *Budget
	limiter     *mappingLimiter
	perfProfile perf.Profile

	udpIdleTimeout time.Duration
	maxUDPSessions int
	udpMu          sync.Mutex
	udpStopped     bool
	udpSessions    map[string]*udpSession
}

// StartIngress binds a local TCP or UDP port according to rule.Protocol and forwards traffic through opener.
func StartIngress(ctx context.Context, opener StreamOpener, rule MappingRule) (*IngressListener, error) {
	return StartIngressWithOptions(ctx, opener, rule, IngressOptions{})
}

// StartIngressWithOptions starts a TCP or UDP ingress listener with explicit options.
func StartIngressWithOptions(ctx context.Context, opener StreamOpener, rule MappingRule, opts IngressOptions) (*IngressListener, error) {
	proto, err := NormalizeProtocol(rule.Protocol)
	if err != nil {
		return nil, err
	}
	rule.Protocol = proto

	prof, pErr := perf.NormalizeProfile(string(opts.PerfProfile))
	if pErr != nil {
		prof = perf.ProfileBalanced
	}
	opts.PerfProfile = prof

	if proto == ProtoUDP {
		return startUDPIngress(ctx, opener, rule, opts)
	}

	ln, err := listenTCP(ctx, rule.ListenAddr, opts.MSS)
	if err != nil {
		return nil, fmt.Errorf("failed to listen on %s: %w", rule.ListenAddr, err)
	}

	inCtx, inCancel := context.WithCancel(ctx)
	il := &IngressListener{
		rule:     rule,
		opener:   opener,
		listener: ln,
		cancel:   inCancel,
		done:     inCtx.Done(),
		budget:   opts.Budget, limiter: opts.limiter(rule),
		perfProfile: prof,
	}

	go func() {
		<-inCtx.Done()
		_ = ln.Close()
	}()

	go il.acceptLoop(inCtx)
	return il, nil
}

// Addr returns the bound local listener address.
func (il *IngressListener) Addr() net.Addr {
	if il.pktConn != nil {
		return il.pktConn.LocalAddr()
	}
	return il.listener.Addr()
}

// Rule returns the mapping rule associated with this ingress listener.
func (il *IngressListener) Rule() MappingRule {
	return il.rule
}

// Close closes the ingress listener and releases its socket and UDP sessions if any.
func (il *IngressListener) Close() error {
	if il.cancel != nil {
		il.cancel()
	}
	if il.pktConn != nil {
		il.closeAllUDPSessions()
		return il.pktConn.Close()
	}
	if il.listener != nil {
		return il.listener.Close()
	}
	return nil
}

// SetLimits updates per-mapping quota and rate limit live on a running listener.
func (il *IngressListener) SetLimits(quotaBytes int64, rateMbps float64) {
	il.rule.QuotaBytes = quotaBytes
	il.rule.RateLimitMbps = rateMbps
	if il.limiter != nil {
		il.limiter.Configure(quotaBytes, rateMbps)
	}
}

// ResetQuota clears accumulated quota usage so traffic resumes on this port mapping.
func (il *IngressListener) ResetQuota() {
	if il.limiter != nil {
		il.limiter.ResetUsage()
	}
}

// Stats returns a snapshot of transfer metrics.
func (il *IngressListener) Stats() ForwarderStats {
	exceeded := il.limiter != nil && il.limiter.QuotaExceeded()
	return ForwarderStats{
		ActiveStreams:   atomic.LoadInt64(&il.stats.ActiveStreams),
		TotalStreams:    atomic.LoadInt64(&il.stats.TotalStreams),
		BytesSent:       atomic.LoadInt64(&il.stats.BytesSent),
		BytesReceived:   atomic.LoadInt64(&il.stats.BytesReceived),
		PacketsSent:     atomic.LoadInt64(&il.stats.PacketsSent),
		PacketsReceived: atomic.LoadInt64(&il.stats.PacketsReceived),
		PacketsDropped:  atomic.LoadInt64(&il.stats.PacketsDropped),
		ResumedStreams:  atomic.LoadInt64(&il.stats.ResumedStreams),
		MaxResumeMS:     atomic.LoadInt64(&il.stats.MaxResumeMS),
		MaxResumeGapMS:  atomic.LoadInt64(&il.stats.MaxResumeGapMS),
		QuotaExceeded:   exceeded,
	}
}

func (il *IngressListener) acceptLoop(ctx context.Context) {
	for {
		clientConn, err := il.listener.Accept()
		if err != nil {
			select {
			case <-ctx.Done():
				return
			default:
				return
			}
		}

		if !il.budget.acquire() {
			_ = clientConn.Close()
			continue
		}
		release, ok := admit(ctx)
		if !ok {
			il.budget.release()
			_ = clientConn.Close()
			continue
		}
		go func() { defer release(); il.handleClient(clientConn) }()
	}
}

func (il *IngressListener) handleClient(clientConn net.Conn) {
	defer il.budget.release()
	if il.limiter != nil && il.limiter.QuotaExceeded() {
		_ = clientConn.Close()
		return
	}
	atomic.AddInt64(&il.stats.ActiveStreams, 1)
	atomic.AddInt64(&il.stats.TotalStreams, 1)
	defer atomic.AddInt64(&il.stats.ActiveStreams, -1)

	perf.TuneTCPConn(clientConn, il.perfProfile)

	trace := beginTrace(clientConn)
	if trace != nil {
		defer trace.end()
	}
	stream, err := il.opener.OpenDataStream()
	if err != nil {
		_ = clientConn.Close()
		return
	}

	localAddr := ""
	if clientConn.LocalAddr() != nil {
		localAddr = clientConn.LocalAddr().String()
	}

	// Send target header over the newly opened stream
	_ = stream.SetDeadline(time.Now().Add(10 * time.Second))
	hdr := StreamHeader{
		Version:       ForwardHeaderVersion,
		Protocol:      ProtoTCP,
		TargetAddr:    il.rule.TargetAddr,
		ClientAddr:    clientConn.RemoteAddr().String(),
		DstAddr:       localAddr,
		ProxyProtocol: il.rule.ProxyProtocol,
	}
	logical := prepareResume(il.opener, stream, &hdr, il.done)
	if trace != nil {
		trace.reason = "header_failed"
		if logical != nil {
			trace.bind(stream, "attach", "resume")
		} else {
			trace.bind(stream, "attach", "plain")
		}
	}
	if err := WriteHeader(stream, hdr); err != nil {
		_ = stream.Close()
		_ = clientConn.Close()
		return
	}

	if trace != nil {
		trace.reason = "ack_failed"
	}
	// Wait for remote peer acknowledgment
	if err := ReadAck(stream); err != nil {
		_ = stream.Close()
		_ = clientConn.Close()
		return
	}
	// Clear handshake deadline before entering relay mode
	_ = stream.SetDeadline(time.Time{})
	if trace != nil {
		trace.reason = ""
	}
	if logical != nil {
		logical.trace = trace
		logical.onResume = il.recordResume
		logical.attach(stream)
		go func() {
			select {
			case <-il.done:
				logical.stop()
			case <-logical.done:
			}
		}()
		stream = logical
	}

	relayWithLimiter(clientConn, stream, il.perfProfile, il.limiter, &il.stats.BytesSent, &il.stats.BytesReceived, trace)
}

func (il *IngressListener) recordResume(first bool, recovery, gap time.Duration) {
	if first {
		atomic.AddInt64(&il.stats.ResumedStreams, 1)
	}
	for counter, value := range map[*int64]int64{
		&il.stats.MaxResumeMS:    recovery.Milliseconds(),
		&il.stats.MaxResumeGapMS: gap.Milliseconds(),
	} {
		for old := atomic.LoadInt64(counter); value > old; old = atomic.LoadInt64(counter) {
			if atomic.CompareAndSwapInt64(counter, old, value) {
				break
			}
		}
	}
}

// ServeEgress accepts incoming forwarding streams on a session and dials their target addresses.
func ServeEgress(ctx context.Context, sess *session.Session, onError func(error)) {
	ServeEgressWithResume(ctx, sess, nil, onError)
}

// ServeEgressWithResume keeps logical forwarding connections across sessions
// that share the same daemon registry.
func ServeEgressWithResume(ctx context.Context, sess *session.Session, registry *ResumeRegistry, onError func(error)) {
	profile := sess.PerfProfile()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	pool := &backendPool{}
	go pool.poll(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		stream, err := sess.AcceptDataStream()
		if err != nil {
			if onError != nil {
				onError(err)
			}
			return
		}

		release, ok := admit(ctx)
		if !ok {
			_ = stream.Close()
			continue
		}
		go func() { defer release(); handleEgress(ctx, pool, stream, profile, registry) }()
	}
}

func handleEgressStream(stream net.Conn) {
	handleEgressStreamWithProfile(stream, perf.ProfileBalanced)
}

func handleEgressStreamWithProfile(stream net.Conn, profile perf.Profile) {
	handleEgress(context.Background(), &backendPool{}, stream, profile, nil)
}

func handleEgress(ctx context.Context, pool *backendPool, stream net.Conn, profile perf.Profile, registry *ResumeRegistry) {
	_ = stream.SetDeadline(time.Now().Add(10 * time.Second))
	hdr, err := ReadHeader(stream)
	if err != nil {
		_ = stream.Close()
		return
	}

	resume, resumeErr := handleResumeControl(stream, hdr, registry)
	if resumeErr != nil {
		_ = WriteAck(stream, resumeErr.Error())
		_ = stream.Close()
		return
	}
	if resume != nil {
		if resume.registry == nil {
			return
		}
		defer resume.registry.remove(resume.key)
	}

	proto, perr := NormalizeProtocol(hdr.Protocol)
	if perr != nil {
		_ = WriteAck(stream, perr.Error())
		_ = stream.Close()
		return
	}

	if proto == ProtoUDP {
		if strings.Contains(hdr.TargetAddr, "|") {
			if ValidateBackends(hdr.TargetAddr) != nil {
				stream.Close()
				return
			}
			hdr.TargetAddr = pool.order(hdr.TargetAddr)[0]
		}
		handleUDPEgressStream(stream, hdr)
		return
	}

	proxyProto, ppErr := NormalizeProxyProtocol(hdr.ProxyProtocol)
	if ppErr != nil {
		_ = WriteAck(stream, ppErr.Error())
		_ = stream.Close()
		return
	}

	targetConn, err := pool.dial(ctx, hdr.TargetAddr)
	if err != nil {
		_ = WriteAck(stream, err.Error())
		_ = stream.Close()
		return
	}
	perf.TuneTCPConn(targetConn, profile)

	if proxyProto != ProxyProtocolNone {
		destAddr := hdr.DstAddr
		if _, ok := parseNormalizedAddrPort(destAddr); !ok {
			if targetConn.RemoteAddr() != nil {
				destAddr = targetConn.RemoteAddr().String()
			} else {
				destAddr = hdr.TargetAddr
			}
		}
		var ppHdr []byte
		if proxyProto == ProxyProtocolV1 {
			ppHdr = EncodeProxyV1TCP(hdr.ClientAddr, destAddr)
		} else {
			ppHdr = EncodeProxyV2TCP(hdr.ClientAddr, destAddr)
		}
		_ = targetConn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		_, werr := targetConn.Write(ppHdr)
		_ = targetConn.SetWriteDeadline(time.Time{})
		if werr != nil {
			_ = WriteAck(stream, werr.Error())
			_ = targetConn.Close()
			_ = stream.Close()
			return
		}
	}

	if err := WriteAck(stream, ""); err != nil {
		_ = targetConn.Close()
		_ = stream.Close()
		return
	}
	_ = stream.SetDeadline(time.Time{})
	if resume != nil {
		logical := resume.registry.create(resume.key)
		logical.attach(stream)
		stream = logical
	}

	RelayWithProfile(stream, targetConn, profile)
}
