package panel

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"raah-daro/internal/panelfiles"
)

const (
	PanelConfigFileName       = panelfiles.Config
	PanelConfigBackupFileName = "panel-config.json.bak"
	PanelCertFileName         = panelfiles.Cert
	PanelKeyFileName          = panelfiles.Key

	passwordPBKDF2Iters = 210000
	passwordSaltLen     = 16
	passwordHashLen     = 32
	minPasswordLen      = 6
)

// TLSMode selects how HTTPS/TLS is served by the web panel listener.
type TLSMode string

const (
	TLSModeAuto   TLSMode = "auto"
	TLSModeCustom TLSMode = "custom"
	TLSModeOff    TLSMode = "off"
)

// PanelPasskey stores one registered FIDO2/WebAuthn public-key credential (zero private keys).
type PanelPasskey struct {
	ID           string    `json:"id"`
	Label        string    `json:"label"`
	PublicKeyB64 string    `json:"public_key"` // Base64RawURL encoded COSE_Key bytes
	Alg          int64     `json:"alg"`        // -7 (ES256), -8 (EdDSA), -257 (RS256)
	RPID         string    `json:"rp_id"`
	SignCount    uint32    `json:"sign_count"`
	CreatedAt    time.Time `json:"created_at"`
	LastUsedAt   time.Time `json:"last_used_at,omitempty"`
}

// PanelConfigFile represents the 0600 persistent configuration for the standalone panel.
type PanelConfigFile struct {
	Version            int            `json:"version"`
	ListenAddr         string         `json:"listen_addr,omitempty"`
	BasePath           string         `json:"base_path,omitempty"`
	Domain             string         `json:"domain,omitempty"`
	TLSMode            TLSMode        `json:"tls_mode,omitempty"`
	TLSCertPath        string         `json:"tls_cert_path,omitempty"`
	TLSKeyPath         string         `json:"tls_key_path,omitempty"`
	ControlsEnabled    *bool          `json:"controls_enabled,omitempty"`
	Username           string         `json:"username,omitempty"`
	PasswordHash       string         `json:"password_hash,omitempty"`
	TOTPSecret         string         `json:"totp_secret,omitempty"`
	RecoveryCodeHashes []string       `json:"recovery_code_hashes,omitempty"`
	SessionSecretB64   string         `json:"session_secret,omitempty"`
	Passkeys           []PanelPasskey `json:"passkeys,omitempty"`
	UpdatedAt          time.Time      `json:"updated_at,omitempty"`
}

// NormalizeTLSMode validates and canonicalizes a TLS mode string.
func NormalizeTLSMode(raw string) (TLSMode, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "auto":
		return TLSModeAuto, nil
	case "custom":
		return TLSModeCustom, nil
	case "off", "false", "http", "none":
		return TLSModeOff, nil
	default:
		return "", fmt.Errorf("invalid TLS mode %q (expected auto|custom|off)", raw)
	}
}

// NormalizeBasePath canonicalizes a secret web panel URL prefix ("/" or "/<segment>/").
func NormalizeBasePath(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "/" {
		return "/", nil
	}
	if strings.ContainsAny(s, "?#\r\n\t \\") {
		return "", fmt.Errorf("base_path contains invalid characters: %q", raw)
	}
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	parts := strings.Split(s, "/")
	cleaned := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" {
			continue
		}
		if p == "." || p == ".." {
			return "", fmt.Errorf("base_path cannot contain dot path segments: %q", raw)
		}
		for i := 0; i < len(p); i++ {
			c := p[i]
			if c < 0x21 || c > 0x7e {
				return "", fmt.Errorf("base_path must contain URL-safe ASCII characters: %q", raw)
			}
		}
		cleaned = append(cleaned, p)
	}
	if len(cleaned) == 0 {
		return "/", nil
	}
	first := strings.ToLower(cleaned[0])
	if first == "api" || first == "metrics" || first == "style.css" || first == "app.js" || first == "vazirmatn.woff2" {
		return "", fmt.Errorf("base_path cannot collide with reserved endpoint /%s", first)
	}
	return "/" + strings.Join(cleaned, "/") + "/", nil
}

// GenerateRandomBasePath generates a 3x-ui-style secret URL prefix such as "/rd-4f91c2a7/".
func GenerateRandomBasePath() (string, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("failed to generate random base path: %w", err)
	}
	return "/rd-" + hex.EncodeToString(b[:]) + "/", nil
}

// PickFreeRandomPort selects a random unprivileged TCP port in [15000..59999] that is currently bindable.
func PickFreeRandomPort() (int, error) {
	for i := 0; i < 24; i++ {
		nBig, err := rand.Int(rand.Reader, big.NewInt(45000))
		if err != nil {
			return 0, fmt.Errorf("failed to choose random port: %w", err)
		}
		port := 15000 + int(nBig.Int64())
		ln, err := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", port))
		if err == nil {
			_ = ln.Close()
			return port, nil
		}
	}
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		return 0, fmt.Errorf("failed to allocate free TCP port: %w", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port, nil
}

// GenerateRandomSessionSecret returns a base64-encoded 32-byte HMAC session signing key.
func GenerateRandomSessionSecret() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("failed to generate session secret: %w", err)
	}
	return base64.StdEncoding.EncodeToString(b[:]), nil
}

// HashPassword hashes a plaintext password with salted PBKDF2-HMAC-SHA256.
func HashPassword(password string) (string, error) {
	if len(password) < minPasswordLen {
		return "", fmt.Errorf("password must be at least %d characters", minPasswordLen)
	}
	salt := make([]byte, passwordSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("failed to generate password salt: %w", err)
	}
	dk := pbkdf2SHA256([]byte(password), salt, passwordPBKDF2Iters, passwordHashLen)
	defer wipeSlice(dk)
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s",
		passwordPBKDF2Iters,
		base64.StdEncoding.EncodeToString(salt),
		base64.StdEncoding.EncodeToString(dk),
	), nil
}

// VerifyPassword checks password against a stored PBKDF2-HMAC-SHA256 hash string.
func VerifyPassword(password, encoded string) bool {
	if password == "" || encoded == "" {
		return false
	}
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iters, err := strconv.Atoi(parts[1])
	if err != nil || iters < 10000 || iters > 2000000 {
		return false
	}
	salt, err := base64.StdEncoding.DecodeString(parts[2])
	if err != nil || len(salt) < 8 {
		return false
	}
	expected, err := base64.StdEncoding.DecodeString(parts[3])
	if err != nil || len(expected) == 0 {
		return false
	}
	derived := pbkdf2SHA256([]byte(password), salt, iters, len(expected))
	defer wipeSlice(derived)
	return subtle.ConstantTimeCompare(derived, expected) == 1
}

// GenerateRecoveryCodes generates count human-friendly single-use 2FA recovery codes and their salted hashes.
func GenerateRecoveryCodes(count int) (plain []string, hashes []string, err error) {
	const alphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
	if count <= 0 {
		count = 8
	}
	plain = make([]string, 0, count)
	hashes = make([]string, 0, count)

	for i := 0; i < count; i++ {
		var raw [8]byte
		if _, rerr := rand.Read(raw[:]); rerr != nil {
			return nil, nil, fmt.Errorf("failed to generate recovery code: %w", rerr)
		}
		var code [8]byte
		for j := 0; j < 8; j++ {
			code[j] = alphabet[int(raw[j])%len(alphabet)]
		}
		formatted := string(code[:4]) + "-" + string(code[4:])
		plain = append(plain, formatted)

		h, herr := hashRecoveryCode(formatted)
		if herr != nil {
			return nil, nil, herr
		}
		hashes = append(hashes, h)
	}
	return plain, hashes, nil
}

func normalizeRecoveryInput(s string) string {
	return strings.ToUpper(strings.NewReplacer("-", "", " ", "", "\t", "").Replace(strings.TrimSpace(s)))
}

func hashRecoveryCode(code string) (string, error) {
	norm := normalizeRecoveryInput(code)
	if len(norm) < 6 {
		return "", errors.New("recovery code too short")
	}
	var salt [12]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, salt[:])
	_, _ = mac.Write([]byte(norm))
	sum := mac.Sum(nil)
	return fmt.Sprintf("hmac-sha256$%s$%s",
		base64.StdEncoding.EncodeToString(salt[:]),
		base64.StdEncoding.EncodeToString(sum),
	), nil
}

// VerifyAndConsumeRecoveryCode validates a single-use recovery code and removes it from hashes on match.
func VerifyAndConsumeRecoveryCode(hashes []string, candidate string) (updated []string, matched bool) {
	norm := normalizeRecoveryInput(candidate)
	if norm == "" || len(hashes) == 0 {
		return hashes, false
	}
	matchIdx := -1
	for idx, entry := range hashes {
		parts := strings.Split(entry, "$")
		if len(parts) != 3 || parts[0] != "hmac-sha256" {
			continue
		}
		salt, err1 := base64.StdEncoding.DecodeString(parts[1])
		expected, err2 := base64.StdEncoding.DecodeString(parts[2])
		if err1 != nil || err2 != nil || len(salt) == 0 || len(expected) == 0 {
			continue
		}
		mac := hmac.New(sha256.New, salt)
		_, _ = mac.Write([]byte(norm))
		got := mac.Sum(nil)
		if subtle.ConstantTimeCompare(got, expected) == 1 && matchIdx < 0 {
			matchIdx = idx
		}
	}
	if matchIdx < 0 {
		return hashes, false
	}
	out := make([]string, 0, len(hashes)-1)
	out = append(out, hashes[:matchIdx]...)
	out = append(out, hashes[matchIdx+1:]...)
	return out, true
}

func pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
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

func wipeSlice(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

// GenerateSelfSignedCertPEM creates a 10-year ECDSA P-256 self-signed TLS cert+key for HTTPS panel serving.
func GenerateSelfSignedCertPEM(extraHosts []string) (certPEM, keyPEM []byte, err error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to generate ECDSA P-256 panel key: %w", err)
	}

	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to generate certificate serial: %w", err)
	}

	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "raah-daro-panel",
			Organization: []string{"Raah-Daro Panel"},
		},
		NotBefore:             now.Add(-1 * time.Hour),
		NotAfter:              now.Add(10 * 365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
	}

	if hn, herr := os.Hostname(); herr == nil && strings.TrimSpace(hn) != "" {
		if ip := net.ParseIP(strings.TrimSpace(hn)); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, strings.TrimSpace(hn))
		}
	}

	if addrs, aerr := net.InterfaceAddrs(); aerr == nil {
		for _, a := range addrs {
			if ipNet, ok := a.(*net.IPNet); ok && ipNet.IP != nil {
				if ipNet.IP.IsLoopback() || ipNet.IP.IsLinkLocalUnicast() || ipNet.IP.IsMulticast() {
					continue
				}
				tmpl.IPAddresses = append(tmpl.IPAddresses, ipNet.IP)
			}
		}
	}

	for _, h := range extraHosts {
		trimmed := strings.TrimSpace(h)
		if trimmed == "" || trimmed == "0.0.0.0" || trimmed == "::" {
			continue
		}
		if ip := net.ParseIP(trimmed); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, trimmed)
		}
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create self-signed panel certificate: %w", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to marshal EC private key: %w", err)
	}

	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return certPEM, keyPEM, nil
}

// EnsureSelfSignedCert loads or creates a valid self-signed TLS keypair inside dataDir.
func EnsureSelfSignedCert(dataDir string, extraHosts []string) (certPath, keyPath string, generated bool, err error) {
	if strings.TrimSpace(dataDir) == "" {
		return "", "", false, errors.New("dataDir cannot be empty for persistent TLS cert")
	}
	certPath = filepath.Join(dataDir, PanelCertFileName)
	keyPath = filepath.Join(dataDir, PanelKeyFileName)

	if pair, loadErr := tls.LoadX509KeyPair(certPath, keyPath); loadErr == nil && len(pair.Certificate) > 0 {
		if leaf, parseErr := x509.ParseCertificate(pair.Certificate[0]); parseErr == nil {
			if time.Now().UTC().Add(7 * 24 * time.Hour).Before(leaf.NotAfter) {
				allHostsFound := true
				for _, h := range extraHosts {
					trimmed := strings.TrimSpace(h)
					if trimmed == "" || trimmed == "0.0.0.0" || trimmed == "::" {
						continue
					}
					if ip := net.ParseIP(trimmed); ip != nil {
						found := false
						for _, certIP := range leaf.IPAddresses {
							if certIP.Equal(ip) {
								found = true
								break
							}
						}
						if !found {
							allHostsFound = false
							break
						}
					} else {
						found := false
						for _, dns := range leaf.DNSNames {
							if strings.EqualFold(dns, trimmed) {
								found = true
								break
							}
						}
						if !found {
							allHostsFound = false
							break
						}
					}
				}
				if allHostsFound {
					return certPath, keyPath, false, nil
				}
			}
		}
	}

	certPEM, keyPEM, err := GenerateSelfSignedCertPEM(extraHosts)
	if err != nil {
		return "", "", false, err
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return "", "", false, fmt.Errorf("failed to create dataDir %s: %w", dataDir, err)
	}
	if err := writeFileAtomic(certPath, certPEM, 0644, false); err != nil {
		return "", "", false, fmt.Errorf("failed to write panel cert: %w", err)
	}
	if err := writeFileAtomic(keyPath, keyPEM, 0600, false); err != nil {
		return "", "", false, fmt.Errorf("failed to write panel key: %w", err)
	}
	return certPath, keyPath, true, nil
}

func writeFileAtomic(target string, data []byte, perm os.FileMode, withBak bool) error {
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	if withBak {
		if existing, err := os.ReadFile(target); err == nil {
			bak := target + ".bak"
			tmpBak := bak + ".tmp"
			if os.WriteFile(tmpBak, existing, perm) == nil {
				_ = os.Chmod(tmpBak, perm)
				_ = os.Rename(tmpBak, bak)
			}
		}
	}
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	_ = os.Chmod(tmp, perm)
	return os.Rename(tmp, target)
}

// ConfigStore manages atomic persistence of PanelConfigFile under <DataDir>/panel-config.json.
type ConfigStore struct {
	mu       sync.RWMutex
	filePath string
	exists   bool
	cfg      PanelConfigFile
}

// OpenConfigStore loads <dataDir>/panel-config.json if present without creating one until Save/Update.
func OpenConfigStore(dataDir string) (*ConfigStore, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("data directory cannot be empty")
	}
	fp := filepath.Join(dataDir, PanelConfigFileName)
	cs := &ConfigStore{
		filePath: fp,
		cfg: PanelConfigFile{
			Version: 1,
		},
	}
	data, err := os.ReadFile(fp)
	if err != nil {
		if os.IsNotExist(err) {
			return cs, nil
		}
		return nil, fmt.Errorf("failed to read %s: %w", fp, err)
	}
	var parsed PanelConfigFile
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, fmt.Errorf("failed to parse %s: %w", fp, err)
	}
	if parsed.Version <= 0 {
		parsed.Version = 1
	}
	if parsed.BasePath != "" {
		if norm, nerr := NormalizeBasePath(parsed.BasePath); nerr == nil {
			parsed.BasePath = norm
		}
	}
	if parsed.TLSMode != "" {
		if normTLS, terr := NormalizeTLSMode(string(parsed.TLSMode)); terr == nil {
			parsed.TLSMode = normTLS
		}
	}
	cs.cfg = parsed
	cs.exists = true
	return cs, nil
}

// FilePath returns the target path for panel-config.json.
func (s *ConfigStore) FilePath() string {
	return s.filePath
}

// Exists reports whether panel-config.json exists on disk.
func (s *ConfigStore) Exists() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.exists
}

// Snapshot returns a copy of the stored PanelConfigFile.
func (s *ConfigStore) Snapshot() PanelConfigFile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := s.cfg
	if s.cfg.ControlsEnabled != nil {
		v := *s.cfg.ControlsEnabled
		cp.ControlsEnabled = &v
	}
	if len(s.cfg.RecoveryCodeHashes) > 0 {
		cp.RecoveryCodeHashes = append([]string(nil), s.cfg.RecoveryCodeHashes...)
	}
	if len(s.cfg.Passkeys) > 0 {
		cp.Passkeys = append([]PanelPasskey(nil), s.cfg.Passkeys...)
	}
	return cp
}

// Update atomically applies fn to the stored config and persists 0600 JSON + .bak backup.
func (s *ConfigStore) Update(fn func(cfg *PanelConfigFile) error) (PanelConfigFile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cp := s.cfg
	if s.cfg.ControlsEnabled != nil {
		v := *s.cfg.ControlsEnabled
		cp.ControlsEnabled = &v
	}
	cp.RecoveryCodeHashes = append([]string(nil), s.cfg.RecoveryCodeHashes...)
	cp.Passkeys = append([]PanelPasskey(nil), s.cfg.Passkeys...)

	if err := fn(&cp); err != nil {
		return PanelConfigFile{}, err
	}
	if cp.Version <= 0 {
		cp.Version = 1
	}
	if cp.BasePath != "" {
		norm, err := NormalizeBasePath(cp.BasePath)
		if err != nil {
			return PanelConfigFile{}, err
		}
		cp.BasePath = norm
	}
	if cp.TLSMode != "" {
		normTLS, err := NormalizeTLSMode(string(cp.TLSMode))
		if err != nil {
			return PanelConfigFile{}, err
		}
		cp.TLSMode = normTLS
	}
	if cp.SessionSecretB64 == "" {
		sec, err := GenerateRandomSessionSecret()
		if err != nil {
			return PanelConfigFile{}, err
		}
		cp.SessionSecretB64 = sec
	}
	cp.UpdatedAt = time.Now().UTC()

	raw, err := json.MarshalIndent(cp, "", "  ")
	if err != nil {
		return PanelConfigFile{}, fmt.Errorf("failed to serialize panel config: %w", err)
	}
	if err := writeFileAtomic(s.filePath, append(raw, '\n'), 0600, true); err != nil {
		return PanelConfigFile{}, fmt.Errorf("failed to write %s: %w", s.filePath, err)
	}
	s.cfg = cp
	s.exists = true
	return s.SnapshotUnsafe(), nil
}

func (s *ConfigStore) SnapshotUnsafe() PanelConfigFile {
	cp := s.cfg
	if s.cfg.ControlsEnabled != nil {
		v := *s.cfg.ControlsEnabled
		cp.ControlsEnabled = &v
	}
	cp.RecoveryCodeHashes = append([]string(nil), s.cfg.RecoveryCodeHashes...)
	cp.Passkeys = append([]PanelPasskey(nil), s.cfg.Passkeys...)
	return cp
}
