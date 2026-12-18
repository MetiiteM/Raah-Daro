package pairing

import (
	"crypto/rand"
	"testing"
)

func TestHandshakeProof(t *testing.T) {
	secret := make([]byte, 16)
	_, _ = rand.Read(secret)

	tlsExporter := make([]byte, 32)
	_, _ = rand.Read(tlsExporter)

	clientFP := "client-fingerprint-1234567890abcdef1234567890abcdef1234567890abcdef"
	serverFP := "server-fingerprint-1234567890abcdef1234567890abcdef1234567890abcdef"

	proof := CalculateHandshakeProof(secret, tlsExporter, clientFP, serverFP)
	if len(proof) == 0 {
		t.Fatal("proof should not be empty")
	}

	// Successful verification
	if err := VerifyHandshakeProof(secret, tlsExporter, clientFP, serverFP, proof); err != nil {
		t.Fatalf("expected verification to succeed, got: %v", err)
	}

	// Failure with wrong secret
	wrongSecret := make([]byte, 16)
	copy(wrongSecret, secret)
	wrongSecret[0] ^= 0xFF
	if err := VerifyHandshakeProof(wrongSecret, tlsExporter, clientFP, serverFP, proof); err == nil {
		t.Fatal("expected failure with wrong secret")
	}

	// Failure with wrong exporter (MITM simulation)
	wrongExporter := make([]byte, 32)
	copy(wrongExporter, tlsExporter)
	wrongExporter[0] ^= 0xFF
	if err := VerifyHandshakeProof(secret, wrongExporter, clientFP, serverFP, proof); err == nil {
		t.Fatal("expected failure with wrong TLS-Exporter (MITM detection)")
	}

	// Failure with mismatched client fingerprint
	if err := VerifyHandshakeProof(secret, tlsExporter, "wrong-client-fp", serverFP, proof); err == nil {
		t.Fatal("expected failure with wrong client fingerprint")
	}
}
