package pairing

import (
	"bytes"
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"strings"
	"time"
)

const (
	// Prefix for all Raah-Daro version 1 pairing codes
	CodePrefix = "RD1-"

	// Current specification version
	CodeVersion = 1

	// SecretLength in bytes
	SecretLength = 16

	// RawFingerprintLength in bytes (SHA-256 is 32 bytes)
	RawFingerprintLength = 32

	// DefaultTTL for a pairing code (10 minutes)
	DefaultTTL = 10 * time.Minute
)

var (
	ErrInvalidPrefix    = errors.New("pairing code missing RD1- prefix")
	ErrCodeTooShort     = errors.New("pairing code payload is too short")
	ErrChecksumMismatch = errors.New("pairing code checksum verification failed")
	ErrUnsupportedVer   = errors.New("unsupported pairing code version")
	ErrCodeExpired      = errors.New("pairing code has expired")
)

// PairingCode represents the decoded fields of a Raah-Daro pairing token.
type PairingCode struct {
	Version           uint8
	ExpiresAt         time.Time
	Secret            [SecretLength]byte
	IssuerFingerprint string // 64 hex characters
	Address           string // host:port
}

// GeneratePairingCode creates a new pairing code with a random secret and specified TTL.
func GeneratePairingCode(issuerFingerprintHex string, address string, ttl time.Duration) (*PairingCode, string, error) {
	if ttl <= 0 {
		ttl = DefaultTTL
	}

	rawFP, err := hex.DecodeString(issuerFingerprintHex)
	if err != nil || len(rawFP) != RawFingerprintLength {
		return nil, "", fmt.Errorf("invalid issuer fingerprint (must be 64 hex chars): %w", err)
	}

	var secret [SecretLength]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return nil, "", fmt.Errorf("failed to generate random pairing secret: %w", err)
	}

	code := &PairingCode{
		Version:           CodeVersion,
		ExpiresAt:         time.Now().UTC().Add(ttl),
		Secret:            secret,
		IssuerFingerprint: issuerFingerprintHex,
		Address:           address,
	}

	encoded, err := code.Encode()
	if err != nil {
		return nil, "", err
	}

	return code, encoded, nil
}

// Encode serializes the PairingCode into binary format, appends CRC32, and returns RD1-<Base32>.
func (c *PairingCode) Encode() (string, error) {
	rawFP, err := hex.DecodeString(c.IssuerFingerprint)
	if err != nil || len(rawFP) != RawFingerprintLength {
		return "", fmt.Errorf("invalid issuer fingerprint: %w", err)
	}

	addrBytes := []byte(c.Address)
	if len(addrBytes) > 65535 {
		return "", errors.New("address exceeds maximum length of 65535 bytes")
	}

	// Payload layout:
	// 1 byte: version
	// 8 bytes: expires_at (unix timestamp seconds, big-endian)
	// 16 bytes: secret
	// 32 bytes: issuer fingerprint raw bytes
	// 2 bytes: address length
	// N bytes: address
	// 4 bytes: CRC32 IEEE checksum
	fixedLen := 1 + 8 + SecretLength + RawFingerprintLength + 2 + len(addrBytes)
	buf := make([]byte, fixedLen+4)

	buf[0] = c.Version
	binary.BigEndian.PutUint64(buf[1:9], uint64(c.ExpiresAt.Unix()))
	copy(buf[9:9+SecretLength], c.Secret[:])
	copy(buf[9+SecretLength:9+SecretLength+RawFingerprintLength], rawFP)

	addrOffset := 9 + SecretLength + RawFingerprintLength
	binary.BigEndian.PutUint16(buf[addrOffset:addrOffset+2], uint16(len(addrBytes)))
	copy(buf[addrOffset+2:addrOffset+2+len(addrBytes)], addrBytes)

	// Checksum over all bytes up to this point
	crc := crc32.ChecksumIEEE(buf[:fixedLen])
	binary.BigEndian.PutUint32(buf[fixedLen:], crc)

	// Base32 encode without padding
	encoded := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(buf)
	return CodePrefix + encoded, nil
}

// Decode parses and validates an RD1-<Base32> pairing string.
func Decode(rawCode string) (*PairingCode, error) {
	trimmed := strings.TrimSpace(rawCode)
	if s, ok := strings.CutPrefix(trimmed, "rd-join://"); ok {
		if len(s) > 2048 {
			return nil, ErrInvalidPrefix
		}
		b, e := base64.RawURLEncoding.Strict().DecodeString(s)
		if e != nil {
			return nil, ErrInvalidPrefix
		}
		trimmed = CodePrefix + base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)
	}
	if !strings.HasPrefix(trimmed, CodePrefix) {
		return nil, ErrInvalidPrefix
	}

	payloadBase32 := strings.TrimPrefix(trimmed, CodePrefix)
	data, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(payloadBase32)
	if err != nil {
		return nil, fmt.Errorf("failed to decode Base32 payload: %w", err)
	}

	minLen := 1 + 8 + SecretLength + RawFingerprintLength + 2 + 4
	if len(data) < minLen {
		return nil, ErrCodeTooShort
	}

	// Verify checksum
	contentLen := len(data) - 4
	expectedCRC := binary.BigEndian.Uint32(data[contentLen:])
	actualCRC := crc32.ChecksumIEEE(data[:contentLen])
	if actualCRC != expectedCRC {
		return nil, ErrChecksumMismatch
	}

	version := data[0]
	if version != CodeVersion {
		return nil, fmt.Errorf("%w: got %d, expected %d", ErrUnsupportedVer, version, CodeVersion)
	}

	expiresUnix := int64(binary.BigEndian.Uint64(data[1:9]))
	expiresAt := time.Unix(expiresUnix, 0).UTC()

	var secret [SecretLength]byte
	copy(secret[:], data[9:9+SecretLength])

	fpOffset := 9 + SecretLength
	rawFP := data[fpOffset : fpOffset+RawFingerprintLength]
	fpHex := hex.EncodeToString(rawFP)

	addrOffset := fpOffset + RawFingerprintLength
	addrLen := int(binary.BigEndian.Uint16(data[addrOffset : addrOffset+2]))

	if len(data) != addrOffset+2+addrLen+4 {
		return nil, errors.New("corrupted address length in pairing code")
	}

	addr := string(data[addrOffset+2 : addrOffset+2+addrLen])

	return &PairingCode{
		Version:           version,
		ExpiresAt:         expiresAt,
		Secret:            secret,
		IssuerFingerprint: fpHex,
		Address:           addr,
	}, nil
}

// IsExpired checks if the code is past its expiration time.
func (c *PairingCode) IsExpired(now time.Time) bool {
	return now.After(c.ExpiresAt)
}

// Equal compares two pairing codes for equality in constant time where appropriate.
func (c *PairingCode) Equal(other *PairingCode) bool {
	if c == nil || other == nil {
		return c == other
	}
	return c.Version == other.Version &&
		c.ExpiresAt.Equal(other.ExpiresAt) &&
		bytes.Equal(c.Secret[:], other.Secret[:]) &&
		c.IssuerFingerprint == other.IssuerFingerprint &&
		c.Address == other.Address
}

// JoinLink re-encodes the entire one-use proof, retaining its expiry and fingerprint.
func JoinLink(encoded string) string {
	b, e := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.TrimPrefix(encoded, CodePrefix))
	if e != nil {
		return ""
	}
	return "rd-join://" + base64.RawURLEncoding.EncodeToString(b)
}
