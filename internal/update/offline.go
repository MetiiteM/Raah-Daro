package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// BundleOptions configures generating a self-contained air-gapped offline installer archive.
type BundleOptions struct {
	BinaryPath          string
	ManifestPath        string
	PublicKeyPath       string
	ExpectedFingerprint string
	DeployDir           string
	OutputPath          string
	Force               bool
	IgnorePlatform      bool
}

// BundleSummary describes the generated air-gapped installer bundle and its SHA-256 companion file.
type BundleSummary struct {
	OutputPath        string    `json:"output_path"`
	ChecksumFile      string    `json:"checksum_file"`
	BundleSHA256      string    `json:"bundle_sha256"`
	BundleBytes       int64     `json:"bundle_bytes"`
	RootDir           string    `json:"root_dir"`
	Version           string    `json:"version"`
	OS                string    `json:"os"`
	Arch              string    `json:"arch"`
	SignerFingerprint string    `json:"signer_fingerprint"`
	FileCount         int       `json:"file_count"`
	CreatedAt         time.Time `json:"created_at"`
}

// CreateOfflineBundle packages a verified signed binary, manifest, signing public key, deploy docs/units,
// SHA256SUMS, and a zero-network install-offline.sh into an atomic .tar.gz + companion .sha256 file.
func CreateOfflineBundle(opts BundleOptions) (*BundleSummary, error) {
	outPath := strings.TrimSpace(opts.OutputPath)
	if outPath == "" {
		return nil, errors.New("bundle output path (--out) is required")
	}
	if !opts.Force {
		if _, err := os.Stat(outPath); err == nil {
			return nil, fmt.Errorf("output bundle %s already exists (pass --force to overwrite)", outPath)
		}
	}

	verified, err := VerifyArtifact(VerifyOptions{
		BinaryPath:          opts.BinaryPath,
		ManifestPath:        opts.ManifestPath,
		PublicKeyPath:       opts.PublicKeyPath,
		ExpectedFingerprint: opts.ExpectedFingerprint,
		IgnorePlatform:      opts.IgnorePlatform,
	})
	if err != nil {
		return nil, fmt.Errorf("refusing to package unverified release into offline bundle: %w", err)
	}

	binData, err := os.ReadFile(opts.BinaryPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read binary %s: %w", opts.BinaryPath, err)
	}
	manData, err := os.ReadFile(opts.ManifestPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read manifest %s: %w", opts.ManifestPath, err)
	}
	pubData, err := os.ReadFile(opts.PublicKeyPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read public key %s: %w", opts.PublicKeyPath, err)
	}

	safeVer := sanitizeToken(verified.Version)
	safeOS := sanitizeToken(verified.OS)
	safeArch := sanitizeToken(verified.Arch)
	rootDir := fmt.Sprintf("raah-daro-%s-%s-%s", safeVer, safeOS, safeArch)

	type bundleEntry struct {
		relPath string
		mode    int64
		data    []byte
	}

	entries := []bundleEntry{
		{relPath: "bin/raah-daro", mode: 0755, data: binData},
		{relPath: DefaultManifestFileName, mode: 0644, data: manData},
		{relPath: DefaultPublicKeyFileName, mode: 0644, data: pubData},
	}

	if ddir := strings.TrimSpace(opts.DeployDir); ddir != "" {
		dirInfo, statErr := os.Stat(ddir)
		if statErr != nil || !dirInfo.IsDir() {
			return nil, fmt.Errorf("deploy directory %s is missing or not a directory", ddir)
		}
		walkErr := filepath.WalkDir(ddir, func(p string, d os.DirEntry, wErr error) error {
			if wErr != nil {
				return wErr
			}
			if d.IsDir() {
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			rel, rerr := filepath.Rel(ddir, p)
			if rerr != nil {
				return rerr
			}
			relSlash := filepath.ToSlash(filepath.Clean(rel))
			if strings.HasPrefix(relSlash, "..") {
				return fmt.Errorf("unsafe deploy relative path %q", rel)
			}
			raw, rerr := os.ReadFile(p)
			if rerr != nil {
				return rerr
			}
			mode := int64(0644)
			if strings.HasSuffix(relSlash, ".sh") {
				mode = 0755
			}
			entries = append(entries, bundleEntry{
				relPath: "deploy/" + relSlash,
				mode:    mode,
				data:    raw,
			})
			return nil
		})
		if walkErr != nil {
			return nil, fmt.Errorf("failed collecting deploy files from %s: %w", ddir, walkErr)
		}
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].relPath < entries[j].relPath
	})

	var sumsBuf bytes.Buffer
	for _, e := range entries {
		sum := sha256.Sum256(e.data)
		fmt.Fprintf(&sumsBuf, "%s  %s\n", hex.EncodeToString(sum[:]), e.relPath)
	}
	entries = append(entries,
		bundleEntry{relPath: "SHA256SUMS", mode: 0644, data: sumsBuf.Bytes()},
		bundleEntry{relPath: "install-offline.sh", mode: 0755, data: []byte(offlineInstallerScript)},
	)

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].relPath < entries[j].relPath
	})

	now := time.Now().UTC().Truncate(time.Second)
	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	tw := tar.NewWriter(gzw)

	for _, e := range entries {
		hdr := &tar.Header{
			Name:     rootDir + "/" + e.relPath,
			Mode:     e.mode,
			Size:     int64(len(e.data)),
			ModTime:  now,
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			_ = tw.Close()
			_ = gzw.Close()
			return nil, fmt.Errorf("failed to write tar header for %s: %w", e.relPath, err)
		}
		if _, err := tw.Write(e.data); err != nil {
			_ = tw.Close()
			_ = gzw.Close()
			return nil, fmt.Errorf("failed to write tar body for %s: %w", e.relPath, err)
		}
	}
	if err := tw.Close(); err != nil {
		_ = gzw.Close()
		return nil, fmt.Errorf("failed to finalize offline bundle tar: %w", err)
	}
	if err := gzw.Close(); err != nil {
		return nil, fmt.Errorf("failed to finalize offline bundle gzip: %w", err)
	}

	payload := gzBuf.Bytes()
	if err := writeFileAtomic(outPath, payload, 0644); err != nil {
		return nil, fmt.Errorf("failed to write offline bundle %s: %w", outPath, err)
	}

	bundleSum := sha256.Sum256(payload)
	bundleSumHex := hex.EncodeToString(bundleSum[:])
	shaPath := outPath + ".sha256"
	shaLine := fmt.Sprintf("%s  %s\n", bundleSumHex, filepath.Base(outPath))
	if err := writeFileAtomic(shaPath, []byte(shaLine), 0644); err != nil {
		return nil, fmt.Errorf("failed to write bundle checksum file %s: %w", shaPath, err)
	}

	return &BundleSummary{
		OutputPath:        outPath,
		ChecksumFile:      shaPath,
		BundleSHA256:      bundleSumHex,
		BundleBytes:       int64(len(payload)),
		RootDir:           rootDir,
		Version:           verified.Version,
		OS:                verified.OS,
		Arch:              verified.Arch,
		SignerFingerprint: verified.SignerFingerprint,
		FileCount:         len(entries),
		CreatedAt:         now,
	}, nil
}

func sanitizeToken(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "unknown"
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
		case r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "unknown"
	}
	return out
}

const offlineInstallerScript = `#!/usr/bin/env bash
set -euo pipefail

# Raah-Daro air-gapped offline installer / upgrader.
# Never executes remote fetches (no curl/wget), never alters firewall or sysctl.

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BIN_DEST="/usr/local/bin/raah-daro"
DATA_DIR=""
HEALTH_CMD=""
ROLLBACK_CMD=""
PIN_FP=""
DRY_RUN=0
YES_FLAG=0

usage() {
  cat <<EOF
Usage: $0 [options]

Options:
  --bin-dest <path>      Target binary path (default: /usr/local/bin/raah-daro)
  --dir <node-dir>       Node data dir (enables post-swap doctor check + state log)
  --health-cmd <cmd>     Post-swap shell health check command (triggers auto-rollback on failure)
  --rollback-cmd <cmd>   Optional command to execute if auto-rollback runs
  --fingerprint <hex64>  Pinned Ed25519 release signer SPKI fingerprint
  --dry-run              Verify checksums + Ed25519 signature without modifying target binary
  --yes, -y              Apply installation non-interactively
  -h, --help             Show help
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --bin-dest)
      BIN_DEST="$2"; shift 2 ;;
    --dir)
      DATA_DIR="$2"; shift 2 ;;
    --health-cmd)
      HEALTH_CMD="$2"; shift 2 ;;
    --rollback-cmd)
      ROLLBACK_CMD="$2"; shift 2 ;;
    --fingerprint)
      PIN_FP="$2"; shift 2 ;;
    --dry-run)
      DRY_RUN=1; shift ;;
    --yes|-y)
      YES_FLAG=1; shift ;;
    -h|--help)
      usage; exit 0 ;;
    *)
      echo "Error: unknown argument '$1'" >&2
      usage >&2
      exit 2 ;;
  esac
done

BUNDLED_BIN="${SCRIPT_DIR}/bin/raah-daro"
MANIFEST="${SCRIPT_DIR}/release-manifest.json"
PUBKEY="${SCRIPT_DIR}/release-signing.pub"

if [ ! -x "$BUNDLED_BIN" ] || [ ! -f "$MANIFEST" ] || [ ! -f "$PUBKEY" ]; then
  echo "Error: incomplete offline bundle directory: ${SCRIPT_DIR}" >&2
  exit 1
fi

echo "[1/3] Checking offline SHA256SUMS integrity..."
(cd "$SCRIPT_DIR" && sha256sum -c SHA256SUMS >/dev/null)

VERIFY_ARGS=(
  update verify
  --bin "$BUNDLED_BIN"
  --manifest "$MANIFEST"
  --pub "$PUBKEY"
)
if [ -n "$PIN_FP" ]; then
  VERIFY_ARGS+=(--fingerprint "$PIN_FP")
fi

echo "[2/3] Verifying Ed25519 release signature..."
"$BUNDLED_BIN" "${VERIFY_ARGS[@]}" >/dev/null

APPLY_ARGS=(
  update apply
  --bin "$BUNDLED_BIN"
  --manifest "$MANIFEST"
  --pub "$PUBKEY"
  --target-bin "$BIN_DEST"
)
if [ -n "$PIN_FP" ]; then
  APPLY_ARGS+=(--fingerprint "$PIN_FP")
fi
if [ -n "$DATA_DIR" ]; then
  APPLY_ARGS+=(--dir "$DATA_DIR")
fi
if [ -n "$HEALTH_CMD" ]; then
  APPLY_ARGS+=(--health-cmd "$HEALTH_CMD")
fi
if [ -n "$ROLLBACK_CMD" ]; then
  APPLY_ARGS+=(--rollback-cmd "$ROLLBACK_CMD")
fi
if [ "$DRY_RUN" -eq 1 ]; then
  APPLY_ARGS+=(--dry-run)
elif [ "$YES_FLAG" -eq 1 ]; then
  APPLY_ARGS+=(--yes)
fi

echo "[3/3] Applying verified offline binary -> ${BIN_DEST}..."
"$BUNDLED_BIN" "${APPLY_ARGS[@]}"
`
