package setuplink

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/identity"
	"raah-daro/internal/managed"
	"raah-daro/internal/peer"
	"raah-daro/internal/store"
	"raah-daro/internal/tunnels"
)

const bundleVersionByte byte = 2

// Envelope is the unified v2 rd:// setup payload embedding both tunnel config
// and the originating node's public Ed25519 identity (never private keys).
type Envelope struct {
	Version         int             `json:"v"`
	Host            string          `json:"host,omitempty"`
	PeerNodeID      string          `json:"peer_node_id,omitempty"`
	PeerFingerprint string          `json:"peer_fingerprint,omitempty"`
	PeerRole        string          `json:"peer_role,omitempty"`
	PeerPubKeyB64   string          `json:"peer_pubkey_b64,omitempty"`
	BootstrapToken  string          `json:"bootstrap_token,omitempty"`
	BootstrapPort   int             `json:"bootstrap_port,omitempty"`
	KeepaliveSec    int             `json:"keepalive_sec,omitempty"`
	MTU             int             `json:"mtu,omitempty"`
	CreatedAt       string          `json:"created_at,omitempty"`
	Profile         tunnels.Profile `json:"profile"`
}

// Validate checks envelope fields and embedded Ed25519 public key material.
func (e Envelope) Validate() error {
	if e.Version != 0 && e.Version != 2 {
		return errors.New("unsupported rd bundle version")
	}
	if strings.TrimSpace(e.Profile.Name) == "" {
		return errors.New("bundle profile name is required")
	}
	if e.Profile.Direction != "reverse" && e.Profile.Direction != "direct" {
		return errors.New("bundle direction must be reverse or direct")
	}
	if e.PeerFingerprint != "" {
		b, err := hex.DecodeString(e.PeerFingerprint)
		if err != nil || len(b) != 32 {
			return errors.New("invalid peer_fingerprint (expected 64 hex chars)")
		}
	}
	if e.PeerPubKeyB64 != "" {
		raw, err := base64.RawURLEncoding.DecodeString(e.PeerPubKeyB64)
		if err != nil {
			raw, err = base64.StdEncoding.DecodeString(e.PeerPubKeyB64)
		}
		if err != nil || len(raw) != ed25519.PublicKeySize {
			return errors.New("invalid peer_pubkey_b64 (expected 32-byte Ed25519 public key)")
		}
	}
	if e.KeepaliveSec < 0 || e.KeepaliveSec > 300 {
		return errors.New("invalid keepalive_sec")
	}
	if e.MTU != 0 && (e.MTU < 576 || e.MTU > 9000) {
		return errors.New("invalid mtu")
	}
	return nil
}

// EncodeBundle serializes a checksummed v2 rd:// setup link (deflate + SHA-256 tag).
func EncodeBundle(env Envelope) (string, error) {
	env.Version = 2
	if env.CreatedAt == "" {
		env.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if env.Profile.Peer == "" {
		env.Profile.Peer = PendingPeerSentinel
	}
	if err := env.Validate(); err != nil {
		return "", err
	}
	raw, err := json.Marshal(env)
	if err != nil || len(raw) > bound {
		return "", invalid
	}
	var b bytes.Buffer
	b.WriteByte(bundleVersionByte)
	w, _ := flate.NewWriter(&b, flate.BestCompression)
	if _, err := w.Write(raw); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	sum := sha256.Sum256(b.Bytes())
	b.Write(sum[:12])
	return prefix + base64.RawURLEncoding.EncodeToString(b.Bytes()), nil
}

// DecodeBundle decodes either a v2 rd:// bundle or a legacy v1 rd:// bare profile.
func DecodeBundle(link string) (Envelope, error) {
	var zero Envelope
	if !strings.HasPrefix(link, prefix) || len(link) > 2*bound || strings.ContainsAny(link, " \n\r\t") {
		return zero, invalid
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(link[len(prefix):])
	if err != nil || len(b) < 14 {
		return zero, invalid
	}
	ver := b[0]
	n := len(b) - 12
	sum := sha256.Sum256(b[:n])
	if !bytes.Equal(b[n:], sum[:12]) {
		return zero, invalid
	}
	if ver == 1 {
		p, err := decodeV1Raw(b[1:n])
		if err != nil {
			return zero, err
		}
		return Envelope{Version: 1, PeerNodeID: p.Peer, Profile: p}, nil
	}
	if ver != bundleVersionByte {
		return zero, invalid
	}
	buf := bytes.NewReader(b[1:n])
	r := flate.NewReader(buf)
	defer r.Close()
	raw, err := io.ReadAll(io.LimitReader(r, bound+1))
	if err != nil || len(raw) > bound || buf.Len() != 0 {
		return zero, invalid
	}
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return zero, invalid
	}
	if err := env.Validate(); err != nil {
		return zero, err
	}
	return env, nil
}

// EnsureIdentity silently loads or initializes an Ed25519 identity in dir (never prompting).
func EnsureIdentity(dir, role string) (*identity.Identity, error) {
	if role != "primary" && role != "secondary" {
		role = "primary"
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if store.Exists(dir) {
		return store.LoadIdentity(dir)
	}
	id, err := identity.GenerateIdentity(role)
	if err != nil {
		return nil, err
	}
	if err := store.SaveIdentity(dir, id, false); err != nil {
		return nil, err
	}
	return id, nil
}

// BuildEnvelopeFromProfile attaches the local node's public Ed25519 identity and a fresh
// single-use bootstrap token to a tunnel profile (never embedding self NodeID as Peer).
func BuildEnvelopeFromProfile(dir, host string, p tunnels.Profile, keepaliveSec int) (Envelope, error) {
	id, err := EnsureIdentity(dir, "primary")
	if err != nil {
		return Envelope{}, err
	}
	if p.Peer == "" || p.Peer == id.NodeID {
		p.Peer = PendingPeerSentinel
	}
	bootTok, err := IssueBootstrapToken(dir, p.Name, DefaultBootstrapTTL)
	if err != nil {
		return Envelope{}, fmt.Errorf("issue bootstrap token: %w", err)
	}
	env := Envelope{
		Version:         2,
		Host:            strings.TrimSpace(host),
		PeerNodeID:      id.NodeID,
		PeerFingerprint: id.Fingerprint,
		PeerRole:        id.Role,
		BootstrapToken:  bootTok,
		KeepaliveSec:    keepaliveSec,
		MTU:             p.MTU,
		CreatedAt:       time.Now().UTC().Format(time.RFC3339),
		Profile:         p,
	}
	if len(id.PublicKey) == ed25519.PublicKeySize {
		env.PeerPubKeyB64 = base64.RawURLEncoding.EncodeToString(id.PublicKey)
	}
	return env, nil
}

// BuildPairingEnvelope requires a return address and an active pairing listener
// for both data directions. BuildEnvelopeFromProfile still supports offline imports.
func BuildPairingEnvelope(ctx context.Context, dir, socket, host string, p tunnels.Profile) (Envelope, error) {
	if err := ctx.Err(); err != nil {
		return Envelope{}, err
	}
	if strings.TrimSpace(host) == "" {
		return Envelope{}, errors.New("pairing address is required")
	}
	// A listener belongs to the host that created it unless explicitly shared.
	p.Mappings = nil
	env, err := BuildEnvelopeFromProfile(dir, host, p, 3)
	if err != nil {
		return Envelope{}, err
	}
	port, err := EnsureDaemonBootstrap(ctx, dir, socket)
	if err != nil {
		return Envelope{}, fmt.Errorf("start pairing listener: %w", err)
	}
	if port < 1 || port > 65535 {
		return Envelope{}, errors.New("invalid pairing listener port")
	}
	env.BootstrapPort = port
	return env, nil
}

// ExportBundle exports a named tunnel profile as a v2 rd:// link with embedded identity.
func ExportBundle(ctx context.Context, dir, socket, name, host string) (string, error) {
	return ExportBundleWithMappings(ctx, dir, socket, name, host, false)
}

// ExportBundleWithMappings controls forwarding rules without changing the stored source profile.
func ExportBundleWithMappings(ctx context.Context, dir, socket, name, host string, include bool) (string, error) {
	if _, err := EnsureIdentity(dir, "primary"); err != nil {
		return "", err
	}
	rows, _, offline, err := loadProfiles(ctx, dir, socket)
	if err != nil {
		return "", err
	}
	_ = offline
	for _, x := range rows {
		if x.Name == name {
			env, err := BuildPairingEnvelope(ctx, dir, socket, host, x)
			if err != nil {
				return "", err
			}
			if include {
				env.Profile.Mappings = x.Mappings
			}
			return EncodeBundle(env)
		}
	}
	return "", errors.New("unknown tunnel")
}

// ForceEndpointHost unconditionally replaces the host in endpoint while preserving scheme, port, and path.
func ForceEndpointHost(endpoint, newHost string) string {
	newHost = strings.TrimSpace(newHost)
	if newHost == "" {
		return endpoint
	}
	if strings.Contains(endpoint, "://") {
		u, err := url.Parse(endpoint)
		if err != nil || u.Host == "" {
			return endpoint
		}
		_, port, err := net.SplitHostPort(u.Host)
		if err != nil {
			return endpoint
		}
		u.Host = net.JoinHostPort(newHost, port)
		return u.String()
	}
	_, port, err := net.SplitHostPort(endpoint)
	if err != nil {
		return endpoint
	}
	return net.JoinHostPort(newHost, port)
}

// RewriteEndpointHost replaces an unspecified bind host (0.0.0.0 / ::) with remoteHost.
func RewriteEndpointHost(endpoint, remoteHost string) string {
	remoteHost = strings.TrimSpace(remoteHost)
	if remoteHost == "" {
		return endpoint
	}
	if strings.Contains(endpoint, "://") {
		u, err := url.Parse(endpoint)
		if err != nil || u.Host == "" {
			return endpoint
		}
		h, port, err := net.SplitHostPort(u.Host)
		if err != nil {
			return endpoint
		}
		if h == "0.0.0.0" || h == "::" || h == "" || h == "[::]" {
			u.Host = net.JoinHostPort(remoteHost, port)
			return u.String()
		}
		return endpoint
	}
	h, port, err := net.SplitHostPort(endpoint)
	if err != nil {
		return endpoint
	}
	if h == "0.0.0.0" || h == "::" || h == "" || h == "[::]" {
		return net.JoinHostPort(remoteHost, port)
	}
	return endpoint
}

// ApplyBundle decodes a v1 or v2 rd:// link, silently initializes local identity if needed,
// trusts the embedded remote Ed25519 identity in peers.json, and saves the matching profile
// into tunnels.yaml (live socket if daemon is running, or atomic offline edit).
func ApplyBundle(ctx context.Context, dir, socket, link, localRole string) (tunnels.Profile, Envelope, error) {
	return ApplyBundleWithMappings(ctx, dir, socket, link, localRole, true)
}

// ApplyBundleWithMappings controls forwarding rules without changing the stored source profile.
func ApplyBundleWithMappings(ctx context.Context, dir, socket, link, localRole string, accept bool) (tunnels.Profile, Envelope, error) {
	env, err := DecodeBundle(link)
	if err != nil {
		return tunnels.Profile{}, env, err
	}
	if !accept {
		env.Profile.Mappings = nil
	}
	if localRole == "" {
		localRole = "secondary"
	}
	// A rejected duplicate must not consume the remote token or change local trust.
	rows, rev, offline, err := loadProfiles(ctx, dir, socket)
	if err != nil {
		return tunnels.Profile{}, env, err
	}
	for _, x := range rows {
		if strings.EqualFold(x.Name, env.Profile.Name) {
			return tunnels.Profile{}, env, fmt.Errorf("tunnel %q already exists; use link repair on the pending node", x.Name)
		}
	}
	var ps *peer.Store
	known := false
	if env.PeerNodeID != "" && env.PeerFingerprint != "" {
		ps, known, err = checkedPeer(dir, env.PeerNodeID, env.PeerFingerprint)
		if err != nil {
			return tunnels.Profile{}, env, err
		}
	}
	localID, err := EnsureIdentity(dir, localRole)
	if err != nil {
		return tunnels.Profile{}, env, fmt.Errorf("init local identity: %w", err)
	}

	// If sender provided a single-use TLS 1.3 bootstrap listener, complete reciprocal Ed25519 trust now.
	if env.BootstrapToken != "" && env.BootstrapPort > 0 && env.Host != "" && env.PeerFingerprint != "" {
		if err := ExchangeBootstrap(ctx, env.Host, env.BootstrapPort, env.BootstrapToken, env.PeerFingerprint, localID); err != nil {
			return tunnels.Profile{}, env, fmt.Errorf("mutual Ed25519 bootstrap failed: %w", err)
		}
	}

	// Auto-trust sender's Ed25519 identity when embedded in v2 link (no manual pairing step!).
	if ps != nil && !known {
		lastAddr := env.Host
		if env.PeerRole == "" {
			env.PeerRole = "primary"
		}
		if err := ps.AddOrUpdatePeer(&peer.Peer{
			NodeID:      env.PeerNodeID,
			Fingerprint: env.PeerFingerprint,
			Role:        env.PeerRole,
			LastAddress: lastAddr,
			PairedAt:    time.Now().UTC(),
			Status:      "paired",
		}); err != nil {
			return tunnels.Profile{}, env, fmt.Errorf("trust sender peer: %w", err)
		}
	}

	p := env.Profile
	if env.PeerNodeID != "" {
		p.Peer = env.PeerNodeID
	}
	// In tunnels.yaml semantics on each node, "reverse" binds locally (listens) and "direct" dials out.
	// When applying Iran's link on Kharej (secondary), invert direction so the two nodes match seamlessly.
	if localRole == "secondary" {
		if p.Direction == "reverse" {
			p.Direction = "direct"
			if env.Host != "" {
				p.Endpoint = RewriteEndpointHost(p.Endpoint, env.Host)
			}
		} else if p.Direction == "direct" {
			p.Direction = "reverse"
			p.Endpoint = ForceEndpointHost(p.Endpoint, "0.0.0.0")
		}
	}
	if p.Enabled == nil {
		on := true
		p.Enabled = &on
	}
	// Validate port availability only when this side listens (direct on Kharej / reverse on Iran).
	if (localRole == "secondary" && p.Direction == "direct") || (localRole == "primary" && p.Direction == "reverse") {
		if _, portStr, err := net.SplitHostPort(stripSchemeAndPath(p.Endpoint)); err == nil {
			if port, perr := strconv.Atoi(portStr); perr == nil && port > 0 && port <= 65535 {
				// Leave actual live conflict check to caller when daemon may already own the port.
				_ = port
			}
		}
	}

	if offline {
		path := filepath.Join(dir, "tunnels.yaml")
		if err = os.MkdirAll(dir, 0700); err == nil {
			err = tunnels.EditProfile(path, rev, "", p, func(tunnels.Profile) error { return nil })
		}
	} else {
		_, err = api.NewClient(socket).Manage(ctx, managed.Request{Action: "save", Revision: rev, Profile: p})
	}
	if err != nil {
		return tunnels.Profile{}, env, err
	}
	return p, env, nil
}

func loadProfiles(ctx context.Context, dir, socket string) ([]tunnels.Profile, string, bool, error) {
	path := filepath.Join(dir, "tunnels.yaml")
	_, err := os.Stat(socket)
	offline := errors.Is(err, os.ErrNotExist)
	if offline {
		f, r, _, e := tunnels.ReadProfiles(path)
		if e != nil {
			return nil, "", true, e
		}
		return f.Tunnels, r, true, nil
	}
	v, e := api.NewClient(socket).Manage(ctx, managed.Request{Action: "list"})
	if e != nil {
		return nil, "", false, e
	}
	return v.Profiles, v.Revision, false, nil
}

func stripSchemeAndPath(ep string) string {
	if strings.Contains(ep, "://") {
		if u, err := url.Parse(ep); err == nil && u.Host != "" {
			return u.Host
		}
	}
	if i := strings.IndexByte(ep, '/'); i > 0 {
		return ep[:i]
	}
	return ep
}
