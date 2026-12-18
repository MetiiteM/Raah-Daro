package pairing

import (
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
)

// JoinPairing connects to the listening peer, verifies its pinned fingerprint,
// sends cryptographic proof, and exchanges identities.
func JoinPairing(myIdentity *identity.Identity, rawCode string, peerStore *peer.Store, timeout time.Duration) (*peer.Peer, error) {
	if myIdentity == nil {
		return nil, errors.New("identity cannot be nil")
	}
	if peerStore == nil {
		return nil, errors.New("peer store cannot be nil")
	}
	if timeout <= 0 {
		timeout = 15 * time.Second
	}

	code, err := Decode(rawCode)
	var canonical string
	if err == nil {
		canonical, err = code.Encode()
	}
	if err != nil {
		return nil, fmt.Errorf("invalid pairing code: %w", err)
	}

	if code.IsExpired(time.Now().UTC()) {
		return nil, ErrCodeExpired
	}

	myCert, err := tls.X509KeyPair(myIdentity.CertificatePEM, myIdentity.PrivateKeyPEM)
	if err != nil {
		return nil, fmt.Errorf("failed to load local TLS key pair: %w", err)
	}

	// Custom TLS config for strict fingerprint pinning
	tlsConfig := &tls.Config{
		Certificates:       []tls.Certificate{myCert},
		MinVersion:         tls.VersionTLS13,
		NextProtos:         []string{PairALPN},
		InsecureSkipVerify: true, // We do NOT trust public CAs; we strictly pin the exact SPKI fingerprint
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return errors.New("server presented no certificates")
			}

			cert, err := x509.ParseCertificate(rawCerts[0])
			if err != nil {
				return fmt.Errorf("failed to parse server certificate: %w", err)
			}

			pubKey, ok := cert.PublicKey.(ed25519.PublicKey)
			if !ok {
				return errors.New("server public key is not ed25519")
			}

			calculatedFP, _, _, err := identity.CalculateFingerprint(pubKey)
			if err != nil {
				return fmt.Errorf("failed to calculate server certificate fingerprint: %w", err)
			}

			if !SafeCompareStrings(calculatedFP, code.IssuerFingerprint) {
				return fmt.Errorf("server certificate fingerprint mismatch: expected %s, got %s",
					code.IssuerFingerprint, calculatedFP)
			}

			return nil
		},
	}

	dialer := &net.Dialer{Timeout: timeout}
	rawConn, err := dialer.Dial("tcp", code.Address)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to %s: %w", code.Address, err)
	}
	defer rawConn.Close()

	_ = rawConn.SetDeadline(time.Now().Add(timeout))

	tlsConn := tls.Client(rawConn, tlsConfig)
	if err := tlsConn.Handshake(); err != nil {
		return nil, fmt.Errorf("TLS handshake failed: %w", err)
	}

	state := tlsConn.ConnectionState()
	if state.NegotiatedProtocol != PairALPN {
		return nil, fmt.Errorf("server did not negotiate %s protocol", PairALPN)
	}

	exporter, err := state.ExportKeyingMaterial(ExporterLabel, nil, ExporterLength)
	if err != nil {
		return nil, fmt.Errorf("failed to export TLS keying material: %w", err)
	}

	// Compute proof
	proof := CalculateHandshakeProof(code.Secret[:], exporter, myIdentity.Fingerprint, code.IssuerFingerprint)

	req := PairRequest{
		Version:           code.Version,
		RawCode:           canonical,
		ClientNodeID:      myIdentity.NodeID,
		ClientFingerprint: myIdentity.Fingerprint,
		ClientRole:        myIdentity.Role,
		Proof:             proof,
	}

	encoder := json.NewEncoder(tlsConn)
	decoder := json.NewDecoder(tlsConn)

	if err := encoder.Encode(req); err != nil {
		return nil, fmt.Errorf("failed to send pairing request: %w", err)
	}

	var resp PairResponse
	if err := decoder.Decode(&resp); err != nil {
		return nil, fmt.Errorf("failed to read pairing response: %w", err)
	}

	if !resp.Success {
		return nil, fmt.Errorf("pairing rejected by server: %s", resp.ErrorMessage)
	}

	// Double check server fingerprint consistency
	if !SafeCompareStrings(resp.ServerFingerprint, code.IssuerFingerprint) {
		return nil, fmt.Errorf("server returned mismatched fingerprint: %s", resp.ServerFingerprint)
	}

	targetHost, _, _ := net.SplitHostPort(code.Address)

	pairedPeer := &peer.Peer{
		NodeID:      resp.ServerNodeID,
		Fingerprint: resp.ServerFingerprint,
		Role:        resp.ServerRole,
		LastAddress: targetHost,
		PairedAt:    time.Now().UTC(),
		Status:      "paired",
	}

	if err := peerStore.AddOrUpdatePeer(pairedPeer); err != nil {
		return nil, fmt.Errorf("failed to persist paired peer: %w", err)
	}

	return pairedPeer, nil
}
