package backup

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"golang.org/x/crypto/argon2"
)

const (
	encryptedMagicV1 = "RDBK1\x00"
	encryptedMagicV2 = "RDBK2\x00"

	defaultPBKDF2Iters = 200000
	minPBKDF2Iters     = 100000
	maxPBKDF2Iters     = 2000000

	defaultArgon2Time      = uint32(3)
	defaultArgon2MemoryKiB = uint32(64 * 1024) // 64 MiB
	defaultArgon2Threads   = uint8(4)
	minArgon2Time          = uint32(1)
	maxArgon2Time          = uint32(16)
	minArgon2MemoryKiB     = uint32(8 * 1024)   // 8 MiB
	maxArgon2MemoryKiB     = uint32(512 * 1024) // 512 MiB
	minArgon2Threads       = uint8(1)
	maxArgon2Threads       = uint8(16)

	saltLenBytes          = 16
	nonceLenBytes         = 12
	aesKeyLenBytes        = 32
	encryptedHeaderSizeV1 = len(encryptedMagicV1) + 4 + saltLenBytes + nonceLenBytes
	encryptedHeaderSizeV2 = len(encryptedMagicV2) + 4 + 4 + 1 + saltLenBytes + nonceLenBytes
)

// IsEncryptedArchive inspects leading magic bytes to check if payload uses RDBK1 or RDBK2 encryption.
func IsEncryptedArchive(data []byte) bool {
	return (len(data) >= len(encryptedMagicV2) && bytes.Equal(data[:len(encryptedMagicV2)], []byte(encryptedMagicV2))) ||
		(len(data) >= len(encryptedMagicV1) && bytes.Equal(data[:len(encryptedMagicV1)], []byte(encryptedMagicV1)))
}

// EncryptArchive wraps tar.gz archive bytes in AES-256-GCM using an Argon2id derived key (RDBK2 format).
func EncryptArchive(plaintext []byte, passphrase string) ([]byte, error) {
	if passphrase == "" {
		return nil, errors.New("passphrase cannot be empty for encrypted backup")
	}

	salt := make([]byte, saltLenBytes)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, fmt.Errorf("failed to generate backup salt: %w", err)
	}

	key := argon2.IDKey([]byte(passphrase), salt, defaultArgon2Time, defaultArgon2MemoryKiB, defaultArgon2Threads, aesKeyLenBytes)
	defer wipeBytes(key)

	nonce := make([]byte, nonceLenBytes)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("failed to generate GCM nonce: %w", err)
	}

	header := make([]byte, encryptedHeaderSizeV2)
	off := 0
	copy(header[off:off+len(encryptedMagicV2)], encryptedMagicV2)
	off += len(encryptedMagicV2)
	binary.BigEndian.PutUint32(header[off:off+4], defaultArgon2Time)
	off += 4
	binary.BigEndian.PutUint32(header[off:off+4], defaultArgon2MemoryKiB)
	off += 4
	header[off] = defaultArgon2Threads
	off++
	copy(header[off:off+saltLenBytes], salt)
	off += saltLenBytes
	copy(header[off:], nonce)

	return sealGCMWithHeader(key, nonce, header, plaintext)
}

// encryptArchiveV1 emits legacy RDBK1 (PBKDF2-HMAC-SHA256) format for backward-compatibility tests.
func encryptArchiveV1(plaintext []byte, passphrase string) ([]byte, error) {
	if passphrase == "" {
		return nil, errors.New("passphrase cannot be empty for encrypted backup")
	}

	salt := make([]byte, saltLenBytes)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, fmt.Errorf("failed to generate backup salt: %w", err)
	}

	key := pbkdf2HMACSHA256([]byte(passphrase), salt, defaultPBKDF2Iters, aesKeyLenBytes)
	defer wipeBytes(key)

	nonce := make([]byte, nonceLenBytes)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("failed to generate GCM nonce: %w", err)
	}

	header := make([]byte, encryptedHeaderSizeV1)
	copy(header[0:len(encryptedMagicV1)], encryptedMagicV1)
	binary.BigEndian.PutUint32(header[len(encryptedMagicV1):len(encryptedMagicV1)+4], defaultPBKDF2Iters)
	copy(header[len(encryptedMagicV1)+4:len(encryptedMagicV1)+4+saltLenBytes], salt)
	copy(header[len(encryptedMagicV1)+4+saltLenBytes:], nonce)

	return sealGCMWithHeader(key, nonce, header, plaintext)
}

func sealGCMWithHeader(key, nonce, header, plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize AES cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize GCM: %w", err)
	}

	ciphertext := gcm.Seal(nil, nonce, plaintext, header)
	out := make([]byte, len(header)+len(ciphertext))
	copy(out[:len(header)], header)
	copy(out[len(header):], ciphertext)
	return out, nil
}

// DecryptArchive authenticates and decrypts an RDBK2 (Argon2id) or legacy RDBK1 (PBKDF2) encrypted backup payload.
func DecryptArchive(blob []byte, passphrase string) ([]byte, error) {
	if !IsEncryptedArchive(blob) {
		return nil, errors.New("not an encrypted RDBK1/RDBK2 backup archive")
	}
	if passphrase == "" {
		return nil, errors.New("backup archive is encrypted; provide --passphrase or RAAH_DARO_BACKUP_PASSPHRASE")
	}

	if bytes.Equal(blob[:len(encryptedMagicV2)], []byte(encryptedMagicV2)) {
		return decryptArchiveV2(blob, passphrase)
	}
	return decryptArchiveV1(blob, passphrase)
}

func decryptArchiveV2(blob []byte, passphrase string) ([]byte, error) {
	if len(blob) < encryptedHeaderSizeV2+16 {
		return nil, errors.New("encrypted backup archive is truncated or corrupted")
	}

	header := blob[:encryptedHeaderSizeV2]
	off := len(encryptedMagicV2)
	timeCost := binary.BigEndian.Uint32(header[off : off+4])
	off += 4
	memKiB := binary.BigEndian.Uint32(header[off : off+4])
	off += 4
	threads := header[off]
	off++
	salt := header[off : off+saltLenBytes]
	off += saltLenBytes
	nonce := header[off:]
	ciphertext := blob[encryptedHeaderSizeV2:]

	if timeCost < minArgon2Time || timeCost > maxArgon2Time ||
		memKiB < minArgon2MemoryKiB || memKiB > maxArgon2MemoryKiB ||
		threads < minArgon2Threads || threads > maxArgon2Threads {
		return nil, errors.New("encrypted backup header has invalid key derivation parameters")
	}

	key := argon2.IDKey([]byte(passphrase), salt, timeCost, memKiB, threads, aesKeyLenBytes)
	defer wipeBytes(key)

	return openGCMWithHeader(key, nonce, header, ciphertext)
}

func decryptArchiveV1(blob []byte, passphrase string) ([]byte, error) {
	if len(blob) < encryptedHeaderSizeV1+16 {
		return nil, errors.New("encrypted backup archive is truncated or corrupted")
	}

	header := blob[:encryptedHeaderSizeV1]
	iters := int(binary.BigEndian.Uint32(header[len(encryptedMagicV1) : len(encryptedMagicV1)+4]))
	if iters < minPBKDF2Iters || iters > maxPBKDF2Iters {
		return nil, errors.New("encrypted backup header has invalid key derivation parameters")
	}
	salt := header[len(encryptedMagicV1)+4 : len(encryptedMagicV1)+4+saltLenBytes]
	nonce := header[len(encryptedMagicV1)+4+saltLenBytes:]
	ciphertext := blob[encryptedHeaderSizeV1:]

	key := pbkdf2HMACSHA256([]byte(passphrase), salt, iters, aesKeyLenBytes)
	defer wipeBytes(key)

	return openGCMWithHeader(key, nonce, header, ciphertext)
}

func openGCMWithHeader(key, nonce, header, ciphertext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, errors.New("failed to initialize decryption cipher")
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, errors.New("failed to initialize decryption mode")
	}

	plaintext, err := gcm.Open(nil, nonce, ciphertext, header)
	if err != nil {
		return nil, errors.New("backup decryption failed (wrong passphrase or corrupted archive)")
	}
	return plaintext, nil
}

// pbkdf2HMACSHA256 implements RFC 8018 PBKDF2 using stdlib HMAC-SHA256 (retained for legacy RDBK1 archives).
func pbkdf2HMACSHA256(password, salt []byte, iter, keyLen int) []byte {
	const hashLen = sha256.Size
	numBlocks := (keyLen + hashLen - 1) / hashLen
	dk := make([]byte, 0, numBlocks*hashLen)

	u := make([]byte, hashLen)
	t := make([]byte, hashLen)
	blockInput := make([]byte, len(salt)+4)
	copy(blockInput, salt)

	for block := 1; block <= numBlocks; block++ {
		binary.BigEndian.PutUint32(blockInput[len(salt):], uint32(block))
		mac := hmac.New(sha256.New, password)
		_, _ = mac.Write(blockInput)
		u = mac.Sum(u[:0])
		copy(t, u)

		for n := 2; n <= iter; n++ {
			mac.Reset()
			_, _ = mac.Write(u)
			u = mac.Sum(u[:0])
			for i := range t {
				t[i] ^= u[i]
			}
		}
		dk = append(dk, t...)
	}

	return dk[:keyLen]
}

func wipeBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
