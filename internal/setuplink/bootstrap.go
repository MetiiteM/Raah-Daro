package setuplink

import (
	"bufio"
	"context"
	"crypto/ed25519"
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
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/store"
	"raah-daro/internal/tunnels"
)

const (
	BootstrapFileName   = "bootstrap_tokens.json"
	DefaultBootstrapTTL = 15 * time.Minute
	BootstrapALPN       = "raah-daro-bootstrap-v1"
	PendingPeerSentinel = "pending-peer"
)

// BootstrapRecord stores only the SHA-256 hash of a single-use bootstrap secret.
type BootstrapRecord struct {
	TokenHash  string    `json:"token_hash"`
	TunnelName string    `json:"tunnel_name"`
	ExpiresAt  time.Time `json:"expires_at"`
	Used       bool      `json:"used"`
	UsedBy     string    `json:"used_by,omitempty"`
	UsedAt     time.Time `json:"used_at,omitempty"`
}

type bootstrapRequest struct {
	Token       string `json:"token"`
	NodeID      string `json:"node_id"`
	Fingerprint string `json:"fingerprint"`
	Role        string `json:"role"`
}

type bootstrapResponse struct {
	OK          bool   `json:"ok"`
	Error       string `json:"error,omitempty"`
	NodeID      string `json:"node_id,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	TunnelName  string `json:"tunnel_name,omitempty"`
}

var (
	bootstrapMu         sync.Mutex
	onBootstrapComplete func(dataDir, remoteNodeID, tunnelName string)
)

// SetOnBootstrapComplete registers a daemon hook invoked immediately after a mutual
// Ed25519 bootstrap exchange pins a new peer and updates tunnels.yaml, enabling hot-reload.
func SetOnBootstrapComplete(fn func(dataDir, remoteNodeID, tunnelName string)) {
	bootstrapMu.Lock()
	onBootstrapComplete = fn
	bootstrapMu.Unlock()
}

func hashBootstrapToken(token string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return hex.EncodeToString(sum[:])
}

func loadBootstrapLocked(path string) ([]BootstrapRecord, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var list []BootstrapRecord
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	return list, nil
}

func saveBootstrapLocked(path string, list []BootstrapRecord) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	_ = os.Chmod(tmp, 0600)
	tunnels.SyncFileOwner(tmp)
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	tunnels.SyncFileOwner(path)
	return nil
}

// IssueBootstrapToken generates a 128-bit single-use token, persists only its SHA-256 hash
// bound to tunnelName with a short TTL, and returns the raw token for embedding in rd:// v2.
func IssueBootstrapToken(dataDir, tunnelName string, ttl time.Duration) (string, error) {
	if strings.TrimSpace(dataDir) == "" || strings.TrimSpace(tunnelName) == "" {
		return "", errors.New("dataDir and tunnelName are required")
	}
	if ttl <= 0 {
		ttl = DefaultBootstrapTTL
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw)
	rec := BootstrapRecord{
		TokenHash:  hashBootstrapToken(token),
		TunnelName: strings.TrimSpace(tunnelName),
		ExpiresAt:  time.Now().UTC().Add(ttl),
	}

	bootstrapMu.Lock()
	defer bootstrapMu.Unlock()
	path := filepath.Join(dataDir, BootstrapFileName)
	existing, err := loadBootstrapLocked(path)
	if err != nil {
		return "", err
	}
	now := time.Now().UTC()
	kept := make([]BootstrapRecord, 0, len(existing)+1)
	for _, r := range existing {
		if !r.Used && now.Before(r.ExpiresAt) {
			kept = append(kept, r)
		}
	}
	kept = append(kept, rec)
	if err := saveBootstrapLocked(path, kept); err != nil {
		return "", err
	}
	return token, nil
}

// ConsumeBootstrapToken validates and atomically burns a single-use token, pins the remote
// Ed25519 identity in peers.json, and binds the pending tunnel profile in tunnels.yaml to remoteNodeID.
func ConsumeBootstrapToken(dataDir, token, remoteNodeID, remoteFingerprint, remoteRole, remoteAddr string) (string, error) {
	token = strings.TrimSpace(token)
	remoteNodeID = strings.TrimSpace(remoteNodeID)
	remoteFingerprint = strings.ToLower(strings.TrimSpace(remoteFingerprint))
	if token == "" || remoteNodeID == "" || remoteFingerprint == "" {
		return "", errors.New("bootstrap token, node_id, and fingerprint are required")
	}
	if len(remoteFingerprint) != 64 {
		return "", errors.New("invalid remote fingerprint length")
	}
	wantHash := hashBootstrapToken(token)
	now := time.Now().UTC()

	bootstrapMu.Lock()
	defer bootstrapMu.Unlock()
	path := filepath.Join(dataDir, BootstrapFileName)
	list, err := loadBootstrapLocked(path)
	if err != nil {
		return "", err
	}
	idx := -1
	for i := range list {
		if subtle.ConstantTimeCompare([]byte(list[i].TokenHash), []byte(wantHash)) == 1 {
			idx = i
			break
		}
	}
	if idx < 0 {
		return "", errors.New("invalid or unknown bootstrap token")
	}
	rec := &list[idx]
	if rec.Used {
		return "", errors.New("bootstrap token already consumed")
	}
	if now.After(rec.ExpiresAt) {
		return "", errors.New("bootstrap token expired")
	}

	// Validate the target before consuming the token or changing the peer store.
	tPath := filepath.Join(dataDir, "tunnels.yaml")
	f, rev, _, err := tunnels.ReadProfiles(tPath)
	if err != nil {
		return "", fmt.Errorf("read bootstrap profile: %w", err)
	}
	var target *tunnels.Profile
	for i := range f.Tunnels {
		if f.Tunnels[i].Name == rec.TunnelName {
			target = &f.Tunnels[i]
			break
		}
	}
	if target == nil {
		return "", errors.New("bootstrap profile no longer exists")
	}
	if target.Peer != "" && target.Peer != PendingPeerSentinel && target.Peer != remoteNodeID {
		return "", errors.New("bootstrap profile is bound to a different peer")
	}

	ps, known, err := checkedPeer(dataDir, remoteNodeID, remoteFingerprint)
	if err != nil {
		return "", err
	}
	// Atomically burn token before pinning peer so replay cannot succeed.
	rec.Used = true
	rec.UsedBy = remoteNodeID
	rec.UsedAt = now
	if err := saveBootstrapLocked(path, list); err != nil {
		return "", err
	}

	if remoteRole == "" {
		remoteRole = "secondary"
	}
	if !known {
		if err := ps.AddOrUpdatePeer(&peer.Peer{
			NodeID:      remoteNodeID,
			Fingerprint: remoteFingerprint,
			Role:        remoteRole,
			LastAddress: remoteAddr,
			PairedAt:    now,
			Status:      "paired",
		}); err != nil {
			return "", fmt.Errorf("pin remote peer: %w", err)
		}
	}

	if target.Peer != remoteNodeID {
		target.Peer = remoteNodeID
		if err := tunnels.EditProfile(tPath, rev, target.Name, *target, func(tunnels.Profile) error { return nil }); err != nil {
			return "", fmt.Errorf("peer saved but profile binding failed (token consumed, fix profile and issue a new link): %w", err)
		}
	}
	cb := onBootstrapComplete
	if cb != nil {
		go cb(dataDir, remoteNodeID, rec.TunnelName)
	}
	return rec.TunnelName, nil
}

// StartBootstrapListener runs a TLS 1.3 one-time mutual trust endpoint on Iran.
// It verifies proof-of-possession of Kharej's Ed25519 client certificate, validates
// and burns the bootstrap token, pins Kharej in peers.json, and binds the tunnel profile.
func StartBootstrapListener(ctx context.Context, dataDir, bindAddr string) (int, func(), error) {
	id, err := store.LoadIdentity(dataDir)
	if err != nil {
		return 0, nil, fmt.Errorf("load local identity: %w", err)
	}
	cert, err := tls.X509KeyPair(id.CertificatePEM, id.PrivateKeyPEM)
	if err != nil {
		return 0, nil, fmt.Errorf("build local TLS cert: %w", err)
	}
	tlsCfg := &tls.Config{
		Certificates: []tls.Certificate{cert},
		ClientAuth:   tls.RequireAnyClientCert,
		MinVersion:   tls.VersionTLS13,
		NextProtos:   []string{BootstrapALPN},
	}
	ln, err := tls.Listen("tcp", bindAddr, tlsCfg)
	if err != nil {
		return 0, nil, err
	}
	port := ln.Addr().(*net.TCPAddr).Port

	stopCtx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		go func() {
			<-stopCtx.Done()
			_ = ln.Close()
		}()
		for {
			conn, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer c.Close()
				handleBootstrapConn(c, dataDir, id)
			}(conn)
		}
	}()

	stop := func() {
		cancel()
		_ = ln.Close()
		wg.Wait()
	}
	return port, stop, nil
}

func handleBootstrapConn(c net.Conn, dataDir string, localID *identity.Identity) {
	_ = c.SetDeadline(time.Now().Add(15 * time.Second))
	enc := json.NewEncoder(c)
	tc, ok := c.(*tls.Conn)
	if !ok {
		return
	}
	if err := tc.Handshake(); err != nil {
		return
	}
	st := tc.ConnectionState()
	if len(st.PeerCertificates) == 0 {
		_ = enc.Encode(bootstrapResponse{OK: false, Error: "client certificate required"})
		return
	}
	certFP := certEd25519Fingerprint(st.PeerCertificates[0])
	if certFP == "" {
		_ = enc.Encode(bootstrapResponse{OK: false, Error: "client certificate must use Ed25519"})
		return
	}

	line, err := bufio.NewReader(tc).ReadBytes('\n')
	if err != nil {
		return
	}
	var req bootstrapRequest
	if err := json.Unmarshal(line, &req); err != nil {
		_ = enc.Encode(bootstrapResponse{OK: false, Error: "invalid bootstrap request"})
		return
	}
	if !strings.EqualFold(certFP, req.Fingerprint) {
		_ = enc.Encode(bootstrapResponse{OK: false, Error: "client certificate fingerprint mismatch"})
		return
	}
	remoteHost, _, _ := net.SplitHostPort(c.RemoteAddr().String())
	tunnelName, err := ConsumeBootstrapToken(dataDir, req.Token, req.NodeID, certFP, req.Role, remoteHost)
	if err != nil {
		_ = enc.Encode(bootstrapResponse{OK: false, Error: err.Error()})
		return
	}
	_ = enc.Encode(bootstrapResponse{
		OK:          true,
		NodeID:      localID.NodeID,
		Fingerprint: localID.Fingerprint,
		TunnelName:  tunnelName,
	})
}

// ExchangeBootstrap connects from Kharej to Iran's bootstrap TLS 1.3 listener,
// pins Iran's Ed25519 cert fingerprint, proves possession of Kharej's Ed25519 key,
// and burns the single-use bootstrap token to complete mutual Ed25519 trust.
func ExchangeBootstrap(ctx context.Context, host string, port int, token, iranFingerprint string, localID *identity.Identity) error {
	if localID == nil {
		return errors.New("local identity required for bootstrap exchange")
	}
	iranFingerprint = strings.ToLower(strings.TrimSpace(iranFingerprint))
	if iranFingerprint == "" {
		return errors.New("iran fingerprint required for pinned TLS bootstrap")
	}
	cert, err := tls.X509KeyPair(localID.CertificatePEM, localID.PrivateKeyPEM)
	if err != nil {
		return err
	}
	tlsCfg := &tls.Config{
		Certificates:       []tls.Certificate{cert},
		InsecureSkipVerify: true, // Verified strictly by VerifyPeerCertificate Ed25519 fingerprint pin below.
		MinVersion:         tls.VersionTLS13,
		NextProtos:         []string{BootstrapALPN},
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return errors.New("peer certificate missing")
			}
			parsed, perr := x509.ParseCertificate(rawCerts[0])
			if perr != nil {
				return perr
			}
			fp := certEd25519Fingerprint(parsed)
			if subtle.ConstantTimeCompare([]byte(fp), []byte(iranFingerprint)) != 1 {
				return errors.New("peer Ed25519 fingerprint mismatch")
			}
			return nil
		},
	}
	dialer := tls.Dialer{
		NetDialer: &net.Dialer{Timeout: 10 * time.Second},
		Config:    tlsCfg,
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("bootstrap connect %s: %w", addr, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))

	if err := json.NewEncoder(conn).Encode(bootstrapRequest{
		Token:       token,
		NodeID:      localID.NodeID,
		Fingerprint: localID.Fingerprint,
		Role:        localID.Role,
	}); err != nil {
		return err
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return fmt.Errorf("bootstrap reply: %w", err)
	}
	var resp bootstrapResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		return fmt.Errorf("decode bootstrap reply: %w", err)
	}
	if !resp.OK {
		return fmt.Errorf("bootstrap rejected: %s", resp.Error)
	}
	return nil
}

func certEd25519Fingerprint(c *x509.Certificate) string {
	if c == nil {
		return ""
	}
	edPub, ok := c.PublicKey.(ed25519.PublicKey)
	if !ok {
		return ""
	}
	fp, _, _, err := identity.CalculateFingerprint(edPub)
	if err != nil {
		return ""
	}
	return fp
}
