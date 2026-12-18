package identity

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"testing"
)

func TestGenerateIdentity(t *testing.T) {
	id, err := GenerateIdentity("primary")
	if err != nil {
		t.Fatalf("GenerateIdentity failed: %v", err)
	}

	if id.Role != "primary" {
		t.Errorf("expected role primary, got %s", id.Role)
	}

	if len(id.Fingerprint) != 64 {
		t.Errorf("expected fingerprint length 64 hex chars, got %d", len(id.Fingerprint))
	}

	if len(id.NodeID) != 32 {
		t.Errorf("expected node_id length 32 hex chars, got %d", len(id.NodeID))
	}

	// Verify that node_id is the first 16 bytes (32 hex characters) of the fingerprint
	if id.Fingerprint[:32] != id.NodeID {
		t.Errorf("node_id should match the first 32 hex characters of fingerprint: fp=%s, node_id=%s",
			id.Fingerprint, id.NodeID)
	}

	// Verify PEM round-trip for private key
	parsedPriv, err := ParsePrivateKeyPEM(id.PrivateKeyPEM)
	if err != nil {
		t.Fatalf("ParsePrivateKeyPEM failed: %v", err)
	}

	if !bytes.Equal(id.PrivateKey, parsedPriv) {
		t.Errorf("parsed private key does not match original")
	}

	// Verify PEM round-trip for certificate
	cert, _, err := ParseCertificatePEM(id.CertificatePEM)
	if err != nil {
		t.Fatalf("ParseCertificatePEM failed: %v", err)
	}

	certPub, ok := cert.PublicKey.(ed25519.PublicKey)
	if !ok {
		t.Fatalf("certificate public key is not ed25519")
	}

	if !bytes.Equal(id.PublicKey, certPub) {
		t.Errorf("certificate public key does not match original public key")
	}

	// Verify calculated fingerprint matches certificate public key
	fp2, nodeID2, _, err := CalculateFingerprint(certPub)
	if err != nil {
		t.Fatalf("CalculateFingerprint failed on cert public key: %v", err)
	}

	if fp2 != id.Fingerprint {
		t.Errorf("fingerprint mismatch: %s vs %s", fp2, id.Fingerprint)
	}

	if nodeID2 != id.NodeID {
		t.Errorf("node_id mismatch: %s vs %s", nodeID2, id.NodeID)
	}
}

func TestFingerprintCalculation(t *testing.T) {
	// Predefined key to check deterministic output
	seed := make([]byte, 32)
	for i := range seed {
		seed[i] = byte(i)
	}
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)

	fp1, nodeID1, spki, err := CalculateFingerprint(pub)
	if err != nil {
		t.Fatalf("CalculateFingerprint error: %v", err)
	}

	if len(spki) == 0 {
		t.Fatal("expected non-empty SPKI bytes")
	}

	// Verify hex decoding works
	fpBytes, err := hex.DecodeString(fp1)
	if err != nil {
		t.Fatalf("invalid hex fingerprint: %v", err)
	}
	if len(fpBytes) != 32 {
		t.Errorf("expected 32 bytes for SHA-256 fingerprint, got %d", len(fpBytes))
	}

	nodeIDBytes, err := hex.DecodeString(nodeID1)
	if err != nil {
		t.Fatalf("invalid hex node_id: %v", err)
	}
	if len(nodeIDBytes) != 16 {
		t.Errorf("expected 16 bytes for node_id, got %d", len(nodeIDBytes))
	}
}
