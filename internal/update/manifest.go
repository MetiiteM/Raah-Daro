package update

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"raah-daro/internal/identity"
)

const (
	// ManifestFormatVersion defines the signed release manifest schema version.
	ManifestFormatVersion = 1
	// UnversionedBuildSentinel is the default main.Version value when a binary
	// is compiled without -ldflags "-X main.Version=...".
	UnversionedBuildSentinel = "0.1.0-dev"
	// DefaultManifestFileName is the canonical manifest filename inside offline bundles.
	DefaultManifestFileName = "release-manifest.json"
	// DefaultPublicKeyFileName is the canonical public key filename inside offline bundles.
	DefaultPublicKeyFileName = "release-signing.pub"

	maxBinarySizeBytes = 256 << 20 // 256 MiB upper safety bound
)

// SigningKeyInfo describes a generated Ed25519 release signing keypair.
type SigningKeyInfo struct {
	KeyID          string    `json:"key_id"`
	Fingerprint    string    `json:"fingerprint"`
	PrivateKeyPath string    `json:"private_key_path"`
	PublicKeyPath  string    `json:"public_key_path"`
	CreatedAt      time.Time `json:"created_at"`
}

// KeygenOptions configures generating a release signing keypair.
type KeygenOptions struct {
	PrivateKeyPath string
	PublicKeyPath  string
	Force          bool
}

// ReleaseManifest describes and cryptographically signs a Raah-Daro binary artifact.
type ReleaseManifest struct {
	FormatVersion     int       `json:"format_version"`
	Version           string    `json:"version"`
	Commit            string    `json:"commit,omitempty"`
	OS                string    `json:"os"`
	Arch              string    `json:"arch"`
	ArtifactName      string    `json:"artifact_name"`
	ArtifactSize      int64     `json:"artifact_size"`
	ArtifactSHA256    string    `json:"artifact_sha256"`
	CreatedAt         time.Time `json:"created_at"`
	SignerFingerprint string    `json:"signer_fingerprint"`
	Signature         string    `json:"signature"`
}

// SignOptions configures creating a signed ReleaseManifest for a compiled binary.
type SignOptions struct {
	BinaryPath     string
	PrivateKeyPath string
	OutputPath     string
	Version        string
	Commit         string
	OS             string
	Arch           string
	ArtifactName   string
}

// VerifyOptions configures offline cryptographic verification of a binary + manifest.
type VerifyOptions struct {
	BinaryPath          string
	ManifestPath        string
	PublicKeyPath       string
	ExpectedFingerprint string
	IgnorePlatform      bool
}

// VerifyResult contains the verified metadata after signature and digest verification pass.
type VerifyResult struct {
	Verified          bool      `json:"verified"`
	Version           string    `json:"version"`
	Commit            string    `json:"commit,omitempty"`
	OS                string    `json:"os"`
	Arch              string    `json:"arch"`
	ArtifactName      string    `json:"artifact_name"`
	ArtifactSize      int64     `json:"artifact_size"`
	ArtifactSHA256    string    `json:"artifact_sha256"`
	SignerFingerprint string    `json:"signer_fingerprint"`
	SignedAt          time.Time `json:"signed_at"`
}

// SigningPayload constructs the canonical byte sequence covered by the Ed25519 signature.
func (m ReleaseManifest) SigningPayload() []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "raah-daro-release-v1\n")
	fmt.Fprintf(&b, "format_version=%d\n", m.FormatVersion)
	fmt.Fprintf(&b, "version=%s\n", strings.TrimSpace(m.Version))
	fmt.Fprintf(&b, "commit=%s\n", strings.TrimSpace(m.Commit))
	fmt.Fprintf(&b, "os=%s\n", strings.TrimSpace(m.OS))
	fmt.Fprintf(&b, "arch=%s\n", strings.TrimSpace(m.Arch))
	fmt.Fprintf(&b, "artifact=%s\n", strings.TrimSpace(m.ArtifactName))
	fmt.Fprintf(&b, "size=%d\n", m.ArtifactSize)
	fmt.Fprintf(&b, "sha256=%s\n", strings.ToLower(strings.TrimSpace(m.ArtifactSHA256)))
	fmt.Fprintf(&b, "created_at=%s\n", m.CreatedAt.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "signer_fingerprint=%s\n", strings.ToLower(strings.TrimSpace(m.SignerFingerprint)))
	return []byte(b.String())
}

// GenerateSigningKeyPair generates a fresh Ed25519 keypair for release signing.
// Private keys are stored atomically with mode 0600, public keys with mode 0644.
func GenerateSigningKeyPair(opts KeygenOptions) (*SigningKeyInfo, error) {
	privOut := strings.TrimSpace(opts.PrivateKeyPath)
	pubOut := strings.TrimSpace(opts.PublicKeyPath)
	if privOut == "" || pubOut == "" {
		return nil, errors.New("both private key output path and public key output path are required")
	}
	if !opts.Force {
		if _, err := os.Stat(privOut); err == nil {
			return nil, fmt.Errorf("private signing key %s already exists (pass --force to overwrite)", privOut)
		}
		if _, err := os.Stat(pubOut); err == nil {
			return nil, fmt.Errorf("public signing key %s already exists (pass --force to overwrite)", pubOut)
		}
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("failed to generate Ed25519 signing key: %w", err)
	}

	fp, keyID, spki, err := identity.CalculateFingerprint(pub)
	if err != nil {
		return nil, err
	}

	pkcs8, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal private signing key: %w", err)
	}
	privPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: pkcs8,
	})
	pubPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "PUBLIC KEY",
		Bytes: spki,
	})

	if err := writeFileAtomic(privOut, privPEM, 0600); err != nil {
		return nil, fmt.Errorf("failed to write private signing key: %w", err)
	}
	if err := writeFileAtomic(pubOut, pubPEM, 0644); err != nil {
		return nil, fmt.Errorf("failed to write public signing key: %w", err)
	}

	return &SigningKeyInfo{
		KeyID:          keyID,
		Fingerprint:    fp,
		PrivateKeyPath: privOut,
		PublicKeyPath:  pubOut,
		CreatedAt:      time.Now().UTC().Truncate(time.Second),
	}, nil
}

// LoadSigningPrivateKey loads an Ed25519 PKCS#8 PEM private signing key and returns its SPKI fingerprint.
func LoadSigningPrivateKey(path string) (ed25519.PrivateKey, ed25519.PublicKey, string, error) {
	trimmed := strings.TrimSpace(path)
	if err := identity.CheckPrivateKeyFilePermissions(trimmed); err != nil {
		return nil, nil, "", fmt.Errorf("refusing to load private signing key %s: %w", path, err)
	}
	raw, err := os.ReadFile(trimmed)
	if err != nil {
		return nil, nil, "", fmt.Errorf("failed to read private signing key %s: %w", path, err)
	}
	priv, err := identity.ParsePrivateKeyPEM(raw)
	if err != nil {
		return nil, nil, "", fmt.Errorf("invalid signing private key %s: %w", path, err)
	}
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok {
		return nil, nil, "", errors.New("signing key public component is not Ed25519")
	}
	fp, _, _, err := identity.CalculateFingerprint(pub)
	if err != nil {
		return nil, nil, "", err
	}
	return priv, pub, fp, nil
}

// LoadSigningPublicKey parses a PKIX PEM public key or X.509 certificate PEM containing an Ed25519 key.
func LoadSigningPublicKey(path string) (ed25519.PublicKey, string, string, error) {
	raw, err := os.ReadFile(strings.TrimSpace(path))
	if err != nil {
		return nil, "", "", fmt.Errorf("failed to read public signing key %s: %w", path, err)
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, "", "", fmt.Errorf("failed to decode PEM block in %s", path)
	}

	var pub ed25519.PublicKey
	switch block.Type {
	case "PUBLIC KEY":
		parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, "", "", fmt.Errorf("failed to parse PKIX public key: %w", err)
		}
		k, ok := parsed.(ed25519.PublicKey)
		if !ok {
			return nil, "", "", errors.New("public key is not Ed25519")
		}
		pub = k
	case "CERTIFICATE":
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, "", "", fmt.Errorf("failed to parse certificate: %w", err)
		}
		k, ok := cert.PublicKey.(ed25519.PublicKey)
		if !ok {
			return nil, "", "", errors.New("certificate public key is not Ed25519")
		}
		pub = k
	default:
		return nil, "", "", fmt.Errorf("unsupported PEM block type %q (expected PUBLIC KEY or CERTIFICATE)", block.Type)
	}

	fp, keyID, _, err := identity.CalculateFingerprint(pub)
	if err != nil {
		return nil, "", "", err
	}
	return pub, fp, keyID, nil
}

// ComputeFileSHA256 computes lowercase hex SHA-256 and exact byte size using bounded streaming reads.
func ComputeFileSHA256(path string) (string, int64, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", 0, err
	}
	if !st.Mode().IsRegular() {
		return "", 0, fmt.Errorf("%s is not a regular file", path)
	}
	if st.Size() <= 0 {
		return "", 0, fmt.Errorf("%s is empty", path)
	}
	if st.Size() > maxBinarySizeBytes {
		return "", 0, fmt.Errorf("%s exceeds %d bytes safety limit", path, maxBinarySizeBytes)
	}

	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()

	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, maxBinarySizeBytes+1))
	if err != nil {
		return "", 0, err
	}
	if n > maxBinarySizeBytes {
		return "", 0, fmt.Errorf("%s exceeds %d bytes safety limit", path, maxBinarySizeBytes)
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// SignArtifact computes artifact size/SHA-256 and produces an Ed25519-signed ReleaseManifest.
func SignArtifact(opts SignOptions) (*ReleaseManifest, error) {
	binPath := strings.TrimSpace(opts.BinaryPath)
	privPath := strings.TrimSpace(opts.PrivateKeyPath)
	if binPath == "" {
		return nil, errors.New("binary path (--bin) is required")
	}
	if privPath == "" {
		return nil, errors.New("private signing key (--key) is required")
	}

	priv, pub, fp, err := LoadSigningPrivateKey(privPath)
	if err != nil {
		return nil, err
	}

	sumHex, sizeBytes, err := ComputeFileSHA256(binPath)
	if err != nil {
		return nil, fmt.Errorf("failed to hash artifact %s: %w", binPath, err)
	}

	ver := strings.TrimSpace(opts.Version)
	if ver == "" {
		ver = UnversionedBuildSentinel
	}
	commit := strings.TrimSpace(opts.Commit)
	if commit == "" {
		commit = "none"
	}
	targetOS := strings.TrimSpace(opts.OS)
	if targetOS == "" {
		targetOS = runtime.GOOS
	}
	targetArch := strings.TrimSpace(opts.Arch)
	if targetArch == "" {
		targetArch = runtime.GOARCH
	}
	artName := strings.TrimSpace(opts.ArtifactName)
	if artName == "" {
		artName = filepath.Base(binPath)
	}

	manifest := ReleaseManifest{
		FormatVersion:     ManifestFormatVersion,
		Version:           ver,
		Commit:            commit,
		OS:                targetOS,
		Arch:              targetArch,
		ArtifactName:      artName,
		ArtifactSize:      sizeBytes,
		ArtifactSHA256:    sumHex,
		CreatedAt:         time.Now().UTC().Truncate(time.Second),
		SignerFingerprint: fp,
	}

	payload := manifest.SigningPayload()
	sig := ed25519.Sign(priv, payload)
	if !ed25519.Verify(pub, payload, sig) {
		return nil, errors.New("internal signing self-verification failed")
	}
	manifest.Signature = base64.StdEncoding.EncodeToString(sig)

	if out := strings.TrimSpace(opts.OutputPath); out != "" {
		encoded, err := json.MarshalIndent(manifest, "", "  ")
		if err != nil {
			return nil, fmt.Errorf("failed to marshal release manifest: %w", err)
		}
		encoded = append(encoded, '\n')
		if err := writeFileAtomic(out, encoded, 0644); err != nil {
			return nil, fmt.Errorf("failed to write release manifest %s: %w", out, err)
		}
	}

	return &manifest, nil
}

// VerifyArtifact verifies a ReleaseManifest's Ed25519 signature, trust-pinned signer fingerprint,
// platform compatibility, exact file size, and SHA-256 digest before execution.
func VerifyArtifact(opts VerifyOptions) (*VerifyResult, error) {
	manPath := strings.TrimSpace(opts.ManifestPath)
	pubPath := strings.TrimSpace(opts.PublicKeyPath)
	binPath := strings.TrimSpace(opts.BinaryPath)
	if manPath == "" {
		return nil, errors.New("manifest path (--manifest) is required")
	}
	if pubPath == "" {
		return nil, errors.New("public signing key (--pub) is required")
	}

	rawMan, err := os.ReadFile(manPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read manifest %s: %w", manPath, err)
	}
	var manifest ReleaseManifest
	if err := json.Unmarshal(rawMan, &manifest); err != nil {
		return nil, fmt.Errorf("invalid release manifest JSON %s: %w", manPath, err)
	}
	if manifest.FormatVersion != ManifestFormatVersion {
		return nil, fmt.Errorf("unsupported release manifest format version %d", manifest.FormatVersion)
	}
	if manifest.Signature == "" || manifest.ArtifactSHA256 == "" || manifest.ArtifactSize <= 0 {
		return nil, errors.New("release manifest is missing required signature, sha256, or size fields")
	}

	pub, pubFP, _, err := LoadSigningPublicKey(pubPath)
	if err != nil {
		return nil, err
	}

	normManFP := strings.ToLower(strings.TrimSpace(manifest.SignerFingerprint))
	if subtle.ConstantTimeCompare([]byte(pubFP), []byte(normManFP)) != 1 {
		return nil, fmt.Errorf("signer fingerprint mismatch: manifest claims %s but public key is %s", normManFP, pubFP)
	}

	if expFP := strings.ToLower(strings.TrimSpace(opts.ExpectedFingerprint)); expFP != "" {
		if subtle.ConstantTimeCompare([]byte(pubFP), []byte(expFP)) != 1 {
			return nil, fmt.Errorf("untrusted release signing key %s (expected pinned fingerprint %s)", pubFP, expFP)
		}
	}

	sigBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(manifest.Signature))
	if err != nil {
		return nil, fmt.Errorf("invalid base64 signature encoding in manifest: %w", err)
	}
	if len(sigBytes) != ed25519.SignatureSize {
		return nil, fmt.Errorf("invalid Ed25519 signature length %d", len(sigBytes))
	}
	if !ed25519.Verify(pub, manifest.SigningPayload(), sigBytes) {
		return nil, errors.New("Ed25519 release signature verification failed (manifest tampered or wrong signing key)")
	}

	if !opts.IgnorePlatform {
		if manifest.OS != runtime.GOOS || manifest.Arch != runtime.GOARCH {
			return nil, fmt.Errorf("release platform mismatch: manifest targets %s/%s, host is %s/%s",
				manifest.OS, manifest.Arch, runtime.GOOS, runtime.GOARCH)
		}
	}

	if binPath == "" {
		return nil, errors.New("binary path (--bin) is required for artifact digest verification")
	}

	actualSHA, actualSize, err := ComputeFileSHA256(binPath)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect candidate binary %s: %w", binPath, err)
	}
	if actualSize != manifest.ArtifactSize {
		return nil, fmt.Errorf("artifact byte size mismatch: expected %d bytes, got %d bytes", manifest.ArtifactSize, actualSize)
	}
	wantSHA := strings.ToLower(strings.TrimSpace(manifest.ArtifactSHA256))
	if subtle.ConstantTimeCompare([]byte(actualSHA), []byte(wantSHA)) != 1 {
		return nil, fmt.Errorf("artifact SHA-256 verification failed: expected %s, got %s", wantSHA, actualSHA)
	}

	return &VerifyResult{
		Verified:          true,
		Version:           manifest.Version,
		Commit:            manifest.Commit,
		OS:                manifest.OS,
		Arch:              manifest.Arch,
		ArtifactName:      manifest.ArtifactName,
		ArtifactSize:      manifest.ArtifactSize,
		ArtifactSHA256:    actualSHA,
		SignerFingerprint: pubFP,
		SignedAt:          manifest.CreatedAt,
	}, nil
}

func writeFileAtomic(destPath string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmpPath := fmt.Sprintf("%s.tmp.%d.%d", destPath, os.Getpid(), time.Now().UnixNano())
	if err := os.WriteFile(tmpPath, data, mode); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	_ = os.Chmod(tmpPath, mode)
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
