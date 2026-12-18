package pairing

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// SetupLinkPrefix identifies a single-line Raah-Daro setup bundle for one-paste node provisioning.
	SetupLinkPrefix  = "RD-SETUP1|"
	SetupLinkVersion = 1
)

// SetupBundle carries everything the peer node needs to pair and configure endpoints in one paste.
type SetupBundle struct {
	Version        int       `json:"v"`
	PairCode       string    `json:"pair_code,omitempty"`
	Endpoints      []string  `json:"endpoints"`
	BackupCDN      []string  `json:"backup_cdn,omitempty"`
	Mappings       []string  `json:"mappings,omitempty"`
	StealthProfile string    `json:"stealth_profile,omitempty"`
	TLSFingerprint string    `json:"tls_fingerprint,omitempty"`
	SNI            string    `json:"sni,omitempty"`
	CreatedAt      time.Time `json:"created_at,omitempty"`
}

// EncodeSetupLink serializes a SetupBundle into a compact, paste-safe "RD-SETUP1|..." string.
func EncodeSetupLink(b SetupBundle) (string, error) {
	if len(b.Endpoints) == 0 && strings.TrimSpace(b.PairCode) == "" {
		return "", errors.New("setup bundle requires at least one endpoint or a pair_code")
	}
	b.Version = SetupLinkVersion
	if b.CreatedAt.IsZero() {
		b.CreatedAt = time.Now().UTC().Truncate(time.Second)
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return "", fmt.Errorf("encode setup bundle: %w", err)
	}
	return SetupLinkPrefix + base64.RawURLEncoding.EncodeToString(raw), nil
}

// DecodeSetupLink extracts and validates a "RD-SETUP1|..." bundle even when pasted inside
// quotes, Telegram messages, or wrapped across multiple lines.
func DecodeSetupLink(input string) (SetupBundle, error) {
	cleaned := strings.NewReplacer("\r", "", "\n", "", " ", "", "\t", "", "\"", "", "'", "", "`", "").Replace(input)
	idx := strings.Index(cleaned, SetupLinkPrefix)
	if idx < 0 {
		return SetupBundle{}, errors.New("missing RD-SETUP1| prefix")
	}
	payload := cleaned[idx+len(SetupLinkPrefix):]
	if payload == "" {
		return SetupBundle{}, errors.New("empty setup link payload")
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return SetupBundle{}, fmt.Errorf("invalid setup link encoding: %w", err)
	}
	var b SetupBundle
	if err := json.Unmarshal(raw, &b); err != nil {
		return SetupBundle{}, fmt.Errorf("invalid setup link JSON: %w", err)
	}
	if b.Version != SetupLinkVersion {
		return SetupBundle{}, fmt.Errorf("unsupported setup link version %d", b.Version)
	}
	if len(b.Endpoints) == 0 && strings.TrimSpace(b.PairCode) == "" {
		return SetupBundle{}, errors.New("setup link contains no endpoints or pair_code")
	}
	return b, nil
}
