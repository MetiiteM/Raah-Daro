package pairing

import (
	"crypto/rand"
	"testing"
	"time"
)

func TestManagerSuccessAndConsume(t *testing.T) {
	mgr := NewManager()

	dummyFP := "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	code, rawCode, err := GeneratePairingCode(dummyFP, "192.0.2.10:443", 10*time.Minute)
	if err != nil {
		t.Fatalf("GeneratePairingCode failed: %v", err)
	}

	mgr.Register(code, rawCode)
	if mgr.Count() != 1 {
		t.Errorf("expected 1 active code, got %d", mgr.Count())
	}

	tlsExporter := make([]byte, 32)
	_, _ = rand.Read(tlsExporter)
	clientFP := "clientfp1234567890abcdef1234567890abcdef1234567890abcdef12345678"

	proof := CalculateHandshakeProof(code.Secret[:], tlsExporter, clientFP, code.IssuerFingerprint)

	// Verify and consume
	consumed, err := mgr.VerifyAndConsume(rawCode, tlsExporter, clientFP, proof, time.Now().UTC())
	if err != nil {
		t.Fatalf("VerifyAndConsume failed: %v", err)
	}

	if consumed.IssuerFingerprint != dummyFP {
		t.Errorf("consumed code fingerprint mismatch")
	}

	// Should now be consumed (not found)
	if _, err := mgr.VerifyAndConsume(rawCode, tlsExporter, clientFP, proof, time.Now().UTC()); err != ErrCodeNotFound {
		t.Fatalf("expected ErrCodeNotFound for already-consumed code, got %v", err)
	}
}

func TestManagerMaxAttempts(t *testing.T) {
	mgr := NewManager()

	dummyFP := "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	code, rawCode, err := GeneratePairingCode(dummyFP, "192.0.2.10:443", 10*time.Minute)
	if err != nil {
		t.Fatalf("failed to generate code: %v", err)
	}

	mgr.Register(code, rawCode)

	tlsExporter := make([]byte, 32)
	badProof := make([]byte, 32) // wrong proof

	// First 4 failed attempts
	for i := 1; i <= 4; i++ {
		_, err := mgr.VerifyAndConsume(rawCode, tlsExporter, "client", badProof, time.Now().UTC())
		if err == nil {
			t.Fatalf("attempt %d should have failed", i)
		}
	}

	// 5th failed attempt must revoke the code
	_, err = mgr.VerifyAndConsume(rawCode, tlsExporter, "client", badProof, time.Now().UTC())
	if err == nil {
		t.Fatal("5th attempt should have failed and revoked")
	}

	// Code must now be gone from active manager
	if mgr.Count() != 0 {
		t.Errorf("expected code to be removed after 5 failed attempts, remaining count: %d", mgr.Count())
	}
}
