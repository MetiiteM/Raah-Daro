package pairing

import (
	"strings"
	"testing"
	"time"
)

func TestGenerateAndDecodePairingCode(t *testing.T) {
	dummyFP := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	addr := "203.0.113.10:8443"
	ttl := 15 * time.Minute

	code, encoded, err := GeneratePairingCode(dummyFP, addr, ttl)
	if err != nil {
		t.Fatalf("GeneratePairingCode failed: %v", err)
	}

	if !strings.HasPrefix(encoded, CodePrefix) {
		t.Fatalf("expected code to start with %s, got %s", CodePrefix, encoded)
	}

	// Decode back
	decoded, err := Decode(encoded)
	if err != nil {
		t.Fatalf("Decode failed: %v", err)
	}

	if decoded.Version != code.Version {
		t.Errorf("version mismatch: %d vs %d", decoded.Version, code.Version)
	}

	if decoded.IssuerFingerprint != dummyFP {
		t.Errorf("fingerprint mismatch: %s vs %s", decoded.IssuerFingerprint, dummyFP)
	}

	if decoded.Address != addr {
		t.Errorf("address mismatch: %s vs %s", decoded.Address, addr)
	}

	if decoded.Secret != code.Secret {
		t.Errorf("secret mismatch")
	}

	// Compare expiry rounded to seconds
	if decoded.ExpiresAt.Unix() != code.ExpiresAt.Unix() {
		t.Errorf("expiry mismatch: %v vs %v", decoded.ExpiresAt, code.ExpiresAt)
	}
}

func TestTamperingDetection(t *testing.T) {
	dummyFP := "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	_, encoded, err := GeneratePairingCode(dummyFP, "192.0.2.10:443", 5*time.Minute)
	if err != nil {
		t.Fatalf("failed to generate code: %v", err)
	}

	// Tamper with one character in the middle
	raw := []rune(encoded)
	if raw[len(raw)-2] == 'A' {
		raw[len(raw)-2] = 'B'
	} else {
		raw[len(raw)-2] = 'A'
	}
	tampered := string(raw)

	_, err = Decode(tampered)
	if err == nil {
		t.Fatal("expected Decode to fail on tampered code, but succeeded")
	}
}

func TestInvalidPrefix(t *testing.T) {
	_, err := Decode("INVALID-CODE-STRING")
	if err != ErrInvalidPrefix {
		t.Fatalf("expected ErrInvalidPrefix, got %v", err)
	}
}

func TestExpiryCheck(t *testing.T) {
	dummyFP := "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	code, _, err := GeneratePairingCode(dummyFP, "192.0.2.10:443", 2*time.Second)
	if err != nil {
		t.Fatalf("failed to generate code: %v", err)
	}

	now := time.Now().UTC()
	if code.IsExpired(now) {
		t.Fatal("code should not be expired immediately")
	}

	// Simulate future time
	future := now.Add(5 * time.Second)
	if !code.IsExpired(future) {
		t.Fatal("code should be expired in the future")
	}
}
