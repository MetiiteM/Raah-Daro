package pairing

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	// MaxAllowedFailedAttempts before permanently invalidating a pairing code
	MaxAllowedFailedAttempts = 5
)

var (
	ErrCodeNotFound      = errors.New("pairing code not found or already consumed")
	ErrMaxAttemptsExceed = errors.New("pairing code invalidated due to exceeding maximum failed attempts")
	ErrCodeAlreadyUsed   = errors.New("pairing code has already been used")
)

type activeEntry struct {
	code           *PairingCode
	rawCode        string
	failedAttempts int
	used           bool
}

// Manager manages active pairing codes, enforces rate-limiting / failed attempt thresholds,
// and invalidates consumed or expired codes.
type Manager struct {
	mu    sync.RWMutex
	codes map[string]*activeEntry // keyed by raw pairing code string
}

// NewManager creates a new thread-safe pairing manager.
func NewManager() *Manager {
	return &Manager{
		codes: make(map[string]*activeEntry),
	}
}

// Register registers a newly generated pairing code and returns its encoded string.
func (m *Manager) Register(code *PairingCode, rawCode string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.codes[rawCode] = &activeEntry{
		code:           code,
		rawCode:        rawCode,
		failedAttempts: 0,
		used:           false,
	}
}

// VerifyAndConsume checks the proof against the registered code.
// If proof fails, increments failed attempts. If attempts reach 5, removes code permanently.
// If proof succeeds, consumes code and marks it as used.
func (m *Manager) VerifyAndConsume(rawCode string, tlsExporter []byte, clientFP string, proof []byte, now time.Time) (*PairingCode, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	entry, exists := m.codes[rawCode]
	if !exists {
		return nil, ErrCodeNotFound
	}

	if entry.used {
		delete(m.codes, rawCode)
		return nil, ErrCodeAlreadyUsed
	}

	if entry.failedAttempts >= MaxAllowedFailedAttempts {
		delete(m.codes, rawCode)
		return nil, ErrMaxAttemptsExceed
	}

	if entry.code.IsExpired(now) {
		delete(m.codes, rawCode)
		return nil, ErrCodeExpired
	}

	// Verify proof
	err := VerifyHandshakeProof(entry.code.Secret[:], tlsExporter, clientFP, entry.code.IssuerFingerprint, proof)
	if err != nil {
		entry.failedAttempts++
		if entry.failedAttempts >= MaxAllowedFailedAttempts {
			delete(m.codes, rawCode)
			return nil, fmt.Errorf("%w (%d attempts recorded)", ErrMaxAttemptsExceed, entry.failedAttempts)
		}
		return nil, fmt.Errorf("invalid handshake proof (attempt %d of %d)", entry.failedAttempts, MaxAllowedFailedAttempts)
	}

	// Success: Consume code
	entry.used = true
	delete(m.codes, rawCode)
	return entry.code, nil
}

// RevokeCode immediately invalidates and deletes a pairing code.
func (m *Manager) RevokeCode(rawCode string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.codes[rawCode]; exists {
		delete(m.codes, rawCode)
		return true
	}
	return false
}

// PurgeExpired cleans up any codes that have passed their expiration timestamp.
func (m *Manager) PurgeExpired(now time.Time) int {
	m.mu.Lock()
	defer m.mu.Unlock()

	purged := 0
	for k, v := range m.codes {
		if v.code.IsExpired(now) || v.used || v.failedAttempts >= MaxAllowedFailedAttempts {
			delete(m.codes, k)
			purged++
		}
	}
	return purged
}

// Count returns the number of active pairing codes.
func (m *Manager) Count() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.codes)
}

// SafeCompareStrings compares two strings in constant time to prevent timing attacks.
func SafeCompareStrings(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
