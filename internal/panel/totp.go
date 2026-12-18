package panel

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	// HeaderTOTP is the HTTP request header carrying a 6-digit RFC 6238 TOTP code.
	HeaderTOTP = "X-Raah-Daro-TOTP"
	// DefaultTOTPPeriod is the standard 30-second TOTP time step.
	DefaultTOTPPeriod = 30 * time.Second
	// DefaultTOTPDigits is the standard 6-digit authenticator code length.
	DefaultTOTPDigits = 6
	// DefaultTOTPSkewSteps permits +/-1 time step (+/-30s) clock skew.
	DefaultTOTPSkewSteps = 1
)

var b32NoPad = base32.StdEncoding.WithPadding(base32.NoPadding)

// GenerateTOTPSecret generates a random 160-bit Base32 TOTP secret (unpadded).
func GenerateTOTPSecret() (string, error) {
	var raw [20]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("failed to generate random TOTP secret: %w", err)
	}
	return b32NoPad.EncodeToString(raw[:]), nil
}

// DecodeTOTPSecret validates and decodes a Base32 RFC 6238 secret (minimum 80 bits).
func DecodeTOTPSecret(secret string) ([]byte, error) {
	cleaned := strings.ToUpper(strings.TrimSpace(secret))
	cleaned = strings.NewReplacer(" ", "", "-", "", "=", "").Replace(cleaned)
	if cleaned == "" {
		return nil, errors.New("TOTP secret cannot be empty")
	}
	key, err := b32NoPad.DecodeString(cleaned)
	if err != nil {
		return nil, fmt.Errorf("invalid Base32 TOTP secret: %w", err)
	}
	if len(key) < 10 {
		return nil, fmt.Errorf("TOTP secret too short (%d bytes; require >= 10 bytes / 80 bits)", len(key))
	}
	return key, nil
}

// GenerateTOTPCode computes a 6-digit RFC 6238 HMAC-SHA1 TOTP code for timestamp at.
func GenerateTOTPCode(secret string, at time.Time) (string, error) {
	key, err := DecodeTOTPSecret(secret)
	if err != nil {
		return "", err
	}
	step := uint64(at.Unix() / int64(DefaultTOTPPeriod.Seconds()))
	return computeTOTPForStep(key, step), nil
}

func computeTOTPForStep(key []byte, step uint64) string {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], step)
	mac := hmac.New(sha1.New, key)
	_, _ = mac.Write(buf[:])
	sum := mac.Sum(nil)

	offset := sum[len(sum)-1] & 0x0f
	codeInt := (int(sum[offset]&0x7f) << 24) |
		(int(sum[offset+1]) << 16) |
		(int(sum[offset+2]) << 8) |
		int(sum[offset+3])
	return fmt.Sprintf("%06d", codeInt%1000000)
}

// ProvisioningURI returns an authenticator-compatible otpauth://totp/... URI.
func ProvisioningURI(issuer, account, secret string) (string, error) {
	key, err := DecodeTOTPSecret(secret)
	if err != nil {
		return "", err
	}
	normSecret := b32NoPad.EncodeToString(key)
	issuer = strings.TrimSpace(issuer)
	if issuer == "" {
		issuer = "Raah-Daro"
	}
	account = strings.TrimSpace(account)
	if account == "" {
		account = "panel"
	}

	label := url.PathEscape(issuer + ":" + account)
	q := url.Values{}
	q.Set("secret", normSecret)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", fmt.Sprintf("%d", DefaultTOTPDigits))
	q.Set("period", fmt.Sprintf("%d", int(DefaultTOTPPeriod.Seconds())))
	return fmt.Sprintf("otpauth://totp/%s?%s", label, q.Encode()), nil
}

// TOTPVerifier performs constant-time RFC 6238 validation with bounded clock skew
// and monotonic step floor so expired previous-window codes cannot be replayed once superseded.
type TOTPVerifier struct {
	key []byte

	mu          sync.Mutex
	minNextStep int64
}

// NewTOTPVerifier constructs a TOTPVerifier from a Base32-encoded secret.
func NewTOTPVerifier(secret string) (*TOTPVerifier, error) {
	key, err := DecodeTOTPSecret(secret)
	if err != nil {
		return nil, err
	}
	return &TOTPVerifier{key: key}, nil
}

// Verify checks code against current time at (+/-1 step), keeping current-step polling idempotent
// while preventing downgrade replay of prior expired windows once a newer step succeeds.
func (v *TOTPVerifier) Verify(code string, at time.Time) bool {
	if v == nil || len(v.key) == 0 {
		return true
	}
	trimmed := strings.TrimSpace(code)
	if len(trimmed) != DefaultTOTPDigits {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < '0' || trimmed[i] > '9' {
			return false
		}
	}

	curStep := at.Unix() / int64(DefaultTOTPPeriod.Seconds())

	v.mu.Lock()
	defer v.mu.Unlock()

	var matchedStep int64 = -1
	for delta := -DefaultTOTPSkewSteps; delta <= DefaultTOTPSkewSteps; delta++ {
		cand := curStep + int64(delta)
		if cand < 0 || cand < v.minNextStep {
			continue
		}
		expected := computeTOTPForStep(v.key, uint64(cand))
		if subtle.ConstantTimeCompare([]byte(trimmed), []byte(expected)) == 1 {
			matchedStep = cand
		}
	}

	if matchedStep < 0 {
		return false
	}
	if matchedStep > v.minNextStep {
		v.minNextStep = matchedStep
	}
	return true
}
