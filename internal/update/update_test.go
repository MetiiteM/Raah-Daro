package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeMockBinary(t *testing.T, path, version string, versionShouldFail bool) {
	t.Helper()
	var body string
	if versionShouldFail {
		body = "#!/bin/sh\necho 'simulated crash' >&2\nexit 42\n"
	} else {
		body = "#!/bin/sh\nif [ \"$1\" = \"version\" ]; then\n  printf '{\"version\":\"%s\",\"commit\":\"test\"}\\n'\n  exit 0\nfi\nexit 0\n"
		body = strings.ReplaceAll(body, "%s", version)
	}
	if err := os.WriteFile(path, []byte(body), 0755); err != nil {
		t.Fatalf("writeMockBinary %s: %v", path, err)
	}
	_ = os.Chmod(path, 0755)
}

func TestKeygenSignVerifyAndTamperRejections(t *testing.T) {
	dir := t.TempDir()
	privPath := filepath.Join(dir, "release.key")
	pubPath := filepath.Join(dir, "release.pub")

	info, err := GenerateSigningKeyPair(KeygenOptions{
		PrivateKeyPath: privPath,
		PublicKeyPath:  pubPath,
	})
	if err != nil {
		t.Fatalf("GenerateSigningKeyPair: %v", err)
	}
	if len(info.Fingerprint) != 64 || len(info.KeyID) != 32 {
		t.Fatalf("unexpected key info: %+v", info)
	}
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(privPath); err != nil || st.Mode().Perm() != 0600 {
			t.Fatalf("expected private key 0600, got %v err=%v", st.Mode().Perm(), err)
		}
	}

	binPath := filepath.Join(dir, "raah-daro-v1")
	if err := os.WriteFile(binPath, []byte("ELF-MOCK-BINARY-PAYLOAD-V1"), 0755); err != nil {
		t.Fatalf("write binary: %v", err)
	}
	manPath := filepath.Join(dir, "release-manifest.json")

	man, err := SignArtifact(SignOptions{
		BinaryPath:     binPath,
		PrivateKeyPath: privPath,
		OutputPath:     manPath,
		Version:        "0.7.0",
		Commit:         "abc1234",
	})
	if err != nil {
		t.Fatalf("SignArtifact: %v", err)
	}

	res, err := VerifyArtifact(VerifyOptions{
		BinaryPath:          binPath,
		ManifestPath:        manPath,
		PublicKeyPath:       pubPath,
		ExpectedFingerprint: info.Fingerprint,
	})
	if err != nil || !res.Verified || res.Version != "0.7.0" {
		t.Fatalf("VerifyArtifact valid failed: res=%+v err=%v", res, err)
	}

	// 1. Wrong pinned fingerprint MUST fail
	if _, err := VerifyArtifact(VerifyOptions{
		BinaryPath:          binPath,
		ManifestPath:        manPath,
		PublicKeyPath:       pubPath,
		ExpectedFingerprint: strings.Repeat("0", 64),
	}); err == nil {
		t.Fatal("expected mismatched expected fingerprint to fail")
	}

	// 2. Wrong signing public key MUST fail
	wrongPriv := filepath.Join(dir, "wrong.key")
	wrongPub := filepath.Join(dir, "wrong.pub")
	if _, err := GenerateSigningKeyPair(KeygenOptions{PrivateKeyPath: wrongPriv, PublicKeyPath: wrongPub}); err != nil {
		t.Fatalf("keygen wrong: %v", err)
	}
	if _, err := VerifyArtifact(VerifyOptions{
		BinaryPath:    binPath,
		ManifestPath:  manPath,
		PublicKeyPath: wrongPub,
	}); err == nil {
		t.Fatal("expected verification with wrong public key to fail")
	}

	// 3. 1-byte tampered binary MUST fail SHA-256 check
	tamperedBin := filepath.Join(dir, "raah-daro-tampered")
	_ = os.WriteFile(tamperedBin, []byte("ELF-MOCK-BINARY-PAYLOAD-V2"), 0755)
	if _, err := VerifyArtifact(VerifyOptions{
		BinaryPath:    tamperedBin,
		ManifestPath:  manPath,
		PublicKeyPath: pubPath,
	}); err == nil {
		t.Fatal("expected tampered binary to fail SHA-256 check")
	}

	// 4. Tampered manifest metadata without re-signing MUST fail Ed25519 signature
	manCopy := *man
	manCopy.Version = "9.9.9-evil"
	tamperedManPath := filepath.Join(dir, "tampered-manifest.json")
	rawTampered, _ := json.MarshalIndent(manCopy, "", "  ")
	_ = os.WriteFile(tamperedManPath, rawTampered, 0644)
	if _, err := VerifyArtifact(VerifyOptions{
		BinaryPath:    binPath,
		ManifestPath:  tamperedManPath,
		PublicKeyPath: pubPath,
	}); err == nil {
		t.Fatal("expected modified manifest metadata to fail Ed25519 signature check")
	}
}

func TestApplySignedUpdateHealthyAndAutoRollback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell health-check test runs on POSIX Linux/macOS environments")
	}

	dir := t.TempDir()
	privPath := filepath.Join(dir, "rel.key")
	pubPath := filepath.Join(dir, "rel.pub")
	keyInfo, err := GenerateSigningKeyPair(KeygenOptions{PrivateKeyPath: privPath, PublicKeyPath: pubPath})
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}

	targetBin := filepath.Join(dir, "install", "raah-daro")
	if err := os.MkdirAll(filepath.Dir(targetBin), 0755); err != nil {
		t.Fatal(err)
	}
	writeMockBinary(t, targetBin, "0.6.0", false)
	origSHA, _, err := ComputeFileSHA256(targetBin)
	if err != nil {
		t.Fatal(err)
	}

	stateDir := filepath.Join(dir, "state")

	// Candidate 1: healthy v0.7.0 binary
	goodCand := filepath.Join(dir, "cand-good")
	goodMan := filepath.Join(dir, "cand-good.manifest.json")
	writeMockBinary(t, goodCand, "0.7.0", false)
	if _, err := SignArtifact(SignOptions{
		BinaryPath:     goodCand,
		PrivateKeyPath: privPath,
		OutputPath:     goodMan,
		Version:        "0.7.0",
	}); err != nil {
		t.Fatalf("sign good: %v", err)
	}

	// Dry-run MUST leave target unchanged
	dryRes, err := ApplySignedUpdate(ApplyOptions{
		TargetBinary:        targetBin,
		CandidateBinary:     goodCand,
		ManifestPath:        goodMan,
		PublicKeyPath:       pubPath,
		ExpectedFingerprint: keyInfo.Fingerprint,
		StateDir:            stateDir,
		DryRun:              true,
	})
	if err != nil || dryRes.Status != "dry_run" {
		t.Fatalf("dry-run apply failed: res=%+v err=%v", dryRes, err)
	}
	curSHA, _, _ := ComputeFileSHA256(targetBin)
	if curSHA != origSHA {
		t.Fatalf("dry-run modified target binary! got=%s want=%s", curSHA, origSHA)
	}

	// Healthy real upgrade succeeds and saves 0700 .bak + 0600 update-state.json
	applyRes, err := ApplySignedUpdate(ApplyOptions{
		TargetBinary:        targetBin,
		CandidateBinary:     goodCand,
		ManifestPath:        goodMan,
		PublicKeyPath:       pubPath,
		ExpectedFingerprint: keyInfo.Fingerprint,
		StateDir:            stateDir,
		HealthCmd:           `"$RAAH_DARO_BIN" version --json >/dev/null`,
	})
	if err != nil || applyRes.Status != "applied" || applyRes.RolledBack {
		t.Fatalf("healthy apply failed: res=%+v err=%v", applyRes, err)
	}
	goodSHA, _, _ := ComputeFileSHA256(goodCand)
	curAfterGood, _, _ := ComputeFileSHA256(targetBin)
	if curAfterGood != goodSHA {
		t.Fatalf("target binary mismatch after healthy apply: got=%s want=%s", curAfterGood, goodSHA)
	}
	if st, err := os.Stat(applyRes.StateFile); err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("expected 0600 state file, got %v err=%v", st.Mode().Perm(), err)
	}

	// Candidate 2: signed binary whose version check fails -> MUST AUTOMATICALLY ROLL BACK to v0.7.0!
	badCand := filepath.Join(dir, "cand-bad")
	badMan := filepath.Join(dir, "cand-bad.manifest.json")
	writeMockBinary(t, badCand, "0.7.1-broken", true)
	if _, err := SignArtifact(SignOptions{
		BinaryPath:     badCand,
		PrivateKeyPath: privPath,
		OutputPath:     badMan,
		Version:        "0.7.1-broken",
	}); err != nil {
		t.Fatalf("sign bad: %v", err)
	}

	rbMarker := filepath.Join(dir, "rollback-hook-ran")
	failRes, err := ApplySignedUpdate(ApplyOptions{
		TargetBinary:        targetBin,
		CandidateBinary:     badCand,
		ManifestPath:        badMan,
		PublicKeyPath:       pubPath,
		ExpectedFingerprint: keyInfo.Fingerprint,
		StateDir:            stateDir,
		RollbackCmd:         "touch " + rbMarker,
	})
	if err == nil {
		t.Fatal("expected failed health check to return error after rollback")
	}
	if failRes == nil || !failRes.RolledBack || failRes.Status != "rolled_back" || !failRes.RollbackCmdRan {
		t.Fatalf("expected structured auto-rollback result, got %+v", failRes)
	}
	curAfterAutoRB, _, _ := ComputeFileSHA256(targetBin)
	if curAfterAutoRB != goodSHA {
		t.Fatalf("auto-rollback did NOT restore exact previous binary SHA! got=%s want=%s", curAfterAutoRB, goodSHA)
	}
	if _, err := os.Stat(rbMarker); err != nil {
		t.Fatalf("expected rollback command hook to execute: %v", err)
	}

	// Manual rollback restores back to v0.7.0 (.bak from failed attempt was v0.7.0; verify RollbackUpdate works on good backup)
	if _, err := os.Stat(filepath.Join(stateDir, PreviousBackupName)); err != nil {
		t.Fatalf("expected state backup binary: %v", err)
	}
	// Replace .bak with orig v0.6.0 backup and test explicit RollbackUpdate
	if err := copyFileAtomic(func() string {
		origSrc := filepath.Join(dir, "orig-v060")
		writeMockBinary(t, origSrc, "0.6.0", false)
		return origSrc
	}(), targetBin+".bak", 0700); err != nil {
		t.Fatal(err)
	}
	manRB, err := RollbackUpdate(RollbackOptions{
		TargetBinary: targetBin,
		StateDir:     stateDir,
	})
	if err != nil || manRB.Status != "rolled_back" || manRB.RestoredVersion != "0.6.0" {
		t.Fatalf("manual RollbackUpdate failed: res=%+v err=%v", manRB, err)
	}
}

func TestCreateOfflineBundleValidatesAndExcludesNetworkFetches(t *testing.T) {
	dir := t.TempDir()
	privPath := filepath.Join(dir, "rel.key")
	pubPath := filepath.Join(dir, "rel.pub")
	keyInfo, err := GenerateSigningKeyPair(KeygenOptions{PrivateKeyPath: privPath, PublicKeyPath: pubPath})
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}

	binPath := filepath.Join(dir, "raah-daro")
	_ = os.WriteFile(binPath, []byte("OFFLINE-BUNDLE-BINARY"), 0755)
	manPath := filepath.Join(dir, "release-manifest.json")
	if _, err := SignArtifact(SignOptions{
		BinaryPath:     binPath,
		PrivateKeyPath: privPath,
		OutputPath:     manPath,
		Version:        "0.7.0",
	}); err != nil {
		t.Fatal(err)
	}

	deployDir := filepath.Join(dir, "deploy")
	_ = os.MkdirAll(deployDir, 0755)
	_ = os.WriteFile(filepath.Join(deployDir, "raah-daro.service"), []byte("[Unit]\nDescription=Raah-Daro\n"), 0644)

	bundlePath := filepath.Join(dir, "raah-daro-0.7.0-offline.tar.gz")
	bsum, err := CreateOfflineBundle(BundleOptions{
		BinaryPath:          binPath,
		ManifestPath:        manPath,
		PublicKeyPath:       pubPath,
		ExpectedFingerprint: keyInfo.Fingerprint,
		DeployDir:           deployDir,
		OutputPath:          bundlePath,
	})
	if err != nil {
		t.Fatalf("CreateOfflineBundle: %v", err)
	}
	if _, err := os.Stat(bsum.ChecksumFile); err != nil {
		t.Fatalf("expected companion .sha256 file: %v", err)
	}

	raw, err := os.ReadFile(bundlePath)
	if err != nil {
		t.Fatal(err)
	}
	gzr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer gzr.Close()
	tr := tar.NewReader(gzr)

	found := map[string]string{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(tr)
		found[hdr.Name] = string(body)
	}

	prefix := bsum.RootDir + "/"
	for _, want := range []string{"bin/raah-daro", "release-manifest.json", "release-signing.pub", "SHA256SUMS", "install-offline.sh", "deploy/raah-daro.service"} {
		if _, ok := found[prefix+want]; !ok {
			t.Fatalf("missing %s inside offline bundle", prefix+want)
		}
	}
	inst := found[prefix+"install-offline.sh"]
	if strings.Contains(inst, "curl ") || strings.Contains(inst, "wget ") {
		t.Fatalf("offline installer must not invoke curl/wget")
	}
}

func TestLoadSigningPrivateKeyRejectsUnsafePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX file permissions are not enforced on Windows")
	}

	dir := t.TempDir()
	privPath := filepath.Join(dir, "release-signing.key")
	pubPath := filepath.Join(dir, "release-signing.pub")
	if _, err := GenerateSigningKeyPair(KeygenOptions{
		PrivateKeyPath: privPath,
		PublicKeyPath:  pubPath,
	}); err != nil {
		t.Fatalf("GenerateSigningKeyPair: %v", err)
	}

	if err := os.Chmod(privPath, 0644); err != nil {
		t.Fatalf("chmod 0644: %v", err)
	}
	if _, _, _, err := LoadSigningPrivateKey(privPath); err == nil || !strings.Contains(err.Error(), "unsafe permissions") {
		t.Fatalf("expected LoadSigningPrivateKey to refuse 0644 key, got: %v", err)
	}

	if err := os.Chmod(privPath, 0600); err != nil {
		t.Fatalf("chmod 0600: %v", err)
	}
	if _, _, _, err := LoadSigningPrivateKey(privPath); err != nil {
		t.Fatalf("expected LoadSigningPrivateKey to accept 0600 key, got: %v", err)
	}
}
