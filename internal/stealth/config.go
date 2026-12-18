package stealth

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Profile defines the anti-censorship camouflage posture.
type Profile string

const (
	// ProfileOff keeps baseline Phase 1-7 mTLS + WSS behavior.
	ProfileOff Profile = "off"
	// ProfileCovert hides Raah-Daro ALPN identifiers, supports SNI/host camouflage, and ClientHello splitting.
	ProfileCovert Profile = "covert"
	// ProfileDecoy enables all covert features plus active-probe decoy HTTP responses on the WSS listener.
	ProfileDecoy Profile = "decoy"
)

// TLSFingerprint selects optional uTLS browser ClientHello mimicry for tcp-tls and wss-tls dials.
type TLSFingerprint string

const (
	TLSFingerprintOff     TLSFingerprint = "off"
	TLSFingerprintChrome  TLSFingerprint = "chrome"
	TLSFingerprintFirefox TLSFingerprint = "firefox"
	TLSFingerprintIOS     TLSFingerprint = "ios"
	TLSFingerprintRandom  TLSFingerprint = "random"
)

const (
	// DefaultDecoyTitle is shown on the neutral HTTP decoy page when active probers inspect a decoy-mode node.
	DefaultDecoyTitle = "Welcome"
	// DefaultDecoyServerHeader mimics standard web server software headers.
	DefaultDecoyServerHeader = "nginx"
	// DefaultCovertUserAgent mimics a mainstream HTTPS client during WSS Upgrade requests.
	DefaultCovertUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"
)

// CovertTCPALPNs avoids advertising custom "raah-daro/1" identifiers in plaintext TLS 1.3 ClientHello.
var CovertTCPALPNs = []string{"h2", "http/1.1"}

// CovertWSSALPNs uses standard WebSocket-over-TLS ALPNs on the wire.
var CovertWSSALPNs = []string{"http/1.1"}

// NormalizeProfile parses and validates a stealth profile name.
func NormalizeProfile(raw string) (Profile, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", string(ProfileOff):
		return ProfileOff, nil
	case string(ProfileCovert), "balanced":
		return ProfileCovert, nil
	case string(ProfileDecoy), "strict":
		return ProfileDecoy, nil
	default:
		return "", fmt.Errorf("invalid stealth profile %q (expected off|covert|decoy)", raw)
	}
}

// NormalizeTLSFingerprint parses and validates a uTLS ClientHello browser mimicry profile.
func NormalizeTLSFingerprint(raw string) (TLSFingerprint, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", string(TLSFingerprintOff), "default", "go":
		return TLSFingerprintOff, nil
	case string(TLSFingerprintChrome):
		return TLSFingerprintChrome, nil
	case string(TLSFingerprintFirefox):
		return TLSFingerprintFirefox, nil
	case string(TLSFingerprintIOS):
		return TLSFingerprintIOS, nil
	case string(TLSFingerprintRandom):
		return TLSFingerprintRandom, nil
	default:
		return "", fmt.Errorf("invalid tls-fingerprint %q (expected off|chrome|firefox|ios|random)", raw)
	}
}

// Config controls optional anti-censorship transport & active-probe defense settings.
type Config struct {
	Profile           Profile        `json:"profile" yaml:"profile"`
	TLSFingerprint    TLSFingerprint `json:"tls_fingerprint,omitempty" yaml:"tls_fingerprint,omitempty"`
	SNI               string         `json:"sni,omitempty" yaml:"sni,omitempty"`
	ALPN              []string       `json:"alpn,omitempty" yaml:"alpn,omitempty"`
	FragmentMin       int            `json:"fragment_min,omitempty" yaml:"fragment_min,omitempty"`
	FragmentMax       int            `json:"fragment_max,omitempty" yaml:"fragment_max,omitempty"`
	FragmentDelayMin  time.Duration  `json:"fragment_delay_min,omitempty" yaml:"fragment_delay_min,omitempty"`
	FragmentDelayMax  time.Duration  `json:"fragment_delay_max,omitempty" yaml:"fragment_delay_max,omitempty"`
	WSSHost           string         `json:"wss_host,omitempty" yaml:"wss_host,omitempty"`
	WSSUserAgent      string         `json:"wss_user_agent,omitempty" yaml:"wss_user_agent,omitempty"`
	DecoyEnabled      bool           `json:"decoy_enabled" yaml:"decoy_enabled"`
	DecoyTitle        string         `json:"decoy_title,omitempty" yaml:"decoy_title,omitempty"`
	DecoyDir          string         `json:"decoy_dir,omitempty" yaml:"decoy_dir,omitempty"`
	DecoyUpstream     string         `json:"decoy_upstream,omitempty" yaml:"decoy_upstream,omitempty"`
	DecoyServerHeader string         `json:"decoy_server_header,omitempty" yaml:"decoy_server_header,omitempty"`
}

// Enabled reports whether any anti-censorship stealth or decoy mechanism is active.
func (c Config) Enabled() bool {
	return (c.Profile != "" && c.Profile != ProfileOff) ||
		(c.TLSFingerprint != "" && c.TLSFingerprint != TLSFingerprintOff) ||
		c.FragmentMax > 0 ||
		strings.TrimSpace(c.SNI) != "" ||
		len(c.ALPN) > 0 ||
		c.DecoyEnabled
}

// Normalized returns a validated copy of Config with safe profile defaults applied.
func (c Config) Normalized() (Config, error) {
	out := c
	p, err := NormalizeProfile(string(out.Profile))
	if err != nil {
		return Config{}, err
	}
	out.Profile = p
	fp, err := NormalizeTLSFingerprint(string(out.TLSFingerprint))
	if err != nil {
		return Config{}, err
	}
	out.TLSFingerprint = fp
	out.SNI = strings.TrimSpace(out.SNI)
	out.WSSHost = strings.TrimSpace(out.WSSHost)
	out.WSSUserAgent = strings.TrimSpace(out.WSSUserAgent)
	out.DecoyTitle = strings.TrimSpace(out.DecoyTitle)
	out.DecoyDir = strings.TrimSpace(out.DecoyDir)
	out.DecoyUpstream = strings.TrimSpace(out.DecoyUpstream)
	out.DecoyServerHeader = strings.TrimSpace(out.DecoyServerHeader)

	if strings.ContainsAny(out.SNI, "\r\n") {
		return Config{}, errors.New("sni cannot contain newline characters")
	}
	if strings.ContainsAny(out.WSSHost, "\r\n") {
		return Config{}, errors.New("wss host cannot contain newline characters")
	}
	if strings.ContainsAny(out.WSSUserAgent, "\r\n") {
		return Config{}, errors.New("wss user-agent cannot contain newline characters")
	}
	if strings.ContainsAny(out.DecoyServerHeader, "\r\n") {
		return Config{}, errors.New("decoy server header cannot contain newline characters")
	}
	for _, a := range out.ALPN {
		if strings.TrimSpace(a) == "" || strings.ContainsAny(a, "\r\n") {
			return Config{}, fmt.Errorf("invalid ALPN value %q", a)
		}
	}

	if out.Profile == ProfileDecoy {
		out.DecoyEnabled = true
	}
	if out.Profile == ProfileCovert || out.Profile == ProfileDecoy {
		if out.WSSUserAgent == "" {
			out.WSSUserAgent = DefaultCovertUserAgent
		}
		if out.WSSHost == "" && out.SNI != "" {
			out.WSSHost = out.SNI
		}
	}
	if out.DecoyTitle == "" {
		out.DecoyTitle = DefaultDecoyTitle
	}
	if out.DecoyServerHeader == "" {
		out.DecoyServerHeader = DefaultDecoyServerHeader
	}

	if out.FragmentMin < 0 || out.FragmentMax < 0 {
		return Config{}, errors.New("tls fragment sizes cannot be negative")
	}
	if out.FragmentMin > 0 && out.FragmentMax == 0 {
		out.FragmentMax = out.FragmentMin
	}
	if out.FragmentMax > 0 && out.FragmentMin == 0 {
		out.FragmentMin = out.FragmentMax
	}
	if out.FragmentMin > out.FragmentMax {
		return Config{}, fmt.Errorf("tls fragment min (%d) cannot exceed max (%d)", out.FragmentMin, out.FragmentMax)
	}
	if out.FragmentMax > 0 && out.FragmentMin < 16 {
		return Config{}, errors.New("tls fragment minimum size must be at least 16 bytes")
	}

	if out.FragmentDelayMin < 0 || out.FragmentDelayMax < 0 {
		return Config{}, errors.New("tls fragment delays cannot be negative")
	}
	if out.FragmentDelayMin > out.FragmentDelayMax && out.FragmentDelayMax > 0 {
		return Config{}, errors.New("tls fragment delay min cannot exceed max")
	}
	if out.FragmentDelayMin > 0 && out.FragmentDelayMax == 0 {
		out.FragmentDelayMax = out.FragmentDelayMin
	}

	if out.DecoyDir != "" {
		cleanDir := filepath.Clean(out.DecoyDir)
		st, err := os.Stat(cleanDir)
		if err != nil || !st.IsDir() {
			return Config{}, fmt.Errorf("decoy directory %s is missing or not a directory", out.DecoyDir)
		}
		out.DecoyDir = cleanDir
	}
	if out.DecoyUpstream != "" {
		u, err := url.Parse(out.DecoyUpstream)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return Config{}, fmt.Errorf("invalid decoy upstream URL %q (expected http:// or https://)", out.DecoyUpstream)
		}
	}
	return out, nil
}

// ParseFragmentRange parses "<bytes>" or "<min>-<max>" byte chunk specifications (e.g. "24-64").
func ParseFragmentRange(spec string) (int, int, error) {
	s := strings.TrimSpace(spec)
	if s == "" || s == "0" || strings.EqualFold(s, "off") {
		return 0, 0, nil
	}
	parts := strings.Split(s, "-")
	switch len(parts) {
	case 1:
		v, err := strconv.Atoi(strings.TrimSpace(parts[0]))
		if err != nil {
			return 0, 0, fmt.Errorf("invalid tls fragment size %q: %w", spec, err)
		}
		if v < 16 {
			return 0, 0, errors.New("tls fragment size must be >= 16 bytes")
		}
		return v, v, nil
	case 2:
		lo, err := strconv.Atoi(strings.TrimSpace(parts[0]))
		if err != nil {
			return 0, 0, fmt.Errorf("invalid tls fragment min %q: %w", spec, err)
		}
		hi, err := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err != nil {
			return 0, 0, fmt.Errorf("invalid tls fragment max %q: %w", spec, err)
		}
		if lo < 16 || lo > hi {
			return 0, 0, fmt.Errorf("invalid tls fragment range %q (require 16 <= min <= max)", spec)
		}
		return lo, hi, nil
	default:
		return 0, 0, fmt.Errorf("invalid tls fragment range %q (expected N or MIN-MAX)", spec)
	}
}

// ParseDelayRange parses "<dur>" or "<min>-<max>" durations (e.g. "500us-3ms").
func ParseDelayRange(spec string) (time.Duration, time.Duration, error) {
	s := strings.TrimSpace(spec)
	if s == "" || s == "0" || strings.EqualFold(s, "off") {
		return 0, 0, nil
	}
	parts := strings.Split(s, "-")
	switch len(parts) {
	case 1:
		d, err := time.ParseDuration(strings.TrimSpace(parts[0]))
		if err != nil || d < 0 {
			return 0, 0, fmt.Errorf("invalid delay duration %q", spec)
		}
		return d, d, nil
	case 2:
		lo, err := time.ParseDuration(strings.TrimSpace(parts[0]))
		if err != nil || lo < 0 {
			return 0, 0, fmt.Errorf("invalid min delay duration %q", spec)
		}
		hi, err := time.ParseDuration(strings.TrimSpace(parts[1]))
		if err != nil || hi < lo {
			return 0, 0, fmt.Errorf("invalid delay range %q (require 0 <= min <= max)", spec)
		}
		return lo, hi, nil
	default:
		return 0, 0, fmt.Errorf("invalid delay range %q (expected D or MIN-MAX)", spec)
	}
}
