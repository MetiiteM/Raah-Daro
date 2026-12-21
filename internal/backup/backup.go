package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"raah-daro/internal/bot"
	"raah-daro/internal/forwarder"
	"raah-daro/internal/logs"
	"raah-daro/internal/panelfiles"
	"raah-daro/internal/peer"
	"raah-daro/internal/policy"
	"raah-daro/internal/store"
)

const (
	// ArchiveFormatVersion tracks the backup archive manifest schema version.
	ArchiveFormatVersion = 1
	// ManifestFileName stores file digests and expected modes inside the backup tarball.
	ManifestFileName = "backup-manifest.json"
	// EnvBackupPassphrase configures AES-256-GCM encryption/decryption passphrase via environment.
	EnvBackupPassphrase = "RAAH_DARO_BACKUP_PASSPHRASE"

	maxArchiveReadBytes  = 64 << 20
	maxMemberBytes       = 16 << 20
	maxManifestBytes     = 64 << 10
	daemonSockFileName   = "raah-daro.sock"
	preRestoreSubdirName = "backups"
)

// MemberSpec defines one archived file within a node backup.
type MemberSpec struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Mode   uint32 `json:"mode"`
	SHA256 string `json:"sha256"`
}

// Manifest records metadata and cryptographic digests for all archived files.
type Manifest struct {
	Version   int          `json:"version"`
	NodeID    string       `json:"node_id,omitempty"`
	Role      string       `json:"role,omitempty"`
	CreatedAt time.Time    `json:"created_at"`
	Encrypted bool         `json:"encrypted"`
	Files     []MemberSpec `json:"files"`
}

// CreateOptions configures creating a node state backup archive.
type CreateOptions struct {
	DataDir      string
	OutputPath   string
	Passphrase   string
	AllowPartial bool
	Force        bool
}

// BackupSummary describes a newly created backup archive without exposing file secrets.
type BackupSummary struct {
	OutputPath string       `json:"output_path"`
	ArchiveSHA string       `json:"archive_sha256"`
	ArchiveLen int64        `json:"archive_bytes"`
	Encrypted  bool         `json:"encrypted"`
	NodeID     string       `json:"node_id,omitempty"`
	Role       string       `json:"role,omitempty"`
	CreatedAt  time.Time    `json:"created_at"`
	Files      []MemberSpec `json:"files"`
}

// RestoreOptions configures verified restoration from a node backup archive.
type RestoreOptions struct {
	DataDir     string
	ArchivePath string
	Passphrase  string
	Force       bool
	DryRun      bool
}

// RestoreSummary describes an inspected or executed restore operation.
type RestoreSummary struct {
	DataDir          string       `json:"data_dir"`
	ArchivePath      string       `json:"archive_path"`
	Encrypted        bool         `json:"encrypted"`
	DryRun           bool         `json:"dry_run"`
	PreRestoreBackup string       `json:"pre_restore_backup,omitempty"`
	NodeID           string       `json:"node_id,omitempty"`
	Role             string       `json:"role,omitempty"`
	RestoredFiles    []MemberSpec `json:"restored_files"`
}

type nodeFileTemplate struct {
	name string
	mode os.FileMode
}

var trackedNodeFiles = []nodeFileTemplate{
	{name: "tunnels.yaml", mode: 0600}, {name: "managed-nodes.json", mode: 0600},
	{name: store.KeyFileName, mode: 0600},
	{name: store.CertFileName, mode: 0644},
	{name: store.NodeFileName, mode: 0600},
	{name: peer.PeersFileName, mode: 0600},
	{name: forwarder.MappingsFileName, mode: 0600},
	{name: policy.PolicyFileName, mode: 0600},
	{name: bot.BotConfigFileName, mode: 0600},
	{name: bot.BotQueueFileName, mode: 0600},
	{name: panelfiles.Config, mode: 0600},
	{name: panelfiles.Cert, mode: 0644},
	{name: panelfiles.Key, mode: 0600},
}

// Create packages critical node configuration, keys, peer pins, mappings, policy, and bot state
// into an integrity-checked tar.gz archive (and AES-256-GCM encrypted if Passphrase is set), mode 0600.
func Create(opts CreateOptions) (*BackupSummary, error) {
	dataDir := strings.TrimSpace(opts.DataDir)
	outPath := strings.TrimSpace(opts.OutputPath)
	if dataDir == "" {
		return nil, errors.New("node directory (--dir) is required")
	}
	if outPath == "" {
		return nil, errors.New("backup output path (--out) is required")
	}

	dirInfo, err := os.Stat(dataDir)
	if err != nil || !dirInfo.IsDir() {
		return nil, fmt.Errorf("node directory %s is missing or not a directory", dataDir)
	}
	if !opts.AllowPartial && !store.Exists(dataDir) {
		return nil, fmt.Errorf("complete node identity not found in %s (pass --allow-partial to archive partial directory)", dataDir)
	}

	if !opts.Force {
		if _, err := os.Stat(outPath); err == nil {
			return nil, fmt.Errorf("output file %s already exists (pass --force to overwrite)", outPath)
		}
	}

	type archivedBlob struct {
		spec MemberSpec
		data []byte
	}

	var blobs []archivedBlob
	var nodeID, role string

	for _, tmpl := range trackedNodeFiles {
		fp := filepath.Join(dataDir, tmpl.name)
		st, err := os.Lstat(fp)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("failed to stat %s: %w", fp, scrubPassError(err, opts.Passphrase))
		}
		if st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
			return nil, fmt.Errorf("refusing to archive non-regular file %s", fp)
		}
		if st.Size() > maxMemberBytes {
			return nil, fmt.Errorf("file %s exceeds %d byte backup safety limit", fp, maxMemberBytes)
		}
		raw, err := os.ReadFile(fp)
		if err != nil {
			return nil, fmt.Errorf("failed to read %s: %w", fp, scrubPassError(err, opts.Passphrase))
		}
		if tmpl.name == store.NodeFileName {
			var meta store.NodeMetadata
			if json.Unmarshal(raw, &meta) == nil {
				nodeID = meta.NodeID
				role = meta.Role
			}
		}

		sum := sha256.Sum256(raw)
		blobs = append(blobs, archivedBlob{
			spec: MemberSpec{
				Name:   tmpl.name,
				Size:   int64(len(raw)),
				Mode:   uint32(tmpl.mode),
				SHA256: hex.EncodeToString(sum[:]),
			},
			data: raw,
		})
	}

	if len(blobs) == 0 {
		return nil, fmt.Errorf("no Raah-Daro state files found to back up in %s", dataDir)
	}

	now := time.Now().UTC()
	manifest := Manifest{
		Version:   ArchiveFormatVersion,
		NodeID:    nodeID,
		Role:      role,
		CreatedAt: now,
		Encrypted: opts.Passphrase != "",
		Files:     make([]MemberSpec, 0, len(blobs)),
	}
	for _, b := range blobs {
		manifest.Files = append(manifest.Files, b.spec)
	}

	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("failed to serialize backup manifest: %w", err)
	}

	var tarBuf bytes.Buffer
	gzw := gzip.NewWriter(&tarBuf)
	tw := tar.NewWriter(gzw)

	writeTarEntry := func(name string, mode int64, body []byte) error {
		hdr := &tar.Header{
			Name:     name,
			Mode:     mode,
			Size:     int64(len(body)),
			ModTime:  now,
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		_, err := tw.Write(body)
		return err
	}

	if err := writeTarEntry(ManifestFileName, 0600, manifestBytes); err != nil {
		_ = tw.Close()
		_ = gzw.Close()
		return nil, fmt.Errorf("failed to write manifest into archive: %w", err)
	}
	for _, b := range blobs {
		if err := writeTarEntry(b.spec.Name, int64(b.spec.Mode), b.data); err != nil {
			_ = tw.Close()
			_ = gzw.Close()
			return nil, fmt.Errorf("failed to write %s into archive: %w", b.spec.Name, err)
		}
	}
	if err := tw.Close(); err != nil {
		_ = gzw.Close()
		return nil, fmt.Errorf("failed to finalize tar stream: %w", err)
	}
	if err := gzw.Close(); err != nil {
		return nil, fmt.Errorf("failed to finalize gzip stream: %w", err)
	}

	finalPayload := tarBuf.Bytes()
	if opts.Passphrase != "" {
		enc, err := EncryptArchive(finalPayload, opts.Passphrase)
		if err != nil {
			return nil, scrubPassError(err, opts.Passphrase)
		}
		finalPayload = enc
	}

	if err := os.MkdirAll(filepath.Dir(outPath), 0700); err != nil {
		return nil, fmt.Errorf("failed to create backup destination directory: %w", err)
	}
	tmpPath := outPath + ".tmp"
	if err := os.WriteFile(tmpPath, finalPayload, 0600); err != nil {
		return nil, fmt.Errorf("failed to write temporary backup file: %w", err)
	}
	_ = os.Chmod(tmpPath, 0600)
	if err := os.Rename(tmpPath, outPath); err != nil {
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("failed to commit backup archive %s: %w", outPath, err)
	}

	archSum := sha256.Sum256(finalPayload)
	return &BackupSummary{
		OutputPath: outPath,
		ArchiveSHA: hex.EncodeToString(archSum[:]),
		ArchiveLen: int64(len(finalPayload)),
		Encrypted:  manifest.Encrypted,
		NodeID:     manifest.NodeID,
		Role:       manifest.Role,
		CreatedAt:  now,
		Files:      manifest.Files,
	}, nil
}

type decodedArchive struct {
	manifest  Manifest
	encrypted bool
	contents  map[string][]byte
}

func readAndVerifyArchive(archivePath, passphrase string) (*decodedArchive, error) {
	st, err := os.Stat(archivePath)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect backup archive %s: %w", archivePath, err)
	}
	if st.Size() > maxArchiveReadBytes {
		return nil, fmt.Errorf("backup archive %s exceeds %d bytes safety limit", archivePath, maxArchiveReadBytes)
	}

	raw, err := os.ReadFile(archivePath)
	if err != nil {
		return nil, fmt.Errorf("failed to read backup archive %s: %w", archivePath, err)
	}

	encrypted := IsEncryptedArchive(raw)
	gzPayload := raw
	if encrypted {
		dec, derr := DecryptArchive(raw, passphrase)
		if derr != nil {
			return nil, scrubPassError(derr, passphrase)
		}
		gzPayload = dec
	}

	compressed := bytes.NewReader(gzPayload)
	gzr, err := gzip.NewReader(compressed)
	if err != nil {
		return nil, fmt.Errorf("invalid backup gzip payload: %w", err)
	}
	defer gzr.Close()

	// Bound the entire stream, including hidden tar metadata. Allow every
	// tracked file at its maximum size plus the manifest and tar framing.
	gzr.Multistream(false)
	limited := &io.LimitedReader{R: gzr, N: int64(len(trackedNodeFiles))*maxMemberBytes + maxManifestBytes + (1 << 20)}
	tr := tar.NewReader(limited)
	files := make(map[string][]byte)
	var manifestBytes []byte

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("corrupt backup tar stream: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			return nil, fmt.Errorf("backup contains unsafe non-regular entry %q", hdr.Name)
		}
		// Match literal names. Cleaning first would accept aliases like x/../node.json.
		cleanName := hdr.Name
		if !isAllowedMemberName(cleanName) {
			return nil, fmt.Errorf("backup contains unexpected entry %q", cleanName)
		}
		if hdr.Size < 0 || hdr.Size > maxMemberBytes || (cleanName == ManifestFileName && hdr.Size > maxManifestBytes) {
			return nil, fmt.Errorf("backup member %q has invalid size %d", cleanName, hdr.Size)
		}

		if _, dup := files[cleanName]; dup || (cleanName == ManifestFileName && manifestBytes != nil) {
			return nil, fmt.Errorf("duplicate member %q in backup archive", cleanName)
		}
		data := make([]byte, hdr.Size)
		if _, err := io.ReadFull(tr, data); err != nil {
			return nil, fmt.Errorf("failed reading member %q: %w", cleanName, err)
		}
		if cleanName == ManifestFileName {
			manifestBytes = data
		} else {
			files[cleanName] = data
		}
	}

	// tar EOF can precede validation of the gzip CRC and footer.
	if n, err := io.Copy(io.Discard, limited); err != nil || n != 0 || limited.N == 0 || compressed.Len() != 0 {
		return nil, errors.New("invalid backup gzip trailer or unexpected trailing data")
	}
	if len(manifestBytes) == 0 {
		return nil, fmt.Errorf("backup archive is missing required %s", ManifestFileName)
	}

	var manifest Manifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return nil, fmt.Errorf("failed to parse %s: %w", ManifestFileName, err)
	}
	if manifest.Version != ArchiveFormatVersion {
		return nil, fmt.Errorf("unsupported backup manifest version %d", manifest.Version)
	}
	if len(files) == 0 || len(manifest.Files) != len(files) {
		return nil, fmt.Errorf("backup member count mismatch: manifest=%d actual=%d", len(manifest.Files), len(files))
	}

	seen := make(map[string]bool, len(files))
	for _, spec := range manifest.Files {
		if seen[spec.Name] {
			return nil, fmt.Errorf("duplicate manifest entry %q", spec.Name)
		}
		seen[spec.Name] = true
		body, ok := files[spec.Name]
		if !ok {
			return nil, fmt.Errorf("backup missing declared file %s", spec.Name)
		}
		if int64(len(body)) != spec.Size {
			return nil, fmt.Errorf("size mismatch for %s (manifest=%d actual=%d)", spec.Name, spec.Size, len(body))
		}
		sum := sha256.Sum256(body)
		if !strings.EqualFold(hex.EncodeToString(sum[:]), spec.SHA256) {
			return nil, fmt.Errorf("SHA-256 verification failed for %s (corrupt or tampered backup)", spec.Name)
		}
	}

	return &decodedArchive{
		manifest:  manifest,
		encrypted: encrypted,
		contents:  files,
	}, nil
}

// Inspect verifies a backup archive's decryption, paths, and member SHA-256 digests without modifying disk.
func Inspect(archivePath, passphrase string) (*Manifest, bool, error) {
	dec, err := readAndVerifyArchive(strings.TrimSpace(archivePath), passphrase)
	if err != nil {
		return nil, false, err
	}
	return &dec.manifest, dec.encrypted, nil
}

// Restore verifies a backup archive, preserves a pre-restore safety snapshot of any existing node state,
// and restores all node files atomically with strict 0600/0644/0700 permissions.
func Restore(opts RestoreOptions) (*RestoreSummary, error) {
	dataDir := strings.TrimSpace(opts.DataDir)
	archPath := strings.TrimSpace(opts.ArchivePath)
	if dataDir == "" {
		return nil, errors.New("destination node directory (--dir) is required")
	}
	if archPath == "" {
		return nil, errors.New("backup archive path (--in) is required")
	}

	dec, err := readAndVerifyArchive(archPath, opts.Passphrase)
	if err != nil {
		return nil, err
	}

	res := &RestoreSummary{
		DataDir:       dataDir,
		ArchivePath:   archPath,
		Encrypted:     dec.encrypted,
		DryRun:        opts.DryRun,
		NodeID:        dec.manifest.NodeID,
		Role:          dec.manifest.Role,
		RestoredFiles: dec.manifest.Files,
	}

	if opts.DryRun {
		return res, nil
	}

	// Refuse restoring live config under an active daemon unless --force is explicit.
	sockPath := filepath.Join(dataDir, daemonSockFileName)
	if conn, dialErr := net.DialTimeout("unix", sockPath, 300*time.Millisecond); dialErr == nil {
		_ = conn.Close()
		if !opts.Force {
			return nil, fmt.Errorf("a running Raah-Daro daemon was detected on %s; stop it before restoring or pass --force", sockPath)
		}
	}

	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return nil, fmt.Errorf("failed to create destination directory %s: %w", dataDir, err)
	}
	_ = os.Chmod(dataDir, 0700)

	// Automatically capture a pre-restore rollback snapshot whenever destination already holds state.
	if hasExistingNodeState(dataDir) {
		bakDir := filepath.Join(dataDir, preRestoreSubdirName)
		if err := os.MkdirAll(bakDir, 0700); err != nil {
			return nil, fmt.Errorf("failed to create pre-restore backup dir %s: %w", bakDir, err)
		}
		_ = os.Chmod(bakDir, 0700)

		bakExt := ".tar.gz"
		if opts.Passphrase != "" {
			bakExt = ".rdbak"
		}
		bakPath := filepath.Join(bakDir, fmt.Sprintf("pre-restore-%s%s", time.Now().UTC().Format("20060102T150405.000000Z"), bakExt))
		bakSummary, berr := Create(CreateOptions{
			DataDir:      dataDir,
			OutputPath:   bakPath,
			Passphrase:   opts.Passphrase,
			AllowPartial: true,
			Force:        true,
		})
		if berr != nil {
			return nil, fmt.Errorf("aborting restore because pre-restore safety snapshot failed: %w", berr)
		}
		res.PreRestoreBackup = bakSummary.OutputPath
	}

	// Commit restored files atomically with enforced permissions.
	for _, spec := range dec.manifest.Files {
		body := dec.contents[spec.Name]
		mode := enforceFileMode(spec.Name, spec.Mode)
		destPath := filepath.Join(dataDir, spec.Name)
		tmpPath := destPath + ".restore.tmp"
		if err := os.WriteFile(tmpPath, body, mode); err != nil {
			_ = os.Remove(tmpPath)
			return nil, fmt.Errorf("failed to write %s during restore: %w", destPath, err)
		}
		_ = os.Chmod(tmpPath, mode)
		if err := os.Rename(tmpPath, destPath); err != nil {
			_ = os.Remove(tmpPath)
			return nil, fmt.Errorf("failed to commit restored file %s: %w", destPath, err)
		}
	}

	return res, nil
}

func isAllowedMemberName(name string) bool {
	if name == ManifestFileName {
		return true
	}
	for _, t := range trackedNodeFiles {
		if t.name == name {
			return true
		}
	}
	return false
}

func enforceFileMode(name string, archivedMode uint32) os.FileMode {
	for _, t := range trackedNodeFiles {
		if t.name == name {
			return t.mode
		}
	}
	if archivedMode == 0644 {
		return 0644
	}
	return 0600
}

func hasExistingNodeState(dataDir string) bool {
	for _, t := range trackedNodeFiles {
		if _, err := os.Stat(filepath.Join(dataDir, t.name)); err == nil {
			return true
		}
	}
	return false
}

func scrubPassError(err error, passphrase string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if len(passphrase) >= 2 {
		msg = strings.ReplaceAll(msg, passphrase, "[REDACTED]")
	}
	return errors.New(logs.Redact(msg))
}
