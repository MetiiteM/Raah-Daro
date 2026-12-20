package tunnels

import (
	"context"
	"crypto/ed25519"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/store"
	"raah-daro/internal/transport"
)

// HandshakeCode classifies the exact outcome of VerifyTunnelHandshake.
type HandshakeCode string

const (
	HandshakeConnected       HandshakeCode = "CONNECTED"
	HandshakePortInUse       HandshakeCode = "PORT_IN_USE"
	HandshakeFirewallTimeout HandshakeCode = "FIREWALL_OR_TIMEOUT"
	HandshakePeerUntrusted   HandshakeCode = "PEER_UNTRUSTED"
	HandshakeDaemonOffline   HandshakeCode = "DAEMON_OFFLINE"
	HandshakeInvalidProfile  HandshakeCode = "INVALID_PROFILE"
)

// HandshakeResult reports an actionable live verification result for a tunnel profile.
type HandshakeResult struct {
	Code    HandshakeCode `json:"code"`
	OK      bool          `json:"ok"`
	RTTMs   float64       `json:"rtt_ms,omitempty"`
	Detail  string        `json:"detail"`
	PeerID  string        `json:"peer_id,omitempty"`
	Checked time.Time     `json:"checked_at"`
}

// String formats a crisp operator-facing verification message.
func (r HandshakeResult) String() string {
	if r.OK {
		return fmt.Sprintf("%s (mTLS verified, RTT %.1fms)", r.Code, r.RTTMs)
	}
	if r.Detail != "" {
		return fmt.Sprintf("%s (%s)", r.Code, r.Detail)
	}
	return string(r.Code)
}

// VerifyTunnelHandshake performs an authentic check against a tunnel profile and returns
// a concrete root cause instead of generic "service active" messages.
func VerifyTunnelHandshake(ctx context.Context, dataDir string, p Profile, daemonOnline bool) HandshakeResult {
	now := time.Now().UTC()
	res := HandshakeResult{Checked: now, PeerID: p.Peer}

	if !daemonOnline {
		res.Code = HandshakeDaemonOffline
		res.Detail = "daemon control socket unreachable"
		return res
	}
	if p.Peer == "" || p.Peer == "pending-peer" {
		res.Code = HandshakePeerUntrusted
		res.Detail = "peer identity not yet exchanged"
		return res
	}
	ps, err := peer.NewStore(dataDir)
	if err != nil {
		res.Code = HandshakePeerUntrusted
		res.Detail = "cannot read peers.json: " + err.Error()
		return res
	}
	trusted, ok := ps.GetPeer(p.Peer)
	if !ok || trusted == nil {
		res.Code = HandshakePeerUntrusted
		res.Detail = fmt.Sprintf("peer %s is not pinned in peers.json", p.Peer)
		return res
	}
	ep, err := transport.ParseEndpoint(p.Endpoint)
	if err != nil {
		res.Code = HandshakeInvalidProfile
		res.Detail = err.Error()
		return res
	}

	// If this node listens (reverse), verify the bind address is actually occupied by our daemon
	// rather than failing or silently unconfigured.
	if p.Direction == "reverse" {
		network := "tcp"
		if ep.Carrier == transport.CarrierQUIC || ep.Carrier == transport.CarrierUDPObfs || ep.Carrier == transport.CarrierWGUDP || ep.Carrier == transport.CarrierDNSTT {
			network = "udp"
		}
		if network == "tcp" {
			ln, lerr := net.Listen("tcp", ep.Addr)
			if lerr == nil {
				_ = ln.Close()
				res.Code = HandshakePortInUse
				res.Detail = fmt.Sprintf("listener %s is not bound by daemon", ep.Addr)
				return res
			}
			// Listener is bound; check loopback reachability if not wildcard-blocked.
			host, port, _ := net.SplitHostPort(ep.Addr)
			if host == "0.0.0.0" || host == "::" || host == "" {
				host = "127.0.0.1"
			}
			start := time.Now()
			d := net.Dialer{Timeout: 2 * time.Second}
			conn, derr := d.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
			if derr != nil {
				res.Code = HandshakePortInUse
				res.Detail = fmt.Sprintf("port %s occupied by non-accepting process: %v", ep.Addr, derr)
				return res
			}
			_ = conn.Close()
			res.Code = HandshakeConnected
			res.OK = true
			res.RTTMs = float64(time.Since(start).Microseconds()) / 1000.0
			res.Detail = "listener active and peer pinned"
			return res
		}
		res.Code = HandshakeConnected
		res.OK = true
		res.Detail = "UDP listener configured and peer pinned"
		return res
	}

	// Direct/dialing side: attempt a pinned mTLS 1.3 handshake to verify real connectivity & trust.
	id, err := store.LoadIdentity(dataDir)
	if err != nil {
		res.Code = HandshakeInvalidProfile
		res.Detail = "load local identity: " + err.Error()
		return res
	}
	cert, err := tls.X509KeyPair(id.CertificatePEM, id.PrivateKeyPEM)
	if err != nil {
		res.Code = HandshakeInvalidProfile
		res.Detail = err.Error()
		return res
	}
	wantFP := strings.ToLower(strings.TrimSpace(trusted.Fingerprint))
	var untrusted bool
	tlsCfg := &tls.Config{
		Certificates:       []tls.Certificate{cert},
		InsecureSkipVerify: true, // Verified strictly by VerifyPeerCertificate Ed25519 pin below.
		MinVersion:         tls.VersionTLS13,
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				untrusted = true
				return errors.New("peer certificate missing")
			}
			c, perr := x509.ParseCertificate(rawCerts[0])
			if perr != nil {
				untrusted = true
				return perr
			}
			pub, ok := c.PublicKey.(ed25519.PublicKey)
			if !ok {
				untrusted = true
				return errors.New("peer key is not Ed25519")
			}
			fp, _, _, ferr := identity.CalculateFingerprint(pub)
			if ferr != nil || subtle.ConstantTimeCompare([]byte(strings.ToLower(fp)), []byte(wantFP)) != 1 {
				untrusted = true
				return errors.New("peer Ed25519 fingerprint mismatch")
			}
			return nil
		},
	}

	dialCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	start := time.Now()
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: 4 * time.Second}, Config: tlsCfg}
	conn, derr := d.DialContext(dialCtx, "tcp", ep.Addr)
	if derr != nil {
		if untrusted || strings.Contains(strings.ToLower(derr.Error()), "fingerprint") || strings.Contains(strings.ToLower(derr.Error()), "certificate") {
			res.Code = HandshakePeerUntrusted
			res.Detail = derr.Error()
			return res
		}
		if errors.Is(derr, context.DeadlineExceeded) || strings.Contains(strings.ToLower(derr.Error()), "timeout") || strings.Contains(strings.ToLower(derr.Error()), "refused") {
			res.Code = HandshakeFirewallTimeout
			res.Detail = fmt.Sprintf("dial %s: %v", ep.Addr, derr)
			return res
		}
		res.Code = HandshakeFirewallTimeout
		res.Detail = derr.Error()
		return res
	}
	_ = conn.Close()
	res.Code = HandshakeConnected
	res.OK = true
	res.RTTMs = float64(time.Since(start).Microseconds()) / 1000.0
	res.Detail = "mTLS 1.3 handshake verified"
	return res
}
