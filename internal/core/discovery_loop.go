package core

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"raah-daro/internal/discovery"
	"raah-daro/internal/session"
	"raah-daro/internal/transport"
)

const discoveryRaceConnectorKey = "discovery:race"

func splitRaceCandidates(raw string) []string {
	parts := strings.Split(raw, "|")
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, p := range parts {
		s := strings.TrimSpace(p)
		if s == "" {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func (pm *PathManager) connectorCandidates(connKey, fallbackTarget string) []string {
	pm.mu.RLock()
	cands := append([]string(nil), pm.raceGroups[connKey]...)
	pm.mu.RUnlock()
	if len(cands) > 0 {
		return cands
	}
	return splitRaceCandidates(fallbackTarget)
}

type candidateTarget struct {
	raw string
	ep  transport.Endpoint
}

func (pm *PathManager) filterEligibleTargets(targets []string) []candidateTarget {
	eligible := make([]candidateTarget, 0, len(targets))
	seen := make(map[string]struct{}, len(targets))
	for _, raw := range targets {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		ep, err := transport.ParseEndpoint(s)
		if err != nil {
			continue
		}
		entry, ok := pm.reg.Get(ep.Carrier)
		if !ok || !entry.Spec.Enabled || (!entry.Spec.EligibleFor.HealthCheck && !entry.Spec.EligibleFor.RealTraffic) {
			continue
		}
		seen[s] = struct{}{}
		eligible = append(eligible, candidateTarget{raw: s, ep: ep})
	}
	return eligible
}

// DialRaceEndpoints races eligible candidate endpoints using staggered RaceDial and returns
// the first established authenticated session along with its winning endpoint string.
func (pm *PathManager) DialRaceEndpoints(ctx context.Context, candidates []string) (*session.Session, string, error) {
	eligible := pm.filterEligibleTargets(candidates)
	if len(eligible) == 0 {
		return nil, "", errors.New("no policy-eligible endpoints available to dial")
	}
	if len(eligible) == 1 {
		sess, err := pm.dialSession(ctx, eligible[0].raw)
		if err != nil {
			return nil, "", err
		}
		return sess, eligible[0].raw, nil
	}

	eps := make([]transport.Endpoint, len(eligible))
	rawByNormalized := make(map[string]string, len(eligible))
	for i, c := range eligible {
		eps[i] = c.ep
		rawByNormalized[c.ep.String()] = c.raw
	}

	res, err := RaceDial(ctx, eps, pm.cfg.DialRaceStagger, func(dialCtx context.Context, ep transport.Endpoint) (net.Conn, error) {
		raw := rawByNormalized[ep.String()]
		if raw == "" {
			raw = ep.String()
		}
		sess, derr := pm.dialSession(dialCtx, raw)
		if derr != nil {
			return nil, derr
		}
		return &racedSessionConn{sess: sess}, nil
	})
	if err != nil {
		return nil, "", err
	}
	rc, ok := res.Conn.(*racedSessionConn)
	if !ok || rc.sess == nil {
		if res.Conn != nil {
			_ = res.Conn.Close()
		}
		return nil, "", errors.New("unexpected race dial connection wrapper")
	}
	winnerRaw := rawByNormalized[res.Endpoint.String()]
	if winnerRaw == "" {
		winnerRaw = res.Endpoint.String()
	}
	return rc.sess, winnerRaw, nil
}

// StartRaceConnector registers or updates a multi-candidate outbound connector that uses
// staggered RaceDial to connect the fastest eligible endpoint.
func (pm *PathManager) StartRaceConnector(ctx context.Context, connKey string, candidates []string) error {
	if strings.TrimSpace(connKey) == "" {
		return errors.New("race connector key cannot be empty")
	}
	clean := make([]string, 0, len(candidates))
	seen := make(map[string]struct{}, len(candidates))
	for _, raw := range candidates {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if _, err := transport.ParseEndpoint(s); err != nil {
			return fmt.Errorf("invalid race endpoint %q: %w", s, err)
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		clean = append(clean, s)
	}
	if len(clean) == 0 {
		return errors.New("at least one race candidate endpoint is required")
	}

	pm.mu.Lock()
	_, alreadyRunning := pm.connectors[connKey]
	pm.raceGroups[connKey] = clean
	if !alreadyRunning {
		pm.connectors[connKey] = &ConnectorStatus{
			TargetAddr: strings.Join(clean, "|"),
			State:      ConnectorConnecting,
		}
		pm.connOrder = append(pm.connOrder, connKey)
	} else if st := pm.connectors[connKey]; st != nil {
		st.TargetAddr = strings.Join(clean, "|")
	}
	pm.mu.Unlock()

	if !alreadyRunning {
		pm.wg.Add(1)
		go pm.runConnector(ctx, connKey, strings.Join(clean, "|"), 0)
	}
	return nil
}

// ApplyDiscoveredEndpoints validates signed discovered endpoints, updates fallback/discovery
// candidate pools, and hot-starts/updates the non-disruptive backup race connector when ctx != nil.
func (pm *PathManager) ApplyDiscoveredEndpoints(ctx context.Context, endpoints []string) int {
	valid := make([]string, 0, len(endpoints))
	seen := make(map[string]struct{}, len(endpoints))
	for _, raw := range endpoints {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if _, err := transport.ParseEndpoint(s); err != nil {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		valid = append(valid, s)
	}
	if len(valid) == 0 {
		return 0
	}

	pm.mu.Lock()
	pm.discoveredTargets = append([]string(nil), valid...)
	existingSet := make(map[string]struct{}, len(pm.connectors))
	for k := range pm.connectors {
		existingSet[k] = struct{}{}
	}
	pm.mu.Unlock()

	if pm.fallbackCtl != nil {
		pm.fallbackCtl.UpdateBackupEndpoints(valid)
	}

	// Only launch/update discovery race connector for endpoints not already explicitly connected.
	novel := make([]string, 0, len(valid))
	for _, ep := range valid {
		if _, exists := existingSet[ep]; !exists {
			novel = append(novel, ep)
		}
	}
	if ctx != nil && len(novel) > 0 {
		if err := pm.StartRaceConnector(ctx, discoveryRaceConnectorKey, novel); err != nil {
			pm.cfg.Logf("[Discovery] failed to update backup race connector: %v", err)
		}
	}
	return len(valid)
}

// DiscoveredTargets returns a snapshot copy of currently verified backup endpoints from discovery.
func (pm *PathManager) DiscoveredTargets() []string {
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	return append([]string(nil), pm.discoveredTargets...)
}

// StartDiscoveryLoop runs a background loop polling configured signed endpoint discovery feeds
// (HTTPS URL, DNS-over-HTTPS RFC 8484, and/or DNS TXT) and hot-updates backup dial targets
// without disturbing already-established active tunnel sessions.
func (pm *PathManager) StartDiscoveryLoop(ctx context.Context) {
	if len(pm.cfg.DiscoveryPubKey) != ed25519.PublicKeySize {
		return
	}
	if strings.TrimSpace(pm.cfg.DiscoveryURL) == "" &&
		strings.TrimSpace(pm.cfg.DiscoveryDNS) == "" &&
		strings.TrimSpace(pm.cfg.DiscoveryDoHURL) == "" {
		return
	}
	pm.discoveryOnce.Do(func() {
		pm.wg.Add(1)
		go func() {
			defer pm.wg.Done()
			if err := pm.RunDiscoveryOnce(ctx); err != nil && ctx.Err() == nil {
				pm.cfg.Logf("[Discovery] initial sync warning: %v", err)
			}
			interval := pm.cfg.DiscoveryInterval
			if interval <= 0 {
				interval = 5 * time.Minute
			}
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if err := pm.RunDiscoveryOnce(ctx); err != nil && ctx.Err() == nil {
						pm.cfg.Logf("[Discovery] periodic sync warning: %v", err)
					}
				}
			}
		}()
	})
}

// RunDiscoveryOnce executes one polling pass across configured dead-drop sources and applies
// any strictly newer, valid Ed25519-signed announcement.
func (pm *PathManager) RunDiscoveryOnce(ctx context.Context) error {
	if len(pm.cfg.DiscoveryPubKey) != ed25519.PublicKeySize {
		return errors.New("discovery public key not configured")
	}

	pm.mu.RLock()
	minSeq := pm.discoverySeq
	if pm.discoverySeen {
		minSeq = pm.discoverySeq + 1
	}
	pm.mu.RUnlock()

	var (
		best    discovery.Announcement
		found   bool
		lastErr error
	)
	consider := func(ann discovery.Announcement, err error) {
		if err != nil {
			lastErr = err
			return
		}
		if !found || ann.Seq > best.Seq {
			best = ann
			found = true
		}
	}

	if u := strings.TrimSpace(pm.cfg.DiscoveryURL); u != "" {
		consider(discovery.FetchFromURL(ctx, pm.cfg.DiscoveryHTTPClient, u, pm.cfg.DiscoveryPubKey, minSeq))
	}
	if doh := strings.TrimSpace(pm.cfg.DiscoveryDoHURL); doh != "" && strings.TrimSpace(pm.cfg.DiscoveryDNS) != "" {
		consider(discovery.FetchFromDoHTXT(ctx, pm.cfg.DiscoveryHTTPClient, doh, pm.cfg.DiscoveryDNS, pm.cfg.DiscoveryPubKey, minSeq))
	}
	if dnsDomain := strings.TrimSpace(pm.cfg.DiscoveryDNS); dnsDomain != "" {
		consider(discovery.FetchFromDNSTXT(ctx, pm.cfg.DiscoveryResolver, dnsDomain, pm.cfg.DiscoveryPubKey, minSeq))
	}

	if !found {
		return lastErr
	}

	pm.mu.Lock()
	if pm.discoverySeen && best.Seq <= pm.discoverySeq {
		pm.mu.Unlock()
		return nil
	}
	pm.discoverySeen = true
	pm.discoverySeq = best.Seq
	pm.mu.Unlock()

	applied := pm.ApplyDiscoveredEndpoints(ctx, best.Endpoints)
	pm.cfg.Logf("[Discovery] applied seq=%d (%d valid endpoints)", best.Seq, applied)
	return nil
}

type racedSessionConn struct {
	sess *session.Session
}

func (r *racedSessionConn) Read(_ []byte) (int, error)         { return 0, errors.New("not supported") }
func (r *racedSessionConn) Write(_ []byte) (int, error)        { return 0, errors.New("not supported") }
func (r *racedSessionConn) Close() error                       { return r.sess.Close() }
func (r *racedSessionConn) LocalAddr() net.Addr                { return dummyNetAddr{} }
func (r *racedSessionConn) RemoteAddr() net.Addr               { return dummyNetAddr{} }
func (r *racedSessionConn) SetDeadline(_ time.Time) error      { return nil }
func (r *racedSessionConn) SetReadDeadline(_ time.Time) error  { return nil }
func (r *racedSessionConn) SetWriteDeadline(_ time.Time) error { return nil }

type dummyNetAddr struct{}

func (dummyNetAddr) Network() string { return "raah-daro" }
func (dummyNetAddr) String() string  { return "raah-daro" }
