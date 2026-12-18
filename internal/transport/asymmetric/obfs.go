package asymmetric

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"golang.org/x/crypto/chacha20"
)

const (
	// DefaultPadMax bounds random padding bytes added per obfuscated packet when PadMax is unset.
	DefaultPadMax = 32

	// MaxPadMax is the protocol ceiling encoded by the 1-byte pad length field.
	MaxPadMax = 255

	obfsNonceSize  = chacha20.NonceSize // 12 bytes
	obfsHeaderSize = 3                  // 1-byte padLen + 2-byte big-endian payloadLen
	maxPlainLen    = 65535
)

// Obfuscator applies pure Go ChaCha20 encryption plus bounded random padding
// to inner asymmetric tunnel frames so packets carry high entropy and jittered lengths.
type Obfuscator struct {
	key    [chacha20.KeySize]byte
	padMax int
}

// NewObfuscator constructs an Obfuscator from a non-empty ObfsKey string (hashed via SHA-256)
// and a PadMax bound (defaulting to DefaultPadMax and capped at MaxPadMax).
func NewObfuscator(obfsKey string, padMax int) (*Obfuscator, error) {
	if obfsKey == "" {
		return nil, errors.New("obfs_key cannot be empty")
	}
	if padMax <= 0 {
		padMax = DefaultPadMax
	} else if padMax > MaxPadMax {
		padMax = MaxPadMax
	}
	return &Obfuscator{
		key:    sha256.Sum256([]byte(obfsKey)),
		padMax: padMax,
	}, nil
}

// PadMax returns the effective maximum random padding length in bytes.
func (o *Obfuscator) PadMax() int {
	return o.padMax
}

// Seal prepends a fresh 12-byte random nonce and encrypts
// [1-byte padLen || padLen random bytes || 2-byte big-endian len(plain) || plain]
// using ChaCha20, returning [nonce || ciphertext].
func (o *Obfuscator) Seal(plain []byte) ([]byte, error) {
	return o.SealInto(nil, plain)
}

// SealInto writes the sealed [nonce || ciphertext] frame directly into dst when cap(dst)
// is sufficient, eliminating per-packet heap allocations on the transmit hot path.
func (o *Obfuscator) SealInto(dst, plain []byte) ([]byte, error) {
	if len(plain) > maxPlainLen {
		return nil, fmt.Errorf("obfs payload length %d exceeds max %d", len(plain), maxPlainLen)
	}

	padLen := 0
	if o.padMax > 0 {
		var padSample [1]byte
		if _, err := io.ReadFull(rand.Reader, padSample[:]); err != nil {
			return nil, fmt.Errorf("failed to sample padding length: %w", err)
		}
		padLen = int(padSample[0]) % (o.padMax + 1)
	}

	total := obfsNonceSize + 1 + padLen + 2 + len(plain)
	var wire []byte
	if cap(dst) >= total {
		wire = dst[:total]
	} else {
		wire = make([]byte, total)
	}

	nonce := wire[:obfsNonceSize]
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("failed to generate ChaCha20 nonce: %w", err)
	}

	body := wire[obfsNonceSize:]
	body[0] = byte(padLen)
	if padLen > 0 {
		if _, err := io.ReadFull(rand.Reader, body[1:1+padLen]); err != nil {
			return nil, fmt.Errorf("failed to generate random padding: %w", err)
		}
	}
	binary.BigEndian.PutUint16(body[1+padLen:1+padLen+2], uint16(len(plain)))
	copy(body[1+padLen+2:], plain)

	cipher, err := chacha20.NewUnauthenticatedCipher(o.key[:], nonce)
	if err != nil {
		return nil, err
	}
	cipher.XORKeyStream(body, body)
	return wire, nil
}

// Open decrypts [nonce || ciphertext], validates frame/padding lengths strictly,
// strips the random padding, and returns the original plaintext slice.
func (o *Obfuscator) Open(wire []byte) ([]byte, error) {
	if len(wire) < obfsNonceSize+obfsHeaderSize {
		return nil, errors.New("malformed obfs frame: too short")
	}

	nonce := wire[:obfsNonceSize]
	cipher, err := chacha20.NewUnauthenticatedCipher(o.key[:], nonce)
	if err != nil {
		return nil, err
	}

	plainBuf := make([]byte, len(wire)-obfsNonceSize)
	cipher.XORKeyStream(plainBuf, wire[obfsNonceSize:])

	padLen := int(plainBuf[0])
	hdrEnd := 1 + padLen + 2
	if hdrEnd > len(plainBuf) {
		return nil, errors.New("malformed obfs frame: invalid padding length")
	}

	payloadLen := int(binary.BigEndian.Uint16(plainBuf[1+padLen : hdrEnd]))
	if hdrEnd+payloadLen != len(plainBuf) {
		return nil, errors.New("malformed obfs frame: length mismatch")
	}

	out := make([]byte, payloadLen)
	copy(out, plainBuf[hdrEnd:])
	return out, nil
}
