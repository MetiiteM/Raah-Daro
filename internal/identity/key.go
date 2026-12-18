package identity

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"runtime"
	"time"
)

// Identity represents the cryptographic identity of a Raah-Daro node.
type Identity struct {
	NodeID         string             `json:"node_id"`
	Fingerprint    string             `json:"fingerprint"`
	Role           string             `json:"role"`
	CreatedAt      time.Time          `json:"created_at"`
	PrivateKey     ed25519.PrivateKey `json:"-"`
	PublicKey      ed25519.PublicKey  `json:"-"`
	CertificateDER []byte             `json:"-"`
	CertificatePEM []byte             `json:"-"`
	PrivateKeyPEM  []byte             `json:"-"`
}

// CalculateFingerprint calculates SHA-256 of SubjectPublicKeyInfo (SPKI)
// as specified in the master plan:
// - fingerprint = SHA-256(SubjectPublicKeyInfo) in 64 hex chars
// - node_id = first 16 bytes of the fingerprint in 32 hex chars
func CalculateFingerprint(pub ed25519.PublicKey) (fingerprint string, nodeID string, spki []byte, err error) {
	spki, err = x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return "", "", nil, fmt.Errorf("failed to marshal public key to SPKI: %w", err)
	}

	hash := sha256.Sum256(spki)
	fingerprint = hex.EncodeToString(hash[:])
	nodeID = hex.EncodeToString(hash[:16])
	return fingerprint, nodeID, spki, nil
}

// GenerateIdentity generates a brand new Ed25519 keypair and creates a self-signed
// X.509 certificate for mutual TLS (mTLS) with pinned fingerprints.
func GenerateIdentity(role string) (*Identity, error) {
	if role == "" {
		role = "secondary"
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("failed to generate ed25519 key: %w", err)
	}

	fingerprint, nodeID, _, err := CalculateFingerprint(pub)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	certDER, err := createSelfSignedCert(nodeID, pub, priv, now)
	if err != nil {
		return nil, fmt.Errorf("failed to create self-signed certificate: %w", err)
	}

	certPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: certDER,
	})

	pkcs8Priv, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal private key to PKCS#8: %w", err)
	}

	privPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: pkcs8Priv,
	})

	return &Identity{
		NodeID:         nodeID,
		Fingerprint:    fingerprint,
		Role:           role,
		CreatedAt:      now,
		PrivateKey:     priv,
		PublicKey:      pub,
		CertificateDER: certDER,
		CertificatePEM: certPEM,
		PrivateKeyPEM:  privPEM,
	}, nil
}

// CheckPrivateKeyFilePermissions verifies on Unix systems that a private key file is a
// regular file with no group or world access bits (perm & 0077 == 0, e.g. 0600 or 0400).
func CheckPrivateKeyFilePermissions(path string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("private key %s is not a regular file", path)
	}
	if perm := info.Mode().Perm(); perm&0077 != 0 {
		return fmt.Errorf("private key %s has unsafe permissions %04o (must be 0600; run chmod 600 %s)", path, perm, path)
	}
	return nil
}

// ParsePrivateKeyPEM parses an Ed25519 private key from PEM bytes (PKCS#8).
func ParsePrivateKeyPEM(pemBytes []byte) (ed25519.PrivateKey, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, errors.New("failed to parse PEM block containing private key")
	}

	rawKey, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("failed to parse PKCS#8 private key: %w", err)
	}

	privKey, ok := rawKey.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("key is not an ed25519 private key")
	}

	return privKey, nil
}

// ParseCertificatePEM parses an X.509 certificate from PEM bytes and returns DER and x509.Certificate.
func ParseCertificatePEM(pemBytes []byte) (*x509.Certificate, []byte, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, nil, errors.New("failed to parse PEM block containing certificate")
	}

	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to parse x509 certificate: %w", err)
	}

	return cert, block.Bytes, nil
}

func createSelfSignedCert(nodeID string, pub ed25519.PublicKey, priv ed25519.PrivateKey, now time.Time) ([]byte, error) {
	serialNumberLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serialNumber, err := rand.Int(rand.Reader, serialNumberLimit)
	if err != nil {
		return nil, fmt.Errorf("failed to generate serial number: %w", err)
	}

	template := x509.Certificate{
		SerialNumber: serialNumber,
		Subject: pkix.Name{
			CommonName:   "raah-daro-" + nodeID,
			Organization: []string{"Raah-Daro Network"},
		},
		NotBefore:             now.Add(-1 * time.Hour),            // tolerance for slight clock skew
		NotAfter:              now.Add(10 * 365 * 24 * time.Hour), // 10 years validity
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		IsCA:                  false,
	}

	certDER, err := x509.CreateCertificate(rand.Reader, &template, &template, pub, priv)
	if err != nil {
		return nil, fmt.Errorf("failed to create certificate: %w", err)
	}

	return certDER, nil
}
