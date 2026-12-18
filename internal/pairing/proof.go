package pairing

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
)

// ProofLabel defines the domain separation tag for Raah-Daro pairing proof
const ProofLabel = "RD-PAIR-v1"

// CalculateHandshakeProof computes:
// HMAC-SHA256(secret, "RD-PAIR-v1" || TLS-Exporter || clientFP || serverFP)
// This strictly binds the pairing secret to the physical TLS 1.3 session,
// preventing Replay and Man-In-The-Middle (MITM) attacks.
func CalculateHandshakeProof(secret []byte, tlsExporter []byte, clientFP string, serverFP string) []byte {
	h := hmac.New(sha256.New, secret)
	h.Write([]byte(ProofLabel))
	h.Write(tlsExporter)
	h.Write([]byte(clientFP))
	h.Write([]byte(serverFP))
	return h.Sum(nil)
}

// VerifyHandshakeProof verifies the incoming pairing proof in constant time.
func VerifyHandshakeProof(secret []byte, tlsExporter []byte, clientFP string, serverFP string, proof []byte) error {
	if len(proof) != sha256.Size {
		return errors.New("invalid handshake proof size")
	}

	expected := CalculateHandshakeProof(secret, tlsExporter, clientFP, serverFP)
	if subtle.ConstantTimeCompare(expected, proof) != 1 {
		return errors.New("handshake proof verification failed")
	}

	return nil
}
