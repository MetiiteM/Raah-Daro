package store

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"raah-daro/internal/identity"
)

const (
	NodeConfigVersion = 1
	NodeFileName      = "node.json"
	KeyFileName       = "key.pem"
	CertFileName      = "cert.pem"
)

// NodeMetadata is stored inside node.json
type NodeMetadata struct {
	Version     int       `json:"version"`
	NodeID      string    `json:"node_id"`
	Fingerprint string    `json:"fingerprint"`
	Role        string    `json:"role"`
	CreatedAt   time.Time `json:"created_at"`
}

// SaveIdentity persists the identity to the given directory:
// - directory permissions: 0700
// - key.pem permissions: 0600 (owner read/write only)
// - cert.pem permissions: 0644 (owner rw, others r)
// - node.json permissions: 0600 (owner rw)
func SaveIdentity(baseDir string, id *identity.Identity, overwrite bool) error {
	if baseDir == "" {
		return errors.New("base directory cannot be empty")
	}

	if err := os.MkdirAll(baseDir, 0700); err != nil {
		return fmt.Errorf("failed to create config directory %s: %w", baseDir, err)
	}

	keyPath := filepath.Join(baseDir, KeyFileName)
	certPath := filepath.Join(baseDir, CertFileName)
	nodePath := filepath.Join(baseDir, NodeFileName)

	if !overwrite {
		if _, err := os.Stat(nodePath); err == nil {
			return fmt.Errorf("identity already exists in %s (use overwrite flag to replace)", baseDir)
		}
	}

	// 1. Write private key (0600)
	if err := os.WriteFile(keyPath, id.PrivateKeyPEM, 0600); err != nil {
		return fmt.Errorf("failed to write private key to %s: %w", keyPath, err)
	}
	_ = os.Chmod(keyPath, 0600) // Ensure chmod even on platforms where WriteFile permissions vary

	// 2. Write certificate (0644)
	if err := os.WriteFile(certPath, id.CertificatePEM, 0644); err != nil {
		return fmt.Errorf("failed to write certificate to %s: %w", certPath, err)
	}

	// 3. Write node.json (0600)
	meta := NodeMetadata{
		Version:     NodeConfigVersion,
		NodeID:      id.NodeID,
		Fingerprint: id.Fingerprint,
		Role:        id.Role,
		CreatedAt:   id.CreatedAt,
	}

	metaBytes, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to serialize node metadata: %w", err)
	}

	if err := os.WriteFile(nodePath, metaBytes, 0600); err != nil {
		return fmt.Errorf("failed to write node metadata to %s: %w", nodePath, err)
	}
	_ = os.Chmod(nodePath, 0600)

	return nil
}

// LoadIdentity loads and verifies identity files from disk.
func LoadIdentity(baseDir string) (*identity.Identity, error) {
	nodePath := filepath.Join(baseDir, NodeFileName)
	keyPath := filepath.Join(baseDir, KeyFileName)
	certPath := filepath.Join(baseDir, CertFileName)

	// Read metadata
	metaBytes, err := os.ReadFile(nodePath)
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", nodePath, err)
	}

	var meta NodeMetadata
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		return nil, fmt.Errorf("failed to parse %s: %w", nodePath, err)
	}

	// Verify private key file permissions (refuse group/world-readable keys on Unix)
	if err := identity.CheckPrivateKeyFilePermissions(keyPath); err != nil {
		return nil, fmt.Errorf("refusing to load %s: %w", keyPath, err)
	}

	// Read private key
	keyBytes, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", keyPath, err)
	}

	privKey, err := identity.ParsePrivateKeyPEM(keyBytes)
	if err != nil {
		return nil, fmt.Errorf("invalid private key in %s: %w", keyPath, err)
	}

	// Read certificate
	certBytes, err := os.ReadFile(certPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", certPath, err)
	}

	cert, certDER, err := identity.ParseCertificatePEM(certBytes)
	if err != nil {
		return nil, fmt.Errorf("invalid certificate in %s: %w", certPath, err)
	}

	// Validate consistency
	pubKey, ok := cert.PublicKey.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("certificate public key is not ed25519")
	}

	calculatedFP, calculatedNodeID, _, err := identity.CalculateFingerprint(pubKey)
	if err != nil {
		return nil, fmt.Errorf("failed to compute fingerprint from loaded key: %w", err)
	}

	if calculatedFP != meta.Fingerprint {
		return nil, fmt.Errorf("fingerprint mismatch in stored identity: file says %s, key calculates %s",
			meta.Fingerprint, calculatedFP)
	}

	if calculatedNodeID != meta.NodeID {
		return nil, fmt.Errorf("node_id mismatch in stored identity: file says %s, key calculates %s",
			meta.NodeID, calculatedNodeID)
	}

	return &identity.Identity{
		NodeID:         meta.NodeID,
		Fingerprint:    meta.Fingerprint,
		Role:           meta.Role,
		CreatedAt:      meta.CreatedAt,
		PrivateKey:     privKey,
		PublicKey:      pubKey,
		CertificateDER: certDER,
		CertificatePEM: certBytes,
		PrivateKeyPEM:  keyBytes,
	}, nil
}

// Exists checks if identity files exist in the specified directory.
func Exists(baseDir string) bool {
	nodePath := filepath.Join(baseDir, NodeFileName)
	keyPath := filepath.Join(baseDir, KeyFileName)
	certPath := filepath.Join(baseDir, CertFileName)

	if _, err := os.Stat(nodePath); err != nil {
		return false
	}
	if _, err := os.Stat(keyPath); err != nil {
		return false
	}
	if _, err := os.Stat(certPath); err != nil {
		return false
	}
	return true
}
