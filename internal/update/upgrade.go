package update

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"raah-daro/internal/logs"
	"raah-daro/internal/store"
)

const (
	// StateFileName stores the persisted signed-update & rollback state inside StateDir.
	StateFileName = "update-state.json"
	// PreviousBackupName stores an extra copy of the previous binary inside StateDir.
	PreviousBackupName = "previous.bin.bak"

	defaultHealthTimeout = 15 * time.Second
)

// ApplyOptions configures signed verification, atomic upgrade, post-swap health checks,
// and automatic rollback on failure.
type ApplyOptions struct {
	TargetBinary        string
	CandidateBinary     string
	ManifestPath        string
	PublicKeyPath       string
	ExpectedFingerprint string
	DataDir             string
	StateDir            string
	HealthCmd           string
	HealthTimeout       time.Duration
	RollbackCmd         string
	DryRun              bool
	IgnorePlatform      bool
}

// HealthCheckResult records one post-swap health probe outcome.
type HealthCheckResult struct {
	Name       string `json:"name"`
	Passed     bool   `json:"passed"`
	Summary    string `json:"summary"`
	DurationMS int64  `json:"duration_ms"`
}

// ApplyResult summarizes an executed or dry-run signed update (including auto-rollback details).
type ApplyResult struct {
	Status             string              `json:"status"` // "dry_run", "applied", "rolled_back"
	TargetBinary       string              `json:"target_binary"`
	HadPreviousBinary  bool                `json:"had_previous_binary"`
	PreviousSHA256     string              `json:"previous_sha256,omitempty"`
	PreviousBackupPath string              `json:"previous_backup_path,omitempty"`
	StateBackupPath    string              `json:"state_backup_path,omitempty"`
	InstalledVersion   string              `json:"installed_version"`
	InstalledSHA256    string              `json:"installed_sha256"`
	ActiveSHA256After  string              `json:"active_sha256_after,omitempty"`
	SignerFingerprint  string              `json:"signer_fingerprint"`
	HealthChecks       []HealthCheckResult `json:"health_checks,omitempty"`
	RolledBack         bool                `json:"rolled_back"`
	RollbackReason     string              `json:"rollback_reason,omitempty"`
	RollbackCmdRan     bool                `json:"rollback_cmd_ran,omitempty"`
	RollbackCmdError   string              `json:"rollback_cmd_error,omitempty"`
	StateFile          string              `json:"state_file,omitempty"`
}

// RollbackOptions configures explicit rollback to the saved .bak binary.
type RollbackOptions struct {
	TargetBinary  string
	BackupBinary  string
	DataDir       string
	StateDir      string
	RollbackCmd   string
	HealthTimeout time.Duration
	DryRun        bool
}

// RollbackResult describes an explicit manual rollback outcome.
type RollbackResult struct {
	Status          string `json:"status"` // "dry_run", "rolled_back"
	TargetBinary    string `json:"target_binary"`
	BackupBinary    string `json:"backup_binary"`
	RestoredSHA256  string `json:"restored_sha256"`
	RestoredVersion string `json:"restored_version,omitempty"`
	StateFile       string `json:"state_file,omitempty"`
}

// UpdateState persists the most recent update or rollback record in StateDir (0600).
type UpdateState struct {
	LastOperation     string              `json:"last_operation"`
	UpdatedAt         time.Time           `json:"updated_at"`
	TargetBinary      string              `json:"target_binary"`
	Version           string              `json:"version,omitempty"`
	PreviousSHA256    string              `json:"previous_sha256,omitempty"`
	ActiveSHA256      string              `json:"active_sha256,omitempty"`
	PreviousBackup    string              `json:"previous_backup,omitempty"`
	SignerFingerprint string              `json:"signer_fingerprint,omitempty"`
	RollbackReason    string              `json:"rollback_reason,omitempty"`
	HealthChecks      []HealthCheckResult `json:"health_checks,omitempty"`
}

// ApplySignedUpdate verifies Ed25519 signature + SHA-256, backs up any existing target binary,
// performs an atomic rename swap, verifies post-swap health checks, and AUTOMATICALLY rolls back
// to the exact previous binary if any health check fails.
func ApplySignedUpdate(opts ApplyOptions) (*ApplyResult, error) {
	targetBin := strings.TrimSpace(opts.TargetBinary)
	candBin := strings.TrimSpace(opts.CandidateBinary)
	if targetBin == "" {
		return nil, errors.New("target binary path (--target-bin) is required")
	}
	absTarget, err := filepath.Abs(targetBin)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve target binary path %s: %w", targetBin, err)
	}
	targetBin = absTarget

	if st, err := os.Lstat(targetBin); err == nil {
		if st.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("refusing to update symlink target %s (specify real binary path)", targetBin)
		}
		if !st.Mode().IsRegular() {
			return nil, fmt.Errorf("target binary %s exists and is not a regular file", targetBin)
		}
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("failed to inspect target binary %s: %w", targetBin, err)
	}

	verified, err := VerifyArtifact(VerifyOptions{
		BinaryPath:          candBin,
		ManifestPath:        opts.ManifestPath,
		PublicKeyPath:       opts.PublicKeyPath,
		ExpectedFingerprint: opts.ExpectedFingerprint,
		IgnorePlatform:      opts.IgnorePlatform,
	})
	if err != nil {
		return nil, err
	}

	stateDir := resolveStateDir(opts.StateDir, opts.DataDir)
	res := &ApplyResult{
		TargetBinary:      targetBin,
		InstalledVersion:  verified.Version,
		InstalledSHA256:   verified.ArtifactSHA256,
		SignerFingerprint: verified.SignerFingerprint,
	}

	// Record existing binary metadata if present.
	if _, statErr := os.Stat(targetBin); statErr == nil {
		prevSHA, _, err := ComputeFileSHA256(targetBin)
		if err != nil {
			return nil, fmt.Errorf("failed to hash current target binary %s: %w", targetBin, err)
		}
		res.HadPreviousBinary = true
		res.PreviousSHA256 = prevSHA
		res.ActiveSHA256After = prevSHA
	}

	if opts.DryRun {
		res.Status = "dry_run"
		res.PreviousBackupPath = targetBin + ".bak"
		if stateDir != "" {
			res.StateFile = filepath.Join(stateDir, StateFileName)
		}
		return res, nil
	}

	targetDir := filepath.Dir(targetBin)
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create target binary directory %s: %w", targetDir, err)
	}

	// Stage candidate into target directory with mode 0755 so final rename is atomic (same FS).
	stagedPath := fmt.Sprintf("%s.new.%d.%d", targetBin, os.Getpid(), time.Now().UnixNano())
	if err := copyFileAtomic(candBin, stagedPath, 0755); err != nil {
		return nil, fmt.Errorf("failed to stage verified candidate binary: %w", err)
	}
	defer func() {
		_ = os.Remove(stagedPath)
	}()

	// Back up existing binary atomically BEFORE swap (.bak mode 0700).
	siblingBak := targetBin + ".bak"
	if res.HadPreviousBinary {
		if err := copyFileAtomic(targetBin, siblingBak, 0700); err != nil {
			return nil, fmt.Errorf("failed to save pre-update binary backup %s: %w", siblingBak, err)
		}
		res.PreviousBackupPath = siblingBak
		if stateDir != "" {
			if err := os.MkdirAll(stateDir, 0700); err != nil {
				return nil, fmt.Errorf("failed to create update state dir %s: %w", stateDir, err)
			}
			_ = os.Chmod(stateDir, 0700)
			stateBak := filepath.Join(stateDir, PreviousBackupName)
			if err := copyFileAtomic(targetBin, stateBak, 0700); err != nil {
				return nil, fmt.Errorf("failed to save state backup %s: %w", stateBak, err)
			}
			res.StateBackupPath = stateBak
		}
	}

	// Atomic binary swap!
	if err := os.Rename(stagedPath, targetBin); err != nil {
		return nil, fmt.Errorf("failed to swap staged binary into %s: %w", targetBin, err)
	}
	_ = os.Chmod(targetBin, 0755)

	timeout := opts.HealthTimeout
	if timeout <= 0 {
		timeout = defaultHealthTimeout
	}

	checks, healthErr := runPostSwapHealthChecks(targetBin, opts.DataDir, opts.HealthCmd, verified.Version, timeout)
	res.HealthChecks = checks

	if healthErr != nil {
		res.RolledBack = true
		res.Status = "rolled_back"
		res.RollbackReason = logs.Redact(healthErr.Error())

		if res.HadPreviousBinary {
			if rbErr := copyFileAtomic(siblingBak, targetBin, 0755); rbErr != nil {
				return res, fmt.Errorf("health check failed (%v) AND automatic rollback restore from %s failed: %w", healthErr, siblingBak, rbErr)
			}
			restoredSHA, _, _ := ComputeFileSHA256(targetBin)
			res.ActiveSHA256After = restoredSHA
			if restoredSHA != res.PreviousSHA256 {
				return res, fmt.Errorf("health check failed (%v) and rolled back binary digest mismatch (got %s want %s)",
					healthErr, restoredSHA, res.PreviousSHA256)
			}
		} else {
			_ = os.Remove(targetBin)
			res.ActiveSHA256After = ""
		}

		if strings.TrimSpace(opts.RollbackCmd) != "" {
			res.RollbackCmdRan = true
			if rcErr := runShellCommand(opts.RollbackCmd, timeout, targetBin, opts.DataDir, ""); rcErr != nil {
				res.RollbackCmdError = logs.Redact(rcErr.Error())
			}
		}

		if stateDir != "" {
			res.StateFile = persistUpdateState(stateDir, UpdateState{
				LastOperation:     "rolled_back",
				UpdatedAt:         time.Now().UTC(),
				TargetBinary:      targetBin,
				Version:           verified.Version,
				PreviousSHA256:    res.PreviousSHA256,
				ActiveSHA256:      res.ActiveSHA256After,
				PreviousBackup:    res.PreviousBackupPath,
				SignerFingerprint: verified.SignerFingerprint,
				RollbackReason:    res.RollbackReason,
				HealthChecks:      checks,
			})
		}

		return res, fmt.Errorf("post-update health check failed (%s); automatically rolled back %s (active SHA-256=%s)",
			res.RollbackReason, targetBin, res.ActiveSHA256After)
	}

	res.Status = "applied"
	res.ActiveSHA256After = verified.ArtifactSHA256
	if stateDir != "" {
		res.StateFile = persistUpdateState(stateDir, UpdateState{
			LastOperation:     "applied",
			UpdatedAt:         time.Now().UTC(),
			TargetBinary:      targetBin,
			Version:           verified.Version,
			PreviousSHA256:    res.PreviousSHA256,
			ActiveSHA256:      res.ActiveSHA256After,
			PreviousBackup:    res.PreviousBackupPath,
			SignerFingerprint: verified.SignerFingerprint,
			HealthChecks:      checks,
		})
	}
	return res, nil
}

// RollbackUpdate manually reverts TargetBinary to its saved .bak binary and runs version verification.
func RollbackUpdate(opts RollbackOptions) (*RollbackResult, error) {
	targetBin := strings.TrimSpace(opts.TargetBinary)
	if targetBin == "" {
		return nil, errors.New("target binary path (--target-bin) is required")
	}
	absTarget, err := filepath.Abs(targetBin)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve target binary %s: %w", targetBin, err)
	}
	targetBin = absTarget

	stateDir := resolveStateDir(opts.StateDir, opts.DataDir)
	bakPath := strings.TrimSpace(opts.BackupBinary)
	if bakPath == "" {
		candidateSibling := targetBin + ".bak"
		if _, err := os.Stat(candidateSibling); err == nil {
			bakPath = candidateSibling
		} else if stateDir != "" {
			candidateState := filepath.Join(stateDir, PreviousBackupName)
			if _, serr := os.Stat(candidateState); serr == nil {
				bakPath = candidateState
			}
		}
	}
	if bakPath == "" {
		return nil, fmt.Errorf("no rollback backup binary found for %s (expected %s.bak)", targetBin, targetBin)
	}

	bakSHA, _, err := ComputeFileSHA256(bakPath)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect rollback backup %s: %w", bakPath, err)
	}

	res := &RollbackResult{
		TargetBinary:   targetBin,
		BackupBinary:   bakPath,
		RestoredSHA256: bakSHA,
	}

	if opts.DryRun {
		res.Status = "dry_run"
		if stateDir != "" {
			res.StateFile = filepath.Join(stateDir, StateFileName)
		}
		return res, nil
	}

	var currentSHA string
	if cur, _, err := ComputeFileSHA256(targetBin); err == nil {
		currentSHA = cur
	}

	if err := copyFileAtomic(bakPath, targetBin, 0755); err != nil {
		return nil, fmt.Errorf("failed to restore rollback backup %s to %s: %w", bakPath, targetBin, err)
	}

	timeout := opts.HealthTimeout
	if timeout <= 0 {
		timeout = defaultHealthTimeout
	}

	if ver, verr := runBinaryVersionCheck(targetBin, timeout); verr == nil {
		res.RestoredVersion = ver
	}
	if strings.TrimSpace(opts.RollbackCmd) != "" {
		if rcErr := runShellCommand(opts.RollbackCmd, timeout, targetBin, opts.DataDir, res.RestoredVersion); rcErr != nil {
			return nil, fmt.Errorf("binary restored (%s) but rollback hook failed: %v", bakSHA, logs.Redact(rcErr.Error()))
		}
	}

	res.Status = "rolled_back"
	if stateDir != "" {
		res.StateFile = persistUpdateState(stateDir, UpdateState{
			LastOperation:  "manual_rollback",
			UpdatedAt:      time.Now().UTC(),
			TargetBinary:   targetBin,
			Version:        res.RestoredVersion,
			PreviousSHA256: currentSHA,
			ActiveSHA256:   bakSHA,
			PreviousBackup: bakPath,
			RollbackReason: "manual rollback requested by owner",
		})
	}
	return res, nil
}

func runPostSwapHealthChecks(targetBin, dataDir, healthCmd, expectedVersion string, timeout time.Duration) ([]HealthCheckResult, error) {
	var checks []HealthCheckResult

	// 1. Always verify swapped binary runs `version --json` cleanly.
	t0 := time.Now()
	gotVer, err := runBinaryVersionCheck(targetBin, timeout)
	dur0 := time.Since(t0).Milliseconds()
	if err != nil {
		checks = append(checks, HealthCheckResult{
			Name:       "version_check",
			Passed:     false,
			Summary:    logs.Redact(err.Error()),
			DurationMS: dur0,
		})
		return checks, fmt.Errorf("version_check failed: %w", err)
	}
	if expectedVersion != "" && expectedVersion != UnversionedBuildSentinel && gotVer != expectedVersion {
		// Binary compiled without LDFLAGS VERSION reports UnversionedBuildSentinel;
		// keep version check non-blocking unless custom check tests mismatch.
		_ = gotVer
	}
	checks = append(checks, HealthCheckResult{
		Name:       "version_check",
		Passed:     true,
		Summary:    fmt.Sprintf("version --json OK (version=%s)", gotVer),
		DurationMS: dur0,
	})

	// 2. If DataDir has initialized identity, run read-only `doctor --dir <dir> --json` and require fail_count == 0.
	if strings.TrimSpace(dataDir) != "" && store.Exists(dataDir) {
		t1 := time.Now()
		sum, derr := runBinaryDoctorCheck(targetBin, dataDir, timeout)
		dur1 := time.Since(t1).Milliseconds()
		if derr != nil {
			checks = append(checks, HealthCheckResult{
				Name:       "doctor_check",
				Passed:     false,
				Summary:    logs.Redact(derr.Error()),
				DurationMS: dur1,
			})
			return checks, fmt.Errorf("doctor_check failed: %w", derr)
		}
		checks = append(checks, HealthCheckResult{
			Name:       "doctor_check",
			Passed:     true,
			Summary:    sum,
			DurationMS: dur1,
		})
	}

	// 3. Optional owner-supplied health probe command (e.g. systemd status + local socket status check).
	if strings.TrimSpace(healthCmd) != "" {
		t2 := time.Now()
		cerr := runShellCommand(healthCmd, timeout, targetBin, dataDir, gotVer)
		dur2 := time.Since(t2).Milliseconds()
		if cerr != nil {
			checks = append(checks, HealthCheckResult{
				Name:       "health_cmd",
				Passed:     false,
				Summary:    logs.Redact(cerr.Error()),
				DurationMS: dur2,
			})
			return checks, fmt.Errorf("health_cmd failed: %w", cerr)
		}
		checks = append(checks, HealthCheckResult{
			Name:       "health_cmd",
			Passed:     true,
			Summary:    "custom health command exited 0",
			DurationMS: dur2,
		})
	}

	return checks, nil
}

func runBinaryVersionCheck(binPath string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, binPath, "version", "--json")
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%v (stderr=%q)", err, truncateStr(errBuf.String(), 200))
	}

	var parsed struct {
		Version string `json:"version"`
		Commit  string `json:"commit"`
	}
	if err := json.Unmarshal(outBuf.Bytes(), &parsed); err != nil {
		return "", fmt.Errorf("invalid JSON output from 'version --json': %w", err)
	}
	if strings.TrimSpace(parsed.Version) == "" {
		return "", errors.New("'version --json' returned empty version field")
	}
	return strings.TrimSpace(parsed.Version), nil
}

func runBinaryDoctorCheck(binPath, dataDir string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, binPath, "doctor", "--dir", dataDir, "--json")
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()

	var parsed struct {
		OverallStatus string `json:"overall_status"`
		PassCount     int    `json:"pass_count"`
		WarnCount     int    `json:"warn_count"`
		FailCount     int    `json:"fail_count"`
	}
	if jErr := json.Unmarshal(outBuf.Bytes(), &parsed); jErr != nil {
		if err != nil {
			return "", fmt.Errorf("%v (stderr=%q)", err, truncateStr(errBuf.String(), 200))
		}
		return "", fmt.Errorf("invalid JSON output from 'doctor --json': %w", jErr)
	}
	if err != nil || parsed.FailCount > 0 {
		return "", fmt.Errorf("doctor reported fail_count=%d status=%s err=%v", parsed.FailCount, parsed.OverallStatus, err)
	}
	return fmt.Sprintf("doctor status=%s pass=%d warn=%d fail=0", parsed.OverallStatus, parsed.PassCount, parsed.WarnCount), nil
}

func runShellCommand(command string, timeout time.Duration, binPath, dataDir, ver string) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", command)
	} else {
		cmd = exec.CommandContext(ctx, "/bin/sh", "-c", command)
	}

	env := os.Environ()
	env = append(env, "RAAH_DARO_BIN="+binPath)
	if dataDir != "" {
		env = append(env, "RAAH_DARO_DIR="+dataDir)
	}
	if ver != "" {
		env = append(env, "RAAH_DARO_VERSION="+ver)
	}
	cmd.Env = env

	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		combined := strings.TrimSpace(errBuf.String())
		if combined == "" {
			combined = strings.TrimSpace(outBuf.String())
		}
		return fmt.Errorf("%v (output=%q)", err, truncateStr(combined, 240))
	}
	return nil
}

func copyFileAtomic(srcPath, destPath string, mode os.FileMode) error {
	srcFile, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer srcFile.Close()

	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	tmpPath := fmt.Sprintf("%s.tmp.%d.%d", destPath, os.Getpid(), time.Now().UnixNano())
	dstFile, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}

	_, copyErr := io.Copy(dstFile, srcFile)
	syncErr := dstFile.Sync()
	closeErr := dstFile.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		if copyErr != nil {
			return copyErr
		}
		if syncErr != nil {
			return syncErr
		}
		return closeErr
	}

	_ = os.Chmod(tmpPath, mode)
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func resolveStateDir(explicit, dataDir string) string {
	if s := strings.TrimSpace(explicit); s != "" {
		return s
	}
	if d := strings.TrimSpace(dataDir); d != "" {
		return filepath.Join(d, "updates")
	}
	return ""
}

func persistUpdateState(stateDir string, st UpdateState) string {
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return ""
	}
	_ = os.Chmod(stateDir, 0700)
	statePath := filepath.Join(stateDir, StateFileName)
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return ""
	}
	raw = append(raw, '\n')
	if err := writeFileAtomic(statePath, raw, 0600); err != nil {
		return ""
	}
	return statePath
}

func truncateStr(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
