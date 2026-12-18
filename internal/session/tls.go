package session

import (
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"

	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
)

// ServerTLSConfig creates a TLS 1.3 config for the session listener using the default SessionALPN.
// It requires client certificates (mTLS) and verifies that the client's
// public key fingerprint is present in peerStore.
func ServerTLSConfig(myIdentity *identity.Identity, peerStore *peer.Store) (*tls.Config, error) {
	return ServerTLSConfigWithALPN(myIdentity, peerStore, []string{SessionALPN})
}

// ServerTLSConfigWithALPN creates a pinned mTLS 1.3 server config with configurable ALPN protocols.
func ServerTLSConfigWithALPN(myIdentity *identity.Identity, peerStore *peer.Store, nextProtos []string) (*tls.Config, error) {
	return buildServerTLSConfig(myIdentity, peerStore, nextProtos, tls.RequireAnyClientCert, true)
}

// ServerTLSConfigForDecoyWithALPN creates a TLS 1.3 server config for decoy-enabled WSS listeners.
// TLS 1.3 still cryptographically verifies any client CertificateVerify signature; callers MUST invoke
// VerifyAuthorizedPeer after handshake before granting tunnel access, serving decoy HTTP otherwise.
func ServerTLSConfigForDecoyWithALPN(myIdentity *identity.Identity, peerStore *peer.Store, nextProtos []string) (*tls.Config, error) {
	return buildServerTLSConfig(myIdentity, peerStore, nextProtos, tls.RequestClientCert, false)
}

func buildServerTLSConfig(myIdentity *identity.Identity, peerStore *peer.Store, nextProtos []string, clientAuth tls.ClientAuthType, verifyInTLS bool) (*tls.Config, error) {
	cert, err := tls.X509KeyPair(myIdentity.CertificatePEM, myIdentity.PrivateKeyPEM)
	if err != nil {
		return nil, fmt.Errorf("failed to load server certificate: %w", err)
	}
	if len(nextProtos) == 0 {
		nextProtos = []string{SessionALPN}
	}

	cfg := &tls.Config{
		Certificates: []tls.Certificate{cert},
		ClientAuth:   clientAuth,
		MinVersion:   tls.VersionTLS13,
		NextProtos:   nextProtos,
	}
	if verifyInTLS {
		cfg.VerifyPeerCertificate = func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return errors.New("client provided no certificates")
			}
			cert, err := x509.ParseCertificate(rawCerts[0])
			if err != nil {
				return fmt.Errorf("failed to parse client certificate: %w", err)
			}
			return verifyPeerCertSPKI(cert, peerStore)
		}
	}
	return cfg, nil
}

// VerifyAuthorizedPeer enforces pinned Ed25519 SPKI peer verification after TLS handshake completes
// (used by decoy-mode listeners so non-tunnel probers receive decoy HTTP instead of TLS alerts).
func VerifyAuthorizedPeer(conn *tls.Conn, peerStore *peer.Store) error {
	if conn == nil {
		return errors.New("nil TLS connection")
	}
	cs := conn.ConnectionState()
	if !cs.HandshakeComplete {
		return errors.New("TLS handshake incomplete")
	}
	if cs.Version < tls.VersionTLS13 {
		return errors.New("TLS 1.3 required")
	}
	if len(cs.PeerCertificates) == 0 {
		return errors.New("client provided no certificates")
	}
	return verifyPeerCertSPKI(cs.PeerCertificates[0], peerStore)
}

func verifyPeerCertSPKI(cert *x509.Certificate, peerStore *peer.Store) error {
	pubKey, ok := cert.PublicKey.(ed25519.PublicKey)
	if !ok {
		return errors.New("client public key is not ed25519")
	}
	fp, _, _, err := identity.CalculateFingerprint(pubKey)
	if err != nil {
		return err
	}
	p, ok := peerStore.FindByFingerprint(fp)
	if !ok || p.Status == "revoked" {
		return fmt.Errorf("unauthorized client certificate fingerprint: %s", fp)
	}
	return nil
}

// ClientTLSConfig creates a TLS 1.3 config for the dialing peer using the default SessionALPN.
// It presents the local certificate and strictly validates the server certificate
// against pinned peers in peerStore.
func ClientTLSConfig(myIdentity *identity.Identity, peerStore *peer.Store, expectedFingerprint string) (*tls.Config, error) {
	return ClientTLSConfigWithOptions(myIdentity, peerStore, expectedFingerprint, []string{SessionALPN}, "")
}

// ClientTLSConfigWithALPN creates a pinned mTLS 1.3 client config with configurable ALPN protocols.
func ClientTLSConfigWithALPN(myIdentity *identity.Identity, peerStore *peer.Store, expectedFingerprint string, nextProtos []string) (*tls.Config, error) {
	return ClientTLSConfigWithOptions(myIdentity, peerStore, expectedFingerprint, nextProtos, "")
}

// VerifyPinnedServerCerts enforces pinned Ed25519 SPKI verification (and optional fingerprint match)
// against peerStore for raw server DER certificates presented during TLS 1.3 handshake.
func VerifyPinnedServerCerts(rawCerts [][]byte, peerStore *peer.Store, expectedFingerprint string) error {
	if peerStore == nil {
		return errors.New("peer store cannot be nil")
	}
	if len(rawCerts) == 0 {
		return errors.New("server provided no certificates")
	}

	cert, err := x509.ParseCertificate(rawCerts[0])
	if err != nil {
		return fmt.Errorf("failed to parse server certificate: %w", err)
	}

	pubKey, ok := cert.PublicKey.(ed25519.PublicKey)
	if !ok {
		return errors.New("server public key is not ed25519")
	}

	fp, _, _, err := identity.CalculateFingerprint(pubKey)
	if err != nil {
		return err
	}

	if expectedFingerprint != "" && fp != expectedFingerprint {
		return fmt.Errorf("server certificate fingerprint mismatch: expected %s, got %s", expectedFingerprint, fp)
	}

	p, ok := peerStore.FindByFingerprint(fp)
	if !ok || p.Status == "revoked" {
		return fmt.Errorf("unauthorized server certificate fingerprint: %s", fp)
	}

	return nil
}

// ClientTLSConfigWithOptions creates a pinned mTLS 1.3 client config supporting custom ALPN and camouflage SNI.
func ClientTLSConfigWithOptions(myIdentity *identity.Identity, peerStore *peer.Store, expectedFingerprint string, nextProtos []string, serverName string) (*tls.Config, error) {
	cert, err := tls.X509KeyPair(myIdentity.CertificatePEM, myIdentity.PrivateKeyPEM)
	if err != nil {
		return nil, fmt.Errorf("failed to load client certificate: %w", err)
	}
	if len(nextProtos) == 0 {
		nextProtos = []string{SessionALPN}
	}

	return &tls.Config{
		Certificates:       []tls.Certificate{cert},
		ServerName:         serverName,
		MinVersion:         tls.VersionTLS13,
		NextProtos:         nextProtos,
		InsecureSkipVerify: true, // We strictly pin fingerprints, bypass public CA
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			return VerifyPinnedServerCerts(rawCerts, peerStore, expectedFingerprint)
		},
	}, nil
}
