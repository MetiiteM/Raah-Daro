package main

import (
	"testing"
	"time"

	"raah-daro/internal/panel"
)

func TestRunPanelRotateSecretsPreservesAuthAndRotatesSessionKey(t *testing.T) {
	dir := t.TempDir()
	cs, err := panel.OpenConfigStore(dir)
	if err != nil {
		t.Fatalf("OpenConfigStore: %v", err)
	}
	hash, err := panel.HashPassword("StrongPass!2026")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	totpSec, err := panel.GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	_, recHashes, err := panel.GenerateRecoveryCodes(4)
	if err != nil {
		t.Fatalf("GenerateRecoveryCodes: %v", err)
	}

	initial, err := cs.Update(func(cfg *panel.PanelConfigFile) error {
		cfg.Username = "operator"
		cfg.PasswordHash = hash
		cfg.TOTPSecret = totpSec
		cfg.RecoveryCodeHashes = recHashes
		cfg.SessionSecretB64 = "initial-secret-value-for-test"
		cfg.Passkeys = []panel.PanelPasskey{
			{
				ID:           "cred-1",
				Label:        "YubiKey",
				PublicKeyB64: "cHVibGlj",
				Alg:          -7,
				RPID:         "localhost",
				CreatedAt:    time.Now().UTC(),
			},
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed Update: %v", err)
	}

	runPanelRotateSecrets([]string{"--dir", dir, "--json"})

	reloaded, err := panel.OpenConfigStore(dir)
	if err != nil {
		t.Fatalf("reload OpenConfigStore: %v", err)
	}
	after := reloaded.Snapshot()

	if after.SessionSecretB64 == "" || after.SessionSecretB64 == initial.SessionSecretB64 {
		t.Fatalf("expected rotated SessionSecretB64, got %q (initial=%q)", after.SessionSecretB64, initial.SessionSecretB64)
	}
	if after.Username != "operator" || after.PasswordHash != hash || after.TOTPSecret != totpSec {
		t.Fatalf("rotate-secrets modified preserved credentials: %+v", after)
	}
	if len(after.RecoveryCodeHashes) != len(recHashes) || len(after.Passkeys) != 1 || after.Passkeys[0].ID != "cred-1" {
		t.Fatalf("rotate-secrets modified recovery codes or passkeys: %+v", after)
	}
}
