package core

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"raah-daro/internal/forwarder"
	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/perf"
	"raah-daro/internal/policy"
	"raah-daro/internal/router"
	"raah-daro/internal/session"
	"raah-daro/internal/stealth"
	"raah-daro/internal/transport"
	"raah-daro/internal/transport/asymmetric"
)

// ErrNoActivePath is returned when traffic is requested while no healthy tunnel path is available.
var ErrNoActivePath = errors.New("no active tunnel path available")

// PathDirection indicates whether this node initiated or accepted the path session.
type PathDirection string

const (
	DirectionInbound  PathDirection = "inbound"
	DirectionOutbound PathDirection = "outbound"
)

// ConnectorState describes the supervision state of an outbound connector.
type ConnectorState string

const (
	ConnectorConnecting ConnectorState = "CONNECTING"
	ConnectorConnected  ConnectorState = "CONNECTED"
	ConnectorBackoff    ConnectorState = "BACKOFF"
	ConnectorDisabled   ConnectorState = "DISABLED_BY_POLICY"
	ConnectorStopped    ConnectorState = "STOPPED"
)

// ManagerConfig configures the PathManager supervision, backoff, policy, registry, and session timers.
type ManagerConfig struct {
	MaxWarmPaths        int
	PoolSize            int
	PerfProfile         perf.Profile
	DialTimeout         time.Duration
	HealthyResetAfter   time.Duration
	SessionConfig       session.Config
	BackoffConfig       BackoffConfig
	PolicyStore         *policy.Store
	Policy              *policy.PolicyConfig
	Registry            *transport.Registry
	Stealth             stealth.Config
	UDPObfsHopInterval  time.Duration
	UDPObfsMasquerade   string
	UDPObfsJunk         int
	UDPFECGroup         int
	QUICBrutalMbps      uint64
	DialRaceStagger     time.Duration
	DiscoveryDNS        string
	DiscoveryURL        string
	DiscoveryDoHURL     string
	DiscoveryPubKey     ed25519.PublicKey
	DiscoveryInterval   time.Duration
	DiscoveryResolver   *net.Resolver
	DiscoveryHTTPClient *http.Client
	Asymmetric          asymmetric.Config
	Logf                func(format string, args ...any)
}

// DefaultManagerConfig returns standard production settings for PathManager.
func DefaultManagerConfig() ManagerConfig {
	return ManagerConfig{
		MaxWarmPaths:      4,
		PoolSize:          perf.DefaultPoolSize,
		PerfProfile:       perf.ProfileBalanced,
		DialTimeout:       10 * time.Second,
		HealthyResetAfter: 15 * time.Second,
		DialRaceStagger:   150 * time.Millisecond,
		DiscoveryInterval: 5 * time.Minute,
		SessionConfig:     session.DefaultConfig(),
		BackoffConfig:     DefaultBackoffConfig(),
	}
}

func (c ManagerConfig) withDefaults() ManagerConfig {
	if normProf, err := perf.NormalizeProfile(string(c.PerfProfile)); err == nil {
		c.PerfProfile = normProf
	} else {
		c.PerfProfile = perf.ProfileBalanced
	}
	c.PoolSize = perf.ClampPoolSize(c.PoolSize)
	if c.MaxWarmPaths <= 0 {
		c.MaxWarmPaths = 4
		if minForPool := c.PoolSize * 2; minForPool > c.MaxWarmPaths {
			c.MaxWarmPaths = minForPool
		}
	}
	if c.DialTimeout <= 0 {
		c.DialTimeout = 10 * time.Second
	}
	if c.HealthyResetAfter <= 0 {
		c.HealthyResetAfter = 15 * time.Second
	}
	if c.DialRaceStagger <= 0 {
		c.DialRaceStagger = 150 * time.Millisecond
	}
	if c.DiscoveryInterval <= 0 {
		c.DiscoveryInterval = 5 * time.Minute
	}
	if c.SessionConfig.HeartbeatInterval == 0 && c.SessionConfig.DeadTimeout == 0 {
		c.SessionConfig = session.DefaultConfig()
	}
	if c.SessionConfig.PerfProfile == "" {
		c.SessionConfig.PerfProfile = c.PerfProfile
	}
	if c.Logf == nil {
		c.Logf = func(string, ...any) {}
	}
	return c
}

// PathSnapshot captures an active path's operational metadata and health metrics.
type PathSnapshot struct {
	Info        session.PathInfo `json:"info"`
	Direction   PathDirection    `json:"direction"`
	TargetAddr  string           `json:"target_addr,omitempty"`
	ConnectedAt time.Time        `json:"connected_at"`
	ResumeReady bool             `json:"resume_ready,omitempty"`
}

// ConnectorStatus reports the current reconnection state of an outbound connector target.
type ConnectorStatus struct {
	TargetAddr   string         `json:"target_addr"`
	PoolSlot     int            `json:"pool_slot,omitempty"`
	State        ConnectorState `json:"state"`
	Attempts     int            `json:"attempts"`
	ActivePathID string         `json:"active_path_id,omitempty"`
	LastError    string         `json:"last_error,omitempty"`
	NextRetryAt  *time.Time     `json:"next_retry_at,omitempty"`
}

// ManagerSnapshot provides a point-in-time view of all paths and outbound connectors.
type ManagerSnapshot struct {
	NodeID       string            `json:"node_id"`
	Role         string            `json:"role"`
	MaxWarmPaths int               `json:"max_warm_paths"`
	ActivePaths  []PathSnapshot    `json:"active_paths"`
	Connectors   []ConnectorStatus `json:"connectors"`
	ObservedAt   time.Time         `json:"observed_at"`
}

type managedPath struct {
	sess        *session.Session
	direction   PathDirection
	targetAddr  string
	connectedAt time.Time
}

// PathManager supervises inbound/outbound mTLS tunnel sessions, selects the best active path,
// and coordinates automatic exponential-backoff reconnections.
type PathManager struct {
	myID      *identity.Identity
	peerStore *peer.Store
	cfg       ManagerConfig
	reg       *transport.Registry
	polStore  *policy.Store
	router    *router.Router
	carriers  map[string]transport.Carrier
	resumes   *forwarder.ResumeRegistry

	mu          sync.RWMutex
	fallbackPol policy.PolicyConfig
	fallbackCtl *FallbackController
	policyCh    chan struct{}
	paths       map[string]*managedPath
	connectors  map[string]*ConnectorStatus
	connOrder   []string
	readyCh     chan struct{}
	events      *eventTracker
	resumeReady map[string]time.Time

	observer             router.Observer
	lastObservation      router.RouteObservation
	lastObservedLivePath string
	discoveryOnce        sync.Once
	discoverySeen        bool
	discoverySeq         uint64
	discoveredTargets    []string
	raceGroups           map[string][]string
	healthOnce           sync.Once
	wg                   sync.WaitGroup
}

// NewPathManager constructs a PathManager bound to a node identity and pinned peer store.
func NewPathManager(myID *identity.Identity, peerStore *peer.Store, cfg ManagerConfig) (*PathManager, error) {
	if myID == nil {
		return nil, errors.New("identity cannot be nil")
	}
	if peerStore == nil {
		return nil, errors.New("peer store cannot be nil")
	}

	cfg = cfg.withDefaults()

	reg := cfg.Registry
	if reg == nil {
		reg = transport.NewRegistry()
	}

	var fallbackPol policy.PolicyConfig
	if cfg.PolicyStore != nil {
		if err := cfg.PolicyStore.ApplyToRegistry(reg); err != nil {
			return nil, fmt.Errorf("failed to apply policy store to transport registry: %w", err)
		}
	} else {
		if cfg.Policy != nil {
			if err := cfg.Policy.Validate(); err != nil {
				return nil, fmt.Errorf("invalid inline policy config: %w", err)
			}
			fallbackPol = cfg.Policy.WithDefaults()
		} else {
			fallbackPol = policy.DefaultPolicyConfig()
		}
		for _, spec := range fallbackPol.Transports {
			if err := reg.SetOwnerSpec(spec); err != nil {
				return nil, err
			}
		}
	}

	normStealth, err := cfg.Stealth.Normalized()
	if err != nil {
		return nil, fmt.Errorf("invalid stealth configuration: %w", err)
	}
	cfg.Stealth = normStealth

	hsTimeout := cfg.SessionConfig.HandshakeTimeout
	if hsTimeout <= 0 {
		hsTimeout = 10 * time.Second
	}
	tcpCarrier, err := transport.NewTCPTLSCarrierWithStealth(myID, peerStore, cfg.DialTimeout, normStealth)
	if err != nil {
		return nil, err
	}
	wssCarrier, err := transport.NewWSSCarrierWithOptions(myID, peerStore, cfg.DialTimeout, hsTimeout, normStealth, transport.WSSOptions{
		PerfProfile: cfg.PerfProfile,
	})
	if err != nil {
		return nil, err
	}
	h2Carrier, err := transport.NewH2CarrierWithStealth(myID, peerStore, cfg.DialTimeout, hsTimeout, normStealth)
	if err != nil {
		return nil, err
	}
	splitHTTPCarrier, err := transport.NewSplitHTTPCarrierWithStealth(myID, peerStore, cfg.DialTimeout, normStealth)
	if err != nil {
		return nil, err
	}
	quicCarrier, err := transport.NewQUICCarrierWithOptions(myID, peerStore, cfg.DialTimeout, hsTimeout, normStealth, transport.QUICOptions{
		PerfProfile: cfg.PerfProfile,
		BrutalMbps:  cfg.QUICBrutalMbps,
	})
	if err != nil {
		return nil, err
	}
	udpObfsCarrier, err := transport.NewUDPObfsCarrierWithOptions(myID, peerStore, cfg.DialTimeout, hsTimeout, normStealth, transport.UDPObfsOptions{
		PerfProfile: cfg.PerfProfile,
		ObfsKey:     cfg.Asymmetric.ObfsKey,
		PadMax:      cfg.Asymmetric.PadMax,
		HopInterval: cfg.UDPObfsHopInterval,
		Masquerade:  cfg.UDPObfsMasquerade,
		JunkCount:   cfg.UDPObfsJunk,
		FECGroup:    cfg.UDPFECGroup,
		BrutalMbps:  cfg.QUICBrutalMbps,
	})
	if err != nil {
		return nil, err
	}
	asymCfg := cfg.Asymmetric
	if asymCfg.FECGroup == 0 && cfg.UDPFECGroup > 0 {
		asymCfg.FECGroup = cfg.UDPFECGroup
	}
	asymCarrier, err := transport.NewAsymmetricQUICCarrier(myID, peerStore, cfg.DialTimeout, hsTimeout, normStealth, transport.QUICOptions{
		PerfProfile: cfg.PerfProfile,
		BrutalMbps:  cfg.QUICBrutalMbps,
	}, asymCfg)
	if err != nil {
		return nil, err
	}
	wgUDPCarrier, err := transport.NewWGUDPCarrierWithOptions(myID, peerStore, cfg.DialTimeout, hsTimeout, normStealth, transport.WGUDPOptions{
		PerfProfile: cfg.PerfProfile,
		Key:         cfg.Asymmetric.ObfsKey,
		FECGroup:    cfg.UDPFECGroup,
		BrutalMbps:  cfg.QUICBrutalMbps,
	})
	if err != nil {
		return nil, err
	}
	dnsttCarrier, err := transport.NewDNSTTCarrierWithStealth(myID, peerStore, cfg.DialTimeout, normStealth)
	if err != nil {
		return nil, err
	}
	icmpCarrier, err := transport.NewICMPCarrierWithStealth(myID, peerStore, cfg.DialTimeout, normStealth)
	if err != nil {
		return nil, err
	}

	var fbPol policy.FallbackPolicy
	if cfg.PolicyStore != nil {
		fbPol = cfg.PolicyStore.Current().Fallback
	} else {
		fbPol = fallbackPol.Fallback
	}
	fbCtrl := NewFallbackController(FallbackConfig{
		Enabled:         fbPol.Enabled,
		FailThreshold:   fbPol.FailThreshold,
		RecoveryHold:    time.Duration(fbPol.RecoveryHoldSec) * time.Second,
		BackupEndpoints: fbPol.BackupEndpoints,
	})

	return &PathManager{
		myID:      myID,
		peerStore: peerStore,
		cfg:       cfg,
		reg:       reg,
		polStore:  cfg.PolicyStore,
		router:    router.New(),
		resumes:   forwarder.NewResumeRegistry(),
		carriers: map[string]transport.Carrier{
			transport.CarrierTCPTLS:         tcpCarrier,
			transport.CarrierWSS:            wssCarrier,
			transport.CarrierH2:             h2Carrier,
			transport.CarrierSplitHTTP:      splitHTTPCarrier,
			transport.CarrierQUIC:           quicCarrier,
			transport.CarrierUDPObfs:        udpObfsCarrier,
			transport.CarrierAsymmetricQUIC: asymCarrier,
			transport.CarrierWGUDP:          wgUDPCarrier,
			transport.CarrierDNSTT:          dnsttCarrier,
			transport.CarrierICMP:           icmpCarrier,
		},
		fallbackPol: fallbackPol,
		fallbackCtl: fbCtrl,
		policyCh:    make(chan struct{}),
		paths:       make(map[string]*managedPath),
		resumeReady: make(map[string]time.Time),
		connectors:  make(map[string]*ConnectorStatus),
		raceGroups:  make(map[string][]string),
		readyCh:     make(chan struct{}),
		events:      newEventTracker(DefaultMaxEvents),
	}, nil
}

func (pm *PathManager) syncCarrierCountsLocked() {
	counts := make(map[string]int)
	for _, mp := range pm.paths {
		select {
		case <-mp.sess.Done():
			continue
		default:
		}
		c := mp.sess.PathInfo().Carrier
		if c == "" {
			c = transport.CarrierTCPTLS
		}
		counts[c]++
	}
	for name := range pm.carriers {
		pm.reg.RecordActivePaths(name, counts[name])
	}
}

// StartHealthMonitor starts fallback health sampling and advisory route observation.
// Call it with the daemon context before starting listeners and connectors.
func (pm *PathManager) StartHealthMonitor(ctx context.Context) {
	pm.healthOnce.Do(func() {
		pm.wg.Add(1)
		go func() {
			defer pm.wg.Done()
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					pm.observeFallbackHealth()
					pm.observeRoutes()
				}
			}
		}()
		if pm.cfg.SessionConfig.EnableTCPResume {
			pm.wg.Add(1)
			go func() {
				defer pm.wg.Done()
				ticker := time.NewTicker(4 * time.Second)
				defer ticker.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
						pm.probeResumeBackups(ctx)
					}
				}
			}()
		}
	})
}

func (pm *PathManager) probeResumeBackups(ctx context.Context) {
	pm.mu.RLock()
	paths := make([]*session.Session, 0, len(pm.paths))
	for _, path := range pm.paths {
		info := path.sess.PathInfo()
		_, _, capable := path.sess.ResumePath()
		if capable && info.Carrier == transport.CarrierWSS && info.State == session.PathStateUp {
			paths = append(paths, path.sess)
		}
	}
	pm.mu.RUnlock()
	for _, sess := range paths {
		if ctx.Err() != nil {
			return
		}
		stream, err := sess.OpenDataStream()
		if err == nil {
			err = forwarder.CheckResumePath(stream)
		}
		_, id, _ := sess.ResumePath()
		pm.mu.Lock()
		if path := pm.paths[id]; path != nil && path.sess == sess && err == nil {
			pm.resumeReady[id] = time.Now().Add(12 * time.Second)
		} else if path == nil || path.sess == sess {
			delete(pm.resumeReady, id)
		}
		pm.mu.Unlock()
	}
}

func (pm *PathManager) observeFallbackHealth() {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	pol := pm.policyConfigLocked()
	primaryHealthy := false
	for _, path := range pm.paths {
		select {
		case <-path.sess.Done():
			continue
		default:
		}
		info := path.sess.PathInfo()
		if (info.State != session.PathStateUp && info.State != session.PathStateDegraded) ||
			pol.IsDrained(info.PathID) {
			continue
		}
		entry, ok := pm.reg.Get(info.Carrier)
		if ok && entry.Spec.Role == transport.RolePrimary && entry.Spec.Enabled && entry.Spec.EligibleFor.RealTraffic {
			primaryHealthy = true
			break
		}
	}

	pm.fallbackCtl.configure(FallbackConfig{
		Enabled:         pol.Fallback.Enabled,
		FailThreshold:   pol.Fallback.FailThreshold,
		RecoveryHold:    time.Duration(pol.Fallback.RecoveryHoldSec) * time.Second,
		BackupEndpoints: pol.Fallback.BackupEndpoints,
	})
	pm.fallbackCtl.ObservePrimary(primaryHealthy)
}

// FallbackSnapshot returns the latest background decision and its configured endpoints.
func (pm *PathManager) FallbackSnapshot() (FallbackState, []string) {
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	return pm.fallbackCtl.State(), pm.fallbackCtl.BackupEndpoints()
}

func (pm *PathManager) notifyPolicyChangedLocked() {
	close(pm.policyCh)
	pm.policyCh = make(chan struct{})
}

func (pm *PathManager) currentPolicyCh() chan struct{} {
	pm.mu.RLock()
	ch := pm.policyCh
	pm.mu.RUnlock()
	return ch
}

// RegisterSession adds a live authenticated session to the active path pool if within MaxWarmPaths.
func (pm *PathManager) RegisterSession(sess *session.Session, dir PathDirection, targetAddr string) error {
	if sess == nil {
		return errors.New("session cannot be nil")
	}
	info := sess.PathInfo()

	pm.mu.Lock()

	// Prune any sessions whose stopChan has already closed
	for id, mp := range pm.paths {
		select {
		case <-mp.sess.Done():
			delete(pm.paths, id)
		default:
		}
	}

	if len(pm.paths) >= pm.cfg.MaxWarmPaths {
		pm.syncCarrierCountsLocked()
		pm.mu.Unlock()
		return fmt.Errorf("max warm paths limit reached (%d)", pm.cfg.MaxWarmPaths)
	}

	pm.paths[info.PathID] = &managedPath{
		sess:        sess,
		direction:   dir,
		targetAddr:  targetAddr,
		connectedAt: time.Now().UTC(),
	}
	activeCount := len(pm.paths)
	pm.syncCarrierCountsLocked()

	// Notify any goroutines waiting for an active path
	close(pm.readyCh)
	pm.readyCh = make(chan struct{})
	pm.mu.Unlock()

	if pm.events != nil {
		lastSeen := info.LastSeen
		if lastSeen.IsZero() {
			lastSeen = time.Now().UTC()
		}
		pm.events.NotePeerContact(lastSeen, activeCount, fmt.Sprintf("tunnel connectivity restored via %s (%s)", info.PathID, info.Carrier))
		pm.events.Record(PathEvent{
			Timestamp:    time.Now().UTC(),
			Type:         EventPathUP,
			Severity:     SeverityInfo,
			PathID:       info.PathID,
			Carrier:      info.Carrier,
			RemoteNodeID: info.RemoteNodeID,
			State:        string(info.State),
			Message:      fmt.Sprintf("%s path established (%s)", dir, info.Carrier),
		})
	}
	return nil
}

// UnregisterSession removes a closed or replaced path from the active pool.
func (pm *PathManager) UnregisterSession(pathID string) {
	pm.mu.Lock()
	mp, existed := pm.paths[pathID]
	delete(pm.paths, pathID)
	remaining := len(pm.paths)
	pm.syncCarrierCountsLocked()
	pm.mu.Unlock()

	if existed && mp != nil && pm.events != nil {
		info := mp.sess.PathInfo()
		reason := info.CloseReason
		if reason == "" {
			reason = "session closed"
		}
		sev := SeverityWarn
		if remaining == 0 {
			sev = SeverityCritical
		}
		pm.events.Record(PathEvent{
			Timestamp:    time.Now().UTC(),
			Type:         EventPathDown,
			Severity:     sev,
			PathID:       info.PathID,
			Carrier:      info.Carrier,
			RemoteNodeID: info.RemoteNodeID,
			State:        string(session.PathStateDown),
			Reason:       reason,
			Message:      fmt.Sprintf("path disconnected: %s", reason),
		})
		pm.events.NotePathRemoved(info.LastSeen, remaining, info.PathID, info.Carrier, info.RemoteNodeID, reason)
	}
}

func (pm *PathManager) policyConfigLocked() policy.PolicyConfig {
	if pm.polStore != nil {
		return pm.polStore.Current()
	}
	return pm.fallbackPol.Clone()
}

// PolicyConfig returns a copy of the active owner policy configuration.
func (pm *PathManager) PolicyConfig() policy.PolicyConfig {
	if pm.polStore != nil {
		return pm.polStore.Current()
	}
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	return pm.fallbackPol.Clone()
}

// PolicyFilePath returns the configured policy.yaml path, or "" if using inline/default policy.
func (pm *PathManager) PolicyFilePath() string {
	if pm.polStore != nil {
		return pm.polStore.FilePath()
	}
	return ""
}

// PolicyFileExists reports whether a persisted policy.yaml file backs this manager.
func (pm *PathManager) PolicyFileExists() bool {
	if pm.polStore != nil {
		return pm.polStore.FileExists()
	}
	return false
}

// EnsureCarrierFromFlag enables a secondary carrier in memory when explicitly requested via CLI flags,
// unless an existing policy.yaml explicitly defined its configuration.
func (pm *PathManager) EnsureCarrierFromFlag(carrier string) {
	if pm.polStore != nil {
		pm.polStore.EnsureRuntimeCarrierEligible(carrier, pm.reg)
	} else {
		pm.mu.Lock()
		spec, ok := pm.fallbackPol.Transports[carrier]
		if !ok {
			if defSpec, known := policy.DefaultPolicyConfig().Transports[carrier]; known {
				spec = defSpec
			} else {
				spec = transport.TransportSpec{
					Name:     carrier,
					Role:     transport.RoleBackup,
					Priority: 20,
				}
			}
		}
		if pm.fallbackPol.Source == "default" || pm.fallbackPol.Source == "" {
			spec.Enabled = true
			spec.EligibleFor.HealthCheck = true
			spec.EligibleFor.RealTraffic = true
			pm.fallbackPol.Transports[carrier] = spec
			_ = pm.reg.SetOwnerSpec(spec)
		}
		pm.mu.Unlock()
	}

	pm.mu.Lock()
	pm.notifyPolicyChangedLocked()
	pm.mu.Unlock()
}

// SetMode changes the owner routing mode and persists it if a policy.Store is configured.
func (pm *PathManager) SetMode(mode policy.Mode, source string) (policy.PolicyConfig, error) {
	var updated policy.PolicyConfig
	if pm.polStore != nil {
		cfg, err := pm.polStore.SetMode(mode, pm.reg, source)
		if err != nil {
			return policy.PolicyConfig{}, err
		}
		updated = cfg
	} else {
		pm.mu.Lock()
		next := pm.fallbackPol.Clone()
		next.Mode = mode
		next = next.WithDefaults()
		if err := next.Validate(); err != nil {
			pm.mu.Unlock()
			return policy.PolicyConfig{}, err
		}
		pm.fallbackPol = next
		updated = next.Clone()
		pm.mu.Unlock()
	}

	pm.mu.Lock()
	pm.notifyPolicyChangedLocked()
	pm.mu.Unlock()
	return updated, nil
}

// SetPin pins or unpins routing explicitly on behalf of the owner.
func (pm *PathManager) SetPin(pathID, carrier string, strict bool, unpin bool, source string) (policy.PolicyConfig, error) {
	var updated policy.PolicyConfig
	if pm.polStore != nil {
		cfg, err := pm.polStore.SetPin(pathID, carrier, strict, unpin, pm.reg, source)
		if err != nil {
			return policy.PolicyConfig{}, err
		}
		updated = cfg
	} else {
		pm.mu.Lock()
		next := pm.fallbackPol.Clone()
		if unpin {
			next.PinnedPathID = ""
			next.PinnedCarrier = ""
			next.PinnedStrict = false
			if next.Mode == policy.ModePinned {
				next.Mode = policy.ModeQuality
			}
		} else {
			if pathID == "" && carrier == "" {
				pm.mu.Unlock()
				return policy.PolicyConfig{}, errors.New("pin requires path_id or carrier")
			}
			next.Mode = policy.ModePinned
			next.PinnedPathID = pathID
			next.PinnedCarrier = carrier
			next.PinnedStrict = strict
		}
		next = next.WithDefaults()
		if err := next.Validate(); err != nil {
			pm.mu.Unlock()
			return policy.PolicyConfig{}, err
		}
		pm.fallbackPol = next
		updated = next.Clone()
		pm.mu.Unlock()
	}

	pm.mu.Lock()
	pm.notifyPolicyChangedLocked()
	pm.mu.Unlock()
	return updated, nil
}

// SetDrain marks or unmarks a path ID as drained (existing flows continue, new flows avoid it).
func (pm *PathManager) SetDrain(pathID string, drain bool, source string) (policy.PolicyConfig, error) {
	var updated policy.PolicyConfig
	if pm.polStore != nil {
		cfg, err := pm.polStore.SetDrain(pathID, drain, source)
		if err != nil {
			return policy.PolicyConfig{}, err
		}
		updated = cfg
	} else {
		if pathID == "" {
			return policy.PolicyConfig{}, errors.New("path_id cannot be empty")
		}
		pm.mu.Lock()
		next := pm.fallbackPol.Clone()
		filtered := make([]string, 0, len(next.DrainedPaths))
		for _, p := range next.DrainedPaths {
			if p != pathID {
				filtered = append(filtered, p)
			}
		}
		if drain {
			filtered = append(filtered, pathID)
		}
		next.DrainedPaths = filtered
		next = next.WithDefaults()
		pm.fallbackPol = next
		updated = next.Clone()
		pm.mu.Unlock()
	}

	pm.mu.Lock()
	pm.notifyPolicyChangedLocked()
	pm.mu.Unlock()
	return updated, nil
}

// SetTransport updates a carrier's owner Enabled / EligibleScopes / Role fields.
func (pm *PathManager) SetTransport(name string, enabled *bool, eligible *transport.EligibleScopes, role *string, source string) (policy.PolicyConfig, error) {
	var updated policy.PolicyConfig
	if pm.polStore != nil {
		cfg, err := pm.polStore.SetTransport(name, enabled, eligible, role, pm.reg, source)
		if err != nil {
			return policy.PolicyConfig{}, err
		}
		updated = cfg
	} else {
		pm.mu.Lock()
		normName := strings.ToLower(strings.TrimSpace(name))
		next := pm.fallbackPol.Clone()
		if next.Transports == nil {
			next.Transports = make(map[string]transport.TransportSpec)
		}
		spec, ok := next.Transports[normName]
		if !ok {
			defSpec, known := policy.DefaultPolicyConfig().Transports[normName]
			if !known {
				pm.mu.Unlock()
				return policy.PolicyConfig{}, fmt.Errorf("unknown transport %q", name)
			}
			spec = defSpec
		}
		name = normName
		spec.ApplyTraffic(enabled, eligible)
		if role != nil && *role != "" {
			spec.Role = *role
		}
		next.Transports[name] = spec
		next = next.WithDefaults()
		if err := next.Validate(); err != nil {
			pm.mu.Unlock()
			return policy.PolicyConfig{}, err
		}
		pm.fallbackPol = next
		_ = pm.reg.SetOwnerSpec(next.Transports[name])
		updated = next.Clone()
		pm.mu.Unlock()
	}

	pm.mu.Lock()
	pm.notifyPolicyChangedLocked()
	pm.mu.Unlock()
	return updated, nil
}

// RouterSnapshot returns the Router's live hysteresis and recovery snapshot.
func (pm *PathManager) RouterSnapshot() router.StateSnapshot {
	return pm.router.Snapshot()
}

// TransportEntries returns a sorted copy of all registered transports with availability & owner eligibility.
func (pm *PathManager) TransportEntries() []transport.RegistryEntry {
	return pm.reg.List()
}

type pathCandidate struct {
	sess *session.Session
	info session.PathInfo
	rank int
}

func pathScoreLess(a, b pathCandidate) bool {
	if a.rank != b.rank {
		return a.rank < b.rank
	}

	// Higher composite health Score strictly wins within the same tier
	// (clean low-loss high-goodput paths outrank lower-RTT lossy paths).
	if a.info.Score != b.info.Score {
		return a.info.Score > b.info.Score
	}

	// Prefer paths with measured RTT over unmeasured 0 RTT once alive, otherwise smaller EWMA RTT wins.
	if a.info.EWMARTT > 0 && b.info.EWMARTT > 0 {
		if a.info.EWMARTT != b.info.EWMARTT {
			return a.info.EWMARTT < b.info.EWMARTT
		}
	} else if (a.info.EWMARTT > 0) != (b.info.EWMARTT > 0) {
		return a.info.EWMARTT > 0
	}

	if !a.info.LastSeen.Equal(b.info.LastSeen) {
		return a.info.LastSeen.After(b.info.LastSeen)
	}
	return a.info.PathID < b.info.PathID
}

func (pm *PathManager) snapshotCandidatesLocked() ([]router.Candidate, map[string]*session.Session) {
	cands := make([]router.Candidate, 0, len(pm.paths))
	byID := make(map[string]*session.Session, len(pm.paths))
	for _, mp := range pm.paths {
		select {
		case <-mp.sess.Done():
			continue
		default:
		}
		info := mp.sess.PathInfo()
		cands = append(cands, router.Candidate{
			Info:        info,
			TargetAddr:  mp.targetAddr,
			ConnectedAt: mp.connectedAt,
		})
		byID[info.PathID] = mp.sess
	}
	return cands, byID
}

func (pm *PathManager) selectDecision() (router.Decision, map[string]*session.Session, error) {
	pm.mu.RLock()
	cands, byID := pm.snapshotCandidatesLocked()
	pol := pm.policyConfigLocked()
	pm.mu.RUnlock()

	dec, err := pm.router.Select(cands, pol, pm.reg, time.Now().UTC())
	if err != nil {
		if errors.Is(err, router.ErrNoEligiblePath) {
			return router.Decision{}, nil, ErrNoActivePath
		}
		return router.Decision{}, nil, err
	}
	if pm.events != nil && dec.SelectedPathID != "" {
		carrier := ""
		if s := byID[dec.SelectedPathID]; s != nil {
			carrier = s.PathInfo().Carrier
		}
		pm.events.NoteRouteDecision(dec.SelectedPathID, carrier, dec.Reason)
	}
	return dec, byID, nil
}

// PreviewBestPath reports the next routing choice without committing a decision.
func (pm *PathManager) PreviewBestPath() (session.PathInfo, error) {
	pm.mu.RLock()
	candidates, sessions := pm.snapshotCandidatesLocked()
	pol := pm.policyConfigLocked()
	pm.mu.RUnlock()

	decision, err := pm.router.Preview(candidates, pol, pm.reg, time.Now().UTC())
	if err != nil {
		return session.PathInfo{}, err
	}
	if selected := sessions[decision.SelectedPathID]; selected != nil {
		return selected.PathInfo(), nil
	}
	return session.PathInfo{}, ErrNoActivePath
}

// SelectBestPath returns the active session chosen by the Phase 3 Router and its current metrics.
func (pm *PathManager) SelectBestPath() (*session.Session, session.PathInfo, error) {
	dec, byID, err := pm.selectDecision()
	if err != nil {
		return nil, session.PathInfo{}, err
	}
	sess := byID[dec.SelectedPathID]
	if sess == nil {
		return nil, session.PathInfo{}, ErrNoActivePath
	}
	return sess, sess.PathInfo(), nil
}

// OpenDataStream satisfies forwarder.StreamOpener by selecting the best active path per flow via Router.
// If the top candidate fails during stream open, it tries the next surviving owner-eligible path.
func (pm *PathManager) OpenDataStream() (net.Conn, error) {
	dec, byID, err := pm.selectDecision()
	if err != nil {
		return nil, err
	}

	var lastErr error
	for _, id := range dec.OrderedIDs {
		sess, ok := byID[id]
		if !ok || sess == nil {
			continue
		}
		conn, err := sess.OpenDataStream()
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}

	if lastErr != nil {
		return nil, lastErr
	}
	return nil, ErrNoActivePath
}

// OpenResumeStream follows the router's eligible path order for the same
// peer, with the failed attachment as a last resort.
func (pm *PathManager) OpenResumeStream(peerID, excludedPath string) (net.Conn, error) {
	decision, paths, err := pm.selectDecision()
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(decision.OrderedIDs))
	fallback := false
	for _, id := range decision.OrderedIDs {
		if id == excludedPath {
			fallback = true
		} else {
			ids = append(ids, id)
		}
	}
	if fallback {
		ids = append(ids, excludedPath)
	}
	for _, id := range ids {
		sess := paths[id]
		if sess == nil {
			continue
		}
		peer, _, capable := sess.ResumePath()
		if capable && peer == peerID {
			if stream, err := sess.OpenDataStream(); err == nil {
				return stream, nil
			}
		}
	}
	return nil, ErrNoActivePath
}

// OpenReadyResumeBackup returns a policy-eligible authenticated WSS stream
// that has recently completed the forwarding-layer probe. Preview keeps this
// per-stream handoff separate from the router's decision for new flows.
func (pm *PathManager) OpenReadyResumeBackup(peerID, excludedPath string) (net.Conn, error) {
	now := time.Now().UTC()
	pm.mu.RLock()
	pol := pm.policyConfigLocked()
	if pol.Mode != policy.ModeHybrid {
		pm.mu.RUnlock()
		return nil, ErrNoActivePath
	}
	candidates, sessions := pm.snapshotCandidatesLocked()
	ready := make(map[string]bool, len(pm.resumeReady))
	for id, expires := range pm.resumeReady {
		ready[id] = now.Before(expires)
	}
	pm.mu.RUnlock()

	decision, err := pm.router.Preview(candidates, pol, pm.reg, now)
	if err != nil {
		return nil, err
	}
	for _, id := range decision.OrderedIDs {
		sess := sessions[id]
		if sess == nil || id == excludedPath || !ready[id] {
			continue
		}
		peer, _, capable := sess.ResumePath()
		info := sess.PathInfo()
		_, fresh := info.BidirectionalEvidence(time.Now().UTC())
		if capable && peer == peerID && fresh &&
			info.Carrier == transport.CarrierWSS && info.State == session.PathStateUp {
			if stream, err := sess.OpenDataStream(); err == nil {
				return stream, nil
			}
		}
	}
	return nil, ErrNoActivePath
}

// WaitForPath blocks until at least one owner-eligible usable path is registered or ctx expires.
func (pm *PathManager) WaitForPath(ctx context.Context) error {
	for {
		pm.mu.RLock()
		ch := pm.readyCh
		polCh := pm.policyCh
		pol := pm.policyConfigLocked()
		hasPath := false
		for _, mp := range pm.paths {
			select {
			case <-mp.sess.Done():
			default:
				info := mp.sess.PathInfo()
				if (info.State == session.PathStateUp || info.State == session.PathStateDegraded) &&
					!pol.IsDrained(info.PathID) &&
					pm.reg.IsEligibleForTraffic(info.Carrier) {
					hasPath = true
				}
			}
			if hasPath {
				break
			}
		}
		pm.mu.RUnlock()

		if hasPath {
			return nil
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
		case <-polCh:
		}
	}
}

// StartListener binds a carrier listener on bindAddr (tcp-tls by default, wss://..., or quic://...)
// and supervises accepted inbound sessions until ctx cancels.
func (pm *PathManager) StartListener(ctx context.Context, bindAddr string) (net.Listener, error) {
	ep, err := transport.ParseEndpoint(bindAddr)
	if err != nil {
		return nil, fmt.Errorf("invalid listener address %q: %w", bindAddr, err)
	}
	carrier, ok := pm.carriers[ep.Carrier]
	if !ok {
		return nil, fmt.Errorf("unsupported transport carrier %q", ep.Carrier)
	}

	ln, err := carrier.Listen(ep.TargetAddr())
	if err != nil {
		return nil, fmt.Errorf("failed to listen (%s) on %s: %w", ep.Carrier, bindAddr, err)
	}

	listenerDone := make(chan struct{})
	pm.wg.Add(2)
	go func() {
		defer pm.wg.Done()
		select {
		case <-ctx.Done():
			_ = ln.Close()
		case <-listenerDone:
		}
	}()

	go func() {
		defer pm.wg.Done()
		defer close(listenerDone)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}

			pm.wg.Add(1)
			go pm.handleInbound(ctx, conn, ep.Carrier)
		}
	}()

	return ln, nil
}

func (pm *PathManager) sessionConfigWithHealthLog(carrierName string) session.Config {
	cfg := pm.cfg.SessionConfig
	cfg.Carrier = carrierName
	prevCB := cfg.OnStateChange
	logf := pm.cfg.Logf
	cfg.OnStateChange = func(info session.PathInfo) {
		if info.State != session.PathStateDown || info.CloseReason == "" {
			extra := ""
			if info.OneWayDirection != "" {
				extra += fmt.Sprintf(" dir=%s", info.OneWayDirection)
			}
			if info.Reason != "" {
				extra += fmt.Sprintf(" reason=%q", info.Reason)
			}
			logf("[Path Health] %s -> %s | score=%.1f loss=%.1f%% ewma=%v%s",
				info.PathID, info.State, info.Score, info.LossRate*100, info.EWMARTT.Round(time.Millisecond), extra)

			if pm.events != nil {
				sev := SeverityWarn
				switch info.State {
				case session.PathStateUp:
					sev = SeverityInfo
				case session.PathStateOneWay, session.PathStateStalled, session.PathStateDown:
					sev = SeverityCritical
				}
				pm.events.Record(PathEvent{
					Timestamp:    time.Now().UTC(),
					Type:         EventPathHealth,
					Severity:     sev,
					PathID:       info.PathID,
					Carrier:      info.Carrier,
					RemoteNodeID: info.RemoteNodeID,
					State:        string(info.State),
					Reason:       strings.TrimSpace(info.Reason + " " + info.OneWayDirection),
					Message:      fmt.Sprintf("path %s transitioned to %s (score=%.1f loss=%.1f%%)", info.PathID, info.State, info.Score, info.LossRate*100),
				})
			}
		}
		if prevCB != nil {
			prevCB(info)
		}
	}
	return cfg
}

func (pm *PathManager) handleInbound(ctx context.Context, rawConn net.Conn, carrierName string) {
	defer pm.wg.Done()
	defer func() { _ = rawConn.Close() }()

	// Bound unauthenticated TLS / WSS Upgrade handshakes cleanly using HandshakeTimeout
	type handshaker interface {
		HandshakeContext(context.Context) error
	}
	if hs, ok := rawConn.(handshaker); ok {
		hsTimeout := pm.cfg.SessionConfig.HandshakeTimeout
		if hsTimeout <= 0 {
			hsTimeout = 10 * time.Second
		}
		hsCtx, hsCancel := context.WithTimeout(ctx, hsTimeout)
		err := hs.HandshakeContext(hsCtx)
		hsCancel()
		if err != nil {
			if ctx.Err() == nil {
				pm.cfg.Logf("[Inbound Rejected] (%s) %s handshake failed: %v", carrierName, rawConn.RemoteAddr(), err)
			}
			return
		}
	}

	var (
		sess *session.Session
		err  error
	)
	sessCfg := pm.sessionConfigWithHealthLog(carrierName)
	if mx, ok := rawConn.(session.StreamMux); ok {
		sess, err = session.NewServerSessionWithMux(pm.myID, rawConn, mx, sessCfg)
	} else {
		sess, err = session.NewServerSessionWithConfig(pm.myID, rawConn, sessCfg)
	}
	if err != nil {
		if ctx.Err() == nil {
			pm.cfg.Logf("[Inbound Rejected] (%s) %s session handshake failed: %v", carrierName, rawConn.RemoteAddr(), err)
		}
		return
	}
	pm.reg.RecordDialSuccess(carrierName, time.Now().UTC())
	defer func() { _ = sess.Close() }()

	info := sess.PathInfo()
	if err := pm.RegisterSession(sess, DirectionInbound, ""); err != nil {
		pm.cfg.Logf("[Inbound Rejected] %s: %v", info.PathID, err)
		return
	}
	defer func() {
		pm.UnregisterSession(info.PathID)
		pm.router.NotifyDisconnected(info.Carrier, info.RemoteNodeID, "", info.PathID, time.Now().UTC())
	}()

	pm.cfg.Logf("[Path UP] Inbound %s (carrier=%s) | Remote: %s (%s)", info.PathID, carrierName, info.RemoteNodeID, info.RemoteAddr)

	sessCtx, sessCancel := context.WithCancel(ctx)
	defer sessCancel()

	go forwarder.ServeEgressWithResume(sessCtx, sess, pm.resumes, nil)

	select {
	case <-sess.Done():
		finalInfo := sess.PathInfo()
		forwarder.TracePathDown(info.PathID)
		pm.cfg.Logf("[Path DOWN] Inbound %s | Reason: %s", info.PathID, finalInfo.CloseReason)
	case <-ctx.Done():
		_ = sess.CloseWithReason("daemon shutting down")
	}
}

// StartConnector launches supervised outbound dial loop(s) for targetAddr with exponential backoff.
// When ManagerConfig.PoolSize > 1, multiple parallel sessions are maintained toward targetAddr.
func (pm *PathManager) StartConnector(ctx context.Context, targetAddr string) error {
	if targetAddr == "" {
		return errors.New("connector target address cannot be empty")
	}
	candidates := splitRaceCandidates(targetAddr)
	for _, cand := range candidates {
		if _, err := transport.ParseEndpoint(cand); err != nil {
			return fmt.Errorf("invalid connector target %q: %w", cand, err)
		}
	}

	poolSize := perf.ClampPoolSize(pm.cfg.PoolSize)
	keys := make([]string, poolSize)

	pm.mu.Lock()
	if _, exists := pm.connectors[targetAddr]; exists {
		pm.mu.Unlock()
		return fmt.Errorf("connector already registered for %s", targetAddr)
	}
	for slot := 0; slot < poolSize; slot++ {
		connKey := targetAddr
		slotNum := 0
		if poolSize > 1 {
			slotNum = slot + 1
			if slot > 0 {
				connKey = fmt.Sprintf("%s#%d", targetAddr, slotNum)
			}
		}
		keys[slot] = connKey
		pm.connectors[connKey] = &ConnectorStatus{
			TargetAddr: targetAddr,
			PoolSlot:   slotNum,
			State:      ConnectorConnecting,
		}
		if len(candidates) > 1 {
			pm.raceGroups[connKey] = append([]string(nil), candidates...)
		}
		pm.connOrder = append(pm.connOrder, connKey)
	}
	pm.mu.Unlock()

	for slot, connKey := range keys {
		pm.wg.Add(1)
		go pm.runConnector(ctx, connKey, targetAddr, slot)
	}
	return nil
}

func (pm *PathManager) updateConnector(connKey string, fn func(st *ConnectorStatus)) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	if st, ok := pm.connectors[connKey]; ok {
		fn(st)
	}
}

func (pm *PathManager) runConnector(ctx context.Context, connKey, targetAddr string, slot int) {
	defer pm.wg.Done()
	defer func() {
		pm.updateConnector(connKey, func(st *ConnectorStatus) {
			st.State = ConnectorStopped
			st.ActivePathID = ""
			st.NextRetryAt = nil
		})
	}()

	if slot > 0 {
		stagger := time.NewTimer(time.Duration(slot) * 25 * time.Millisecond)
		select {
		case <-stagger.C:
		case <-ctx.Done():
			stagger.Stop()
			return
		}
	}

	backoff := NewBackoff(pm.cfg.BackoffConfig)

	for {
		if ctx.Err() != nil {
			return
		}

		polCh := pm.currentPolicyCh()
		candidates := pm.connectorCandidates(connKey, targetAddr)
		eligible := pm.filterEligibleTargets(candidates)
		if len(eligible) == 0 {
			pm.updateConnector(connKey, func(st *ConnectorStatus) {
				st.State = ConnectorDisabled
				st.ActivePathID = ""
				st.NextRetryAt = nil
			})
			waitT := time.NewTimer(1 * time.Second)
			select {
			case <-polCh:
				waitT.Stop()
				continue
			case <-waitT.C:
				continue
			case <-ctx.Done():
				waitT.Stop()
				return
			}
		}

		pm.updateConnector(connKey, func(st *ConnectorStatus) {
			st.State = ConnectorConnecting
			st.NextRetryAt = nil
		})

		sess, dialedTarget, err := pm.DialRaceEndpoints(ctx, candidates)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			delay := backoff.Next()
			nextAt := time.Now().UTC().Add(delay)
			attempts := backoff.Attempt()
			pm.updateConnector(connKey, func(st *ConnectorStatus) {
				st.State = ConnectorBackoff
				st.Attempts = attempts
				st.ActivePathID = ""
				st.LastError = err.Error()
				st.NextRetryAt = &nextAt
			})
			pm.cfg.Logf("[Reconnect Backoff] Target %s failed (%v); retrying in %v (attempt #%d)",
				connKey, err, delay.Round(time.Millisecond), attempts)

			polCh := pm.currentPolicyCh()
			timer := time.NewTimer(delay)
			select {
			case <-timer.C:
				continue
			case <-polCh:
				timer.Stop()
				continue
			case <-ctx.Done():
				timer.Stop()
				return
			}
		}

		ep, _ := transport.ParseEndpoint(dialedTarget)
		info := sess.PathInfo()
		if err := pm.RegisterSession(sess, DirectionOutbound, dialedTarget); err != nil {
			_ = sess.Close()
			if ctx.Err() != nil {
				return
			}
			delay := backoff.Next()
			nextAt := time.Now().UTC().Add(delay)
			attempts := backoff.Attempt()
			pm.updateConnector(connKey, func(st *ConnectorStatus) {
				st.State = ConnectorBackoff
				st.Attempts = attempts
				st.LastError = err.Error()
				st.NextRetryAt = &nextAt
			})
			pm.cfg.Logf("[Path Rejected] %s (%v); retrying in %v", connKey, err, delay.Round(time.Millisecond))

			timer := time.NewTimer(delay)
			select {
			case <-timer.C:
				continue
			case <-ctx.Done():
				timer.Stop()
				return
			}
		}

		pm.updateConnector(connKey, func(st *ConnectorStatus) {
			st.State = ConnectorConnected
			st.ActivePathID = info.PathID
			st.LastError = ""
			st.NextRetryAt = nil
		})
		pm.cfg.Logf("[Path UP] Outbound %s (carrier=%s) ---> %s (Remote Node: %s)",
			info.PathID, ep.Carrier, connKey, info.RemoteNodeID)

		sessCtx, sessCancel := context.WithCancel(ctx)
		go forwarder.ServeEgressWithResume(sessCtx, sess, pm.resumes, nil)

		healthyTimer := time.NewTimer(pm.cfg.HealthyResetAfter)
		var closeReason string
		polCh = pm.currentPolicyCh()
		if len(pm.filterEligibleTargets([]string{dialedTarget})) == 0 {
			closeReason = "disabled by owner policy"
			_ = sess.CloseWithReason(closeReason)
		}

	waitLoop:
		for closeReason == "" {
			select {
			case <-healthyTimer.C:
				if st := sess.PathInfo().State; st == session.PathStateUp || st == session.PathStateDegraded {
					backoff.Reset()
					pm.updateConnector(connKey, func(st *ConnectorStatus) {
						st.Attempts = 0
					})
				} else {
					// An unhealthy sample must not permanently disable backoff recovery.
					healthyTimer.Reset(pm.cfg.HealthyResetAfter)
				}
			case <-polCh:
				polCh = pm.currentPolicyCh()
				if len(pm.filterEligibleTargets([]string{dialedTarget})) == 0 {
					closeReason = "disabled by owner policy"
					_ = sess.CloseWithReason(closeReason)
					break waitLoop
				}
			case <-sess.Done():
				closeReason = sess.PathInfo().CloseReason
				break waitLoop
			case <-ctx.Done():
				_ = sess.CloseWithReason("daemon shutting down")
				break waitLoop
			}
		}

		if !healthyTimer.Stop() {
			select {
			case <-healthyTimer.C:
			default:
			}
		}
		sessCancel()
		pm.UnregisterSession(info.PathID)
		pm.router.NotifyDisconnected(info.Carrier, info.RemoteNodeID, dialedTarget, info.PathID, time.Now().UTC())
		_ = sess.Close()

		if ctx.Err() != nil {
			return
		}

		if closeReason == "disabled by owner policy" {
			backoff.Reset()
			continue
		}

		delay := backoff.Next()
		nextAt := time.Now().UTC().Add(delay)
		attempts := backoff.Attempt()
		if closeReason == "" {
			closeReason = "session closed"
		}
		pm.updateConnector(connKey, func(st *ConnectorStatus) {
			st.State = ConnectorBackoff
			st.Attempts = attempts
			st.ActivePathID = ""
			st.LastError = closeReason
			st.NextRetryAt = &nextAt
		})
		forwarder.TracePathDown(info.PathID)
		pm.cfg.Logf("[Path DOWN] Outbound %s (%s) — reconnecting in %v (attempt #%d)",
			info.PathID, closeReason, delay.Round(time.Millisecond), attempts)

		polCh = pm.currentPolicyCh()
		retryTimer := time.NewTimer(delay)
		select {
		case <-retryTimer.C:
		case <-polCh:
			retryTimer.Stop()
		case <-ctx.Done():
			retryTimer.Stop()
			return
		}
	}
}

func (pm *PathManager) dialSession(ctx context.Context, rawTarget string) (*session.Session, error) {
	ep, err := transport.ParseEndpoint(rawTarget)
	if err != nil {
		return nil, err
	}
	carrier, ok := pm.carriers[ep.Carrier]
	if !ok {
		return nil, fmt.Errorf("unsupported transport carrier %q", ep.Carrier)
	}

	rawConn, err := carrier.Dial(ctx, ep.TargetAddr())
	if err != nil {
		pm.reg.RecordDialFailure(ep.Carrier, err, time.Now().UTC())
		return nil, err
	}

	var sess *session.Session
	sessCfg := pm.sessionConfigWithHealthLog(ep.Carrier)
	if mx, ok := rawConn.(session.StreamMux); ok {
		sess, err = session.NewClientSessionWithMux(pm.myID, rawConn, mx, sessCfg)
	} else {
		sess, err = session.NewClientSessionWithConfig(pm.myID, rawConn, sessCfg)
	}
	if err != nil {
		_ = rawConn.Close()
		pm.reg.RecordDialFailure(ep.Carrier, err, time.Now().UTC())
		return nil, err
	}
	pm.reg.RecordDialSuccess(ep.Carrier, time.Now().UTC())
	return sess, nil
}

// Snapshot returns a thread-safe snapshot of active paths and outbound connector statuses.
func (pm *PathManager) Snapshot() ManagerSnapshot {
	pm.mu.RLock()
	defer pm.mu.RUnlock()

	live := make(map[string]bool, len(pm.paths))
	paths := make([]PathSnapshot, 0, len(pm.paths))
	for id, mp := range pm.paths {
		select {
		case <-mp.sess.Done():
			continue
		default:
		}
		live[id] = true
		paths = append(paths, PathSnapshot{
			Info:        mp.sess.PathInfo(),
			Direction:   mp.direction,
			TargetAddr:  mp.targetAddr,
			ConnectedAt: mp.connectedAt,
			ResumeReady: time.Now().Before(pm.resumeReady[id]),
		})
	}
	sort.Slice(paths, func(i, j int) bool {
		return paths[i].Info.PathID < paths[j].Info.PathID
	})

	conns := make([]ConnectorStatus, 0, len(pm.connOrder))
	for _, addr := range pm.connOrder {
		if st, ok := pm.connectors[addr]; ok {
			copySt := *st
			// A session can finish before its connector publishes the retry deadline.
			// Never advertise a connected path missing from this same snapshot.
			if copySt.State == ConnectorConnected && !live[copySt.ActivePathID] {
				copySt.State = ConnectorConnecting
				copySt.ActivePathID = ""
			}
			if st.NextRetryAt != nil {
				t := *st.NextRetryAt
				copySt.NextRetryAt = &t
			}
			conns = append(conns, copySt)
		}
	}

	return ManagerSnapshot{
		NodeID:       pm.myID.NodeID,
		Role:         pm.myID.Role,
		MaxWarmPaths: pm.cfg.MaxWarmPaths,
		ActivePaths:  paths,
		Connectors:   conns,
		ObservedAt:   time.Now().UTC(),
	}
}

// DisconnectPeer immediately closes all active tunnel sessions associated with nodeID.
func (pm *PathManager) DisconnectPeer(nodeID string) int {
	pm.mu.Lock()
	var toClose []*session.Session
	for id, mp := range pm.paths {
		if mp.sess.PathInfo().RemoteNodeID == nodeID {
			toClose = append(toClose, mp.sess)
			delete(pm.paths, id)
		}
	}
	remaining := len(pm.paths)
	pm.syncCarrierCountsLocked()
	pm.mu.Unlock()

	for _, s := range toClose {
		_ = s.CloseWithReason("peer removed by operator")
		if pm.events != nil {
			info := s.PathInfo()
			pm.events.Record(PathEvent{
				Timestamp:    time.Now().UTC(),
				Type:         EventPathDown,
				Severity:     SeverityCritical,
				PathID:       info.PathID,
				Carrier:      info.Carrier,
				RemoteNodeID: info.RemoteNodeID,
				State:        string(session.PathStateDown),
				Reason:       "peer removed by operator",
				Message:      fmt.Sprintf("path disconnected: peer %s removed", nodeID),
			})
			pm.events.NotePathRemoved(info.LastSeen, remaining, info.PathID, info.Carrier, info.RemoteNodeID, "peer removed by operator")
		}
	}
	return len(toClose)
}

// Events returns recent bounded tunnel events with sequence numbers strictly greater than sinceSeq.
func (pm *PathManager) Events(sinceSeq uint64, limit int) ([]PathEvent, uint64) {
	if pm.events == nil {
		return []PathEvent{}, 0
	}
	return pm.events.Events(sinceSeq, limit)
}

// PeerReachability returns remote peer connectivity state and last confirmed contact timestamp.
func (pm *PathManager) PeerReachability() PeerReachability {
	snap := pm.Snapshot()
	if pm.events == nil {
		return PeerReachability{PeerReachable: len(snap.ActivePaths) > 0}
	}
	return pm.events.Reachability(snap.ActivePaths)
}

// SessionConfig returns the active session configuration.
func (pm *PathManager) SessionConfig() session.Config {
	return pm.cfg.SessionConfig
}

// Wait blocks until the health monitor, listeners, inbound handlers, and connectors exit.
func (pm *PathManager) Wait() {
	pm.wg.Wait()
}
