package backup

import (
	"bytes"
	"strings"
	"testing"
)

func TestBackupKDFArgon2idV2AndLegacyV1Compatibility(t *testing.T) {
	const pass = "TestKDFPassphrase#2026"
	payload := []byte("raah-daro-backup-plaintext-sample")

	// 1. New EncryptArchive MUST produce RDBK2 (Argon2id) and round-trip cleanly.
	v2Blob, err := EncryptArchive(payload, pass)
	if err != nil {
		t.Fatalf("EncryptArchive v2: %v", err)
	}
	if !bytes.HasPrefix(v2Blob, []byte(encryptedMagicV2)) {
		t.Fatalf("expected RDBK2 magic prefix, got %q", v2Blob[:6])
	}
	if !IsEncryptedArchive(v2Blob) {
		t.Fatal("expected IsEncryptedArchive(v2Blob) == true")
	}
	decV2, err := DecryptArchive(v2Blob, pass)
	if err != nil || !bytes.Equal(decV2, payload) {
		t.Fatalf("DecryptArchive v2 failed: err=%v eq=%v", err, bytes.Equal(decV2, payload))
	}

	// 2. Legacy RDBK1 (PBKDF2-HMAC-SHA256) archives MUST still be recognized and decrypted cleanly.
	v1Blob, err := encryptArchiveV1(payload, pass)
	if err != nil {
		t.Fatalf("encryptArchiveV1: %v", err)
	}
	if !bytes.HasPrefix(v1Blob, []byte(encryptedMagicV1)) {
		t.Fatalf("expected RDBK1 magic prefix, got %q", v1Blob[:6])
	}
	if !IsEncryptedArchive(v1Blob) {
		t.Fatal("expected IsEncryptedArchive(v1Blob) == true")
	}
	decV1, err := DecryptArchive(v1Blob, pass)
	if err != nil || !bytes.Equal(decV1, payload) {
		t.Fatalf("DecryptArchive legacy v1 failed: err=%v eq=%v", err, bytes.Equal(decV1, payload))
	}

	// 3. Malicious Argon2id header parameters (e.g. memory > 512 MiB) MUST be rejected before KDF allocation.
	badParams := append([]byte(nil), v2Blob...)
	// Overwrite memory_kib (bytes 10..14) with 2 GiB (2*1024*1024 KiB)
	badParams[10] = 0x00
	badParams[11] = 0x20
	badParams[12] = 0x00
	badParams[13] = 0x00
	if _, err := DecryptArchive(badParams, pass); err == nil || !strings.Contains(err.Error(), "invalid key derivation parameters") {
		t.Fatalf("expected invalid KDF parameter rejection for 2 GiB header, got: %v", err)
	}
}
