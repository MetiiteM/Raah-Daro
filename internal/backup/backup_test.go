package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"raah-daro/internal/bot"
	"raah-daro/internal/forwarder"
	"raah-daro/internal/identity"
	"raah-daro/internal/panel"
	"raah-daro/internal/peer"
	"raah-daro/internal/policy"
	"raah-daro/internal/store"
)

func seedCompleteNode(t *testing.T, dir string) *identity.Identity {
	t.Helper()
	id, err := identity.GenerateIdentity("primary")
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	if err := store.SaveIdentity(dir, id, true); err != nil {
		t.Fatalf("SaveIdentity: %v", err)
	}

	ps, err := peer.NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore peer: %v", err)
	}
	peerID, _ := identity.GenerateIdentity("secondary")
	if err := ps.AddOrUpdatePeer(&peer.Peer{
		NodeID:      peerID.NodeID,
		Fingerprint: peerID.Fingerprint,
		Role:        peerID.Role,
		Status:      "paired",
	}); err != nil {
		t.Fatalf("AddOrUpdatePeer: %v", err)
	}

	ms, err := forwarder.NewMapStore(dir)
	if err != nil {
		t.Fatalf("NewMapStore: %v", err)
	}
	if _, err := ms.AddRuleWithOptions(forwarder.AddRuleOptions{
		Protocol:      forwarder.ProtoTCP,
		ListenAddr:    "0.0.0.0:8443",
		TargetAddr:    "127.0.0.1:443",
		ProxyProtocol: forwarder.ProxyProtocolV2,
	}); err != nil {
		t.Fatalf("AddRuleWithOptions: %v", err)
	}

	polStore, err := policy.NewStore(dir, "")
	if err != nil {
		t.Fatalf("policy.NewStore: %v", err)
	}
	if _, err := polStore.SetMode(policy.ModeQuality, nil, "test"); err != nil {
		t.Fatalf("SetMode: %v", err)
	}

	bCfg := bot.DefaultConfig()
	bCfg.BotToken = "123456:SuperSecretBackupBotToken999"
	bCfg.AllowedChatIDs = []int64{424242}
	if err := bot.SaveConfig(bot.ConfigPath(dir), bCfg); err != nil {
		t.Fatalf("SaveConfig bot: %v", err)
	}

	pStore, err := panel.OpenConfigStore(dir)
	if err != nil {
		t.Fatalf("OpenConfigStore panel: %v", err)
	}
	passHash, err := panel.HashPassword("panel-backup-secret-123")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	ctrlOn := true
	if _, err := pStore.Update(func(cfg *panel.PanelConfigFile) error {
		cfg.ListenAddr = "0.0.0.0:24567"
		cfg.BasePath = "/rd-backup-path/"
		cfg.TLSMode = panel.TLSModeAuto
		cfg.Username = "paneladmin"
		cfg.PasswordHash = passHash
		cfg.SessionSecretB64 = "c2Vzc2lvbi1zZWNyZXQtMzItYnl0ZXMtdGVzdC0wMDA="
		cfg.ControlsEnabled = &ctrlOn
		return nil
	}); err != nil {
		t.Fatalf("Update panel config: %v", err)
	}
	if _, _, _, err := panel.EnsureSelfSignedCert(dir, []string{"127.0.0.1"}); err != nil {
		t.Fatalf("EnsureSelfSignedCert: %v", err)
	}

	return id
}

func TestEncryptedBackupInspectAndRestoreWithPreRestoreSnapshot(t *testing.T) {
	srcDir := t.TempDir()
	origID := seedCompleteNode(t, srcDir)
	for _, name := range []string{"managed-nodes.json", "tunnels.yaml"} {
		if err := os.WriteFile(filepath.Join(srcDir, name), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	archPath := filepath.Join(t.TempDir(), "node-backup.rdbak")
	const pass = "MyStrongPassphrase!2026"

	sum, err := Create(CreateOptions{
		DataDir:    srcDir,
		OutputPath: archPath,
		Passphrase: pass,
	})
	if err != nil {
		t.Fatalf("Create encrypted backup: %v", err)
	}
	for _, name := range []string{"managed-nodes.json", "tunnels.yaml"} {
		found := false
		for _, f := range sum.Files {
			if f.Name == name {
				found = true
			}
		}
		if !found {
			t.Fatal(name)
		}
	}
	if !sum.Encrypted || sum.NodeID != origID.NodeID || len(sum.Files) < 6 {
		t.Fatalf("unexpected backup summary: %+v", sum)
	}
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(archPath); err != nil || st.Mode().Perm() != 0600 {
			t.Fatalf("expected 0600 backup archive, got %v err=%v", st.Mode().Perm(), err)
		}
	}

	// Wrong passphrase MUST fail cleanly without revealing passphrase
	if _, _, err := Inspect(archPath, "WrongPass123!"); err == nil {
		t.Fatal("expected decryption failure with wrong passphrase")
	} else if strings.Contains(err.Error(), "WrongPass123!") {
		t.Fatalf("error leaked passphrase: %v", err)
	}

	// Valid inspect succeeds
	man, enc, err := Inspect(archPath, pass)
	if err != nil || !enc || man.NodeID != origID.NodeID {
		t.Fatalf("Inspect failed: man=%+v enc=%v err=%v", man, enc, err)
	}

	// Tampering a single ciphertext byte MUST be rejected cleanly
	rawArch, err := os.ReadFile(archPath)
	if err != nil {
		t.Fatalf("read archive: %v", err)
	}
	tampered := append([]byte(nil), rawArch...)
	tampered[len(tampered)-5] ^= 0xFF
	tamperedPath := filepath.Join(t.TempDir(), "tampered.rdbak")
	_ = os.WriteFile(tamperedPath, tampered, 0600)
	if _, _, err := Inspect(tamperedPath, pass); err == nil {
		t.Fatal("expected tampered encrypted archive to fail GCM verification")
	}

	// Simulate dirty/different destination state before restore -> pre-restore snapshot MUST be saved
	dstDir := t.TempDir()
	diffID := seedCompleteNode(t, dstDir)
	if diffID.NodeID == origID.NodeID {
		t.Fatal("expected distinct destination ID")
	}

	res, err := Restore(RestoreOptions{
		DataDir:     dstDir,
		ArchivePath: archPath,
		Passphrase:  pass,
	})
	if err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if res.PreRestoreBackup == "" {
		t.Fatal("expected automatic pre-restore backup when overwriting existing node")
	}
	if _, _, err := Inspect(res.PreRestoreBackup, pass); err != nil {
		t.Fatalf("automatic pre-restore snapshot is invalid: %v", err)
	}

	// Verify restored identity, peer, mapping, policy, and permissions match source
	restoredID, err := store.LoadIdentity(dstDir)
	if err != nil || restoredID.Fingerprint != origID.Fingerprint {
		t.Fatalf("restored identity mismatch: id=%+v err=%v", restoredID, err)
	}
	ms, err := forwarder.NewMapStore(dstDir)
	if err != nil || len(ms.ListRules()) != 1 || ms.ListRules()[0].ProxyProtocol != forwarder.ProxyProtocolV2 {
		t.Fatalf("restored mappings mismatch: %v", err)
	}
	restoredPanel, err := panel.OpenConfigStore(dstDir)
	if err != nil {
		t.Fatalf("OpenConfigStore restored panel: %v", err)
	}
	pSnap := restoredPanel.Snapshot()
	if pSnap.BasePath != "/rd-backup-path/" || pSnap.Username != "paneladmin" || pSnap.PasswordHash == "" {
		t.Fatalf("restored panel config mismatch: %+v", pSnap)
	}
	if _, err := os.Stat(filepath.Join(dstDir, panel.PanelCertFileName)); err != nil {
		t.Fatalf("expected restored panel cert: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dstDir, panel.PanelKeyFileName)); err != nil {
		t.Fatalf("expected restored panel key: %v", err)
	}
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(filepath.Join(dstDir, store.KeyFileName)); err != nil || st.Mode().Perm() != 0600 {
			t.Fatalf("expected restored key.pem 0600, got %v err=%v", st.Mode().Perm(), err)
		}
		if st, err := os.Stat(filepath.Join(dstDir, panel.PanelConfigFileName)); err != nil || st.Mode().Perm() != 0600 {
			t.Fatalf("expected restored panel-config.json 0600, got %v err=%v", st.Mode().Perm(), err)
		}
		if st, err := os.Stat(filepath.Join(dstDir, panel.PanelCertFileName)); err != nil || st.Mode().Perm() != 0644 {
			t.Fatalf("expected restored panel-cert.pem 0644, got %v err=%v", st.Mode().Perm(), err)
		}
		if st, err := os.Stat(filepath.Join(dstDir, panel.PanelKeyFileName)); err != nil || st.Mode().Perm() != 0600 {
			t.Fatalf("expected restored panel-key.pem 0600, got %v err=%v", st.Mode().Perm(), err)
		}
		if st, err := os.Stat(res.PreRestoreBackup); err != nil || st.Mode().Perm() != 0600 {
			t.Fatalf("expected pre-restore backup 0600, got %v err=%v", st.Mode().Perm(), err)
		}
	}
}

func TestRestoreLegacyArchiveWithoutPanelFiles(t *testing.T) {
	srcDir := t.TempDir()
	origID, err := identity.GenerateIdentity("primary")
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	if err := store.SaveIdentity(srcDir, origID, true); err != nil {
		t.Fatalf("SaveIdentity: %v", err)
	}

	archPath := filepath.Join(t.TempDir(), "legacy-no-panel.rdbak")
	if _, err := Create(CreateOptions{
		DataDir:    srcDir,
		OutputPath: archPath,
	}); err != nil {
		t.Fatalf("Create legacy backup without panel files: %v", err)
	}

	dstDir := t.TempDir()
	res, err := Restore(RestoreOptions{
		DataDir:     dstDir,
		ArchivePath: archPath,
	})
	if err != nil {
		t.Fatalf("Restore legacy archive failed: %v", err)
	}
	if res.NodeID != origID.NodeID {
		t.Fatalf("node id mismatch: %s want %s", res.NodeID, origID.NodeID)
	}
	if _, err := os.Stat(filepath.Join(dstDir, panel.PanelConfigFileName)); !os.IsNotExist(err) {
		t.Fatalf("did not expect panel-config.json from legacy archive, err=%v", err)
	}
}

func TestRestoreRejectsPathTraversalTarEntry(t *testing.T) {
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	evil := []byte("evil")
	_ = tw.WriteHeader(&tar.Header{Name: "../escape.pem", Mode: 0600, Size: int64(len(evil)), Typeflag: tar.TypeReg})
	_, _ = tw.Write(evil)
	_ = tw.Close()
	_ = gzw.Close()

	badPath := filepath.Join(t.TempDir(), "evil.tar.gz")
	_ = os.WriteFile(badPath, buf.Bytes(), 0600)

	if _, err := Restore(RestoreOptions{DataDir: t.TempDir(), ArchivePath: badPath}); err == nil {
		t.Fatal("expected tar path traversal entry to be rejected")
	}
}

func TestBackupKDFArgon2idV2AndLegacyV1Compatibility(t *testing.T) {
	const pass = "TestKDFPassphrase#2026"
	payload := []byte("raah-daro-backup-plaintext-sample")

	// 1. New EncryptArchive MUST produce RDBK2 (Argon2id) and round-trip cleanly.
	v2Blob, err := EncryptArchive(payload, pass)
	if err != nil {
		t.Fatalf("EncryptArchive v2: %v", err)
	}
	if !bytes.HasPrefix(v2Blob, []byte(encryptedMagicV2)) {
		t.Fatalf("expected RDBK2 magic prefix, got %q", v2Blob[:6])
	}
	if !IsEncryptedArchive(v2Blob) {
		t.Fatal("expected IsEncryptedArchive(v2Blob) == true")
	}
	decV2, err := DecryptArchive(v2Blob, pass)
	if err != nil || !bytes.Equal(decV2, payload) {
		t.Fatalf("DecryptArchive v2 failed: err=%v eq=%v", err, bytes.Equal(decV2, payload))
	}

	// 2. Legacy RDBK1 (PBKDF2-HMAC-SHA256) archives MUST still be recognized and decrypted cleanly.
	v1Blob, err := encryptArchiveV1(payload, pass)
	if err != nil {
		t.Fatalf("encryptArchiveV1: %v", err)
	}
	if !bytes.HasPrefix(v1Blob, []byte(encryptedMagicV1)) {
		t.Fatalf("expected RDBK1 magic prefix, got %q", v1Blob[:6])
	}
	if !IsEncryptedArchive(v1Blob) {
		t.Fatal("expected IsEncryptedArchive(v1Blob) == true")
	}
	decV1, err := DecryptArchive(v1Blob, pass)
	if err != nil || !bytes.Equal(decV1, payload) {
		t.Fatalf("DecryptArchive legacy v1 failed: err=%v eq=%v", err, bytes.Equal(decV1, payload))
	}

	// 3. Malicious Argon2id header parameters (e.g. memory > 512 MiB) MUST be rejected before KDF allocation.
	badParams := append([]byte(nil), v2Blob...)
	// Overwrite memory_kib (bytes 10..14) with 2 GiB (2*1024*1024 KiB)
	badParams[10] = 0x00
	badParams[11] = 0x20
	badParams[12] = 0x00
	badParams[13] = 0x00
	if _, err := DecryptArchive(badParams, pass); err == nil || !strings.Contains(err.Error(), "invalid key derivation parameters") {
		t.Fatalf("expected invalid KDF parameter rejection for 2 GiB header, got: %v", err)
	}
}
