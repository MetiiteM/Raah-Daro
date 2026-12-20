package menu

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"raah-daro/internal/backup"
	"raah-daro/internal/bot"
	"raah-daro/internal/forwarder"
	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/store"
)

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) {
	return 0, errors.New("simulated terminal read failure")
}

func TestMenuSafetyAndUXContracts(t *testing.T) {
	t.Run("SmallTerminalShowsResizeWarningWithoutCrash", func(t *testing.T) {
		t.Setenv("COLUMNS", "60")
		t.Setenv("LINES", "20")

		var out bytes.Buffer
		m := New(Options{
			DataDir:       t.TempDir(),
			Version:       "v0.9.0-test",
			NoColor:       true,
			In:            strings.NewReader("q\n"),
			Out:           &out,
			ServiceRunner: newFakeServiceRunner(),
		})
		if err := m.Run(context.Background()); err != nil {
			t.Fatalf("Run failed on small terminal: %v", err)
		}
		got := out.String()
		if !strings.Contains(got, "below 80x24") {
			t.Fatalf("expected 80x24 resize warning, got:\n%s", got)
		}
	})

	t.Run("AllNumberedOptionsAndInvalidInputHandledSafely", func(t *testing.T) {
		t.Setenv("COLUMNS", "100")
		t.Setenv("LINES", "30")

		// Visit every Manage & Advanced submenu + help + invalid input, then exit with q.
		script := strings.Join([]string{
			"invalid-xyz",
			"99",
			"?",
			"", // pause
			"3",
			"3", "0", // Web Panel
			"5", "0", // Backup & Restore
			"6",      // Advanced
			"1", "0", // Live Status & Doctor
			"2", "0", // Carriers & Routing Policy
			"3", "0", // Ports & Xray Sync
			"4", "", // Kernel, BBR & Firewall guide + pause
			"6", "0", // Identity & Manual Pairing
			"7", "0", // Telegram Bot
			"8", "0", // Service & Legacy Endpoints
			"0", // Back from Advanced
			"0", // Back from Manage
			"q",
		}, "\n") + "\n"

		var out bytes.Buffer
		m := New(Options{
			DataDir:       t.TempDir(),
			Version:       "v0.9.0-test",
			NoColor:       true,
			In:            strings.NewReader(script),
			Out:           &out,
			ServiceRunner: newFakeServiceRunner(),
		})
		if err := m.Run(context.Background()); err != nil {
			t.Fatalf("Run failed across options: %v", err)
		}
		got := out.String()
		for _, want := range []string{
			`Unknown selection "invalid-xyz"`,
			`Unknown selection "99"`,
			"Console Keyboard Shortcuts & Help",
			"Node Identity & Pairing",
			"Tunnel Service & Endpoints",
			"Status, Paths & Diagnostics",
			"Routing Policy & Carriers",
			"Port Mappings & Xray Sync",
			"Web Panel, TLS & Passkeys",
			"Telegram Alert Bot",
			"Backup, Restore & Migration",
			"Exiting Raah-Daro menu.",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("expected output to contain %q, got:\n%s", want, got)
			}
		}
	})

	t.Run("DestructiveActionsRequireConfirmationAndDefaultToNo", func(t *testing.T) {
		base := t.TempDir()
		dataDir := filepath.Join(base, "data")
		backupPath := filepath.Join(base, "snap.rdbak")

		// Seed identity, 1 peer, 1 mapping, 1 backup archive, and an active fake service.
		id, err := identity.GenerateIdentity("primary")
		if err != nil {
			t.Fatalf("GenerateIdentity: %v", err)
		}
		if err := store.SaveIdentity(dataDir, id, true); err != nil {
			t.Fatalf("SaveIdentity: %v", err)
		}
		peerID, err := identity.GenerateIdentity("secondary")
		if err != nil {
			t.Fatalf("GenerateIdentity peer: %v", err)
		}
		ps, err := peer.NewStore(dataDir)
		if err != nil {
			t.Fatalf("peer.NewStore: %v", err)
		}
		if err := ps.AddOrUpdatePeer(&peer.Peer{
			NodeID:      peerID.NodeID,
			Role:        "secondary",
			LastAddress: "203.0.113.10:19443",
			Fingerprint: peerID.Fingerprint,
			Status:      "paired",
			PairedAt:    time.Now().UTC(),
		}); err != nil {
			t.Fatalf("AddOrUpdatePeer: %v", err)
		}
		ms, err := forwarder.NewMapStore(dataDir)
		if err != nil {
			t.Fatalf("forwarder.NewMapStore: %v", err)
		}
		if _, err := ms.AddRule("0.0.0.0:443", "127.0.0.1:443"); err != nil {
			t.Fatalf("AddRule: %v", err)
		}
		if _, err := backup.Create(backup.CreateOptions{
			DataDir:    dataDir,
			OutputPath: backupPath,
			Passphrase: "TestBackupPassword!2026",
		}); err != nil {
			t.Fatalf("backup.Create: %v", err)
		}

		fakeSvc := newFakeServiceRunner()
		fakeSvc.states[DefaultDaemonService] = "active"

		// Drive all 4 destructive flows and press ONLY Enter ("") at every [y/N] confirmation prompt!
		script := strings.Join([]string{
			"3", // Manage
			// 4. Restore backup -> Manage [5] -> [3] -> path -> pass -> press Enter (default NO) -> back
			"5", "3", backupPath, "TestBackupPassword!2026", "", "0",
			"6", // Advanced
			// 1. Remove peer -> Advanced [6] -> [6] -> select [1] -> press Enter (default NO) -> back
			"6", "6", "1", "", "0",
			// 2. Stop service -> Advanced [8] -> [4] -> press Enter (default NO) -> back
			"8", "4", "", "0",
			// 3. Remove mapping -> Advanced [3] -> [3] -> select [1] -> press Enter (default NO) -> back
			"3", "3", "1", "", "0",
			"0", // Back from Advanced
			"0", // Back from Manage
			"q",
		}, "\n") + "\n"

		var out bytes.Buffer
		m := New(Options{
			DataDir:       dataDir,
			EnvFile:       filepath.Join(base, "daemon.env"),
			PanelEnvFile:  filepath.Join(base, "panel.env"),
			NoColor:       true,
			In:            strings.NewReader(script),
			Out:           &out,
			ServiceRunner: fakeSvc,
		})
		if err := m.Run(context.Background()); err != nil {
			t.Fatalf("Run failed: %v\nOut:\n%s", err, out.String())
		}

		// Verify NONE of the 4 destructive actions executed when pressing Enter!
		psAfter, _ := peer.NewStore(dataDir)
		if len(psAfter.ListPeers()) != 1 {
			t.Fatalf("peer was revoked despite default-No confirmation! peers=%d", len(psAfter.ListPeers()))
		}
		msAfter, _ := forwarder.NewMapStore(dataDir)
		if len(msAfter.ListRules()) != 1 {
			t.Fatalf("mapping was removed despite default-No confirmation! rules=%d", len(msAfter.ListRules()))
		}
		if fakeSvc.IsActive(DefaultDaemonService) != "active" {
			t.Fatalf("daemon service was stopped despite default-No confirmation! state=%s", fakeSvc.IsActive(DefaultDaemonService))
		}
		if strings.Count(out.String(), "[y/N]") < 4 {
			t.Fatalf("expected at least 4 [y/N] confirmation prompts, got output:\n%s", out.String())
		}
	})

	t.Run("NoSecretsPrintedInMenuOutput", func(t *testing.T) {
		base := t.TempDir()
		dataDir := filepath.Join(base, "data")
		panelEnv := filepath.Join(base, "panel.env")

		fakePanelTok := "SUPER_SECRET_PANEL_TOKEN_987654"
		fakeBotTok := "123456789:SUPER_SECRET_BOT_TOKEN_ABCDEF"

		if err := os.MkdirAll(dataDir, 0o700); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(panelEnv, []byte("RAAH_DARO_PANEL_TOKEN="+fakePanelTok+"\n"), 0o600); err != nil {
			t.Fatalf("WriteFile panel.env: %v", err)
		}
		if err := bot.SaveConfig(filepath.Join(dataDir, bot.BotConfigFileName), bot.Config{
			Version:        1,
			Enabled:        true,
			BotToken:       fakeBotTok,
			AllowedChatIDs: []int64{12345},
		}); err != nil {
			t.Fatalf("bot.SaveConfig: %v", err)
		}

		script := strings.Join([]string{
			"3",           // Manage
			"3", "1", "0", // Web Panel -> Show info -> back
			"6", "7", "1", "0", "0", // Advanced -> Telegram Bot -> Show status -> back -> back
			"0", // Back from Manage
			"q",
		}, "\n") + "\n"

		var out bytes.Buffer
		m := New(Options{
			DataDir:       dataDir,
			PanelEnvFile:  panelEnv,
			NoColor:       true,
			In:            strings.NewReader(script),
			Out:           &out,
			ServiceRunner: newFakeServiceRunner(),
		})
		if err := m.Run(context.Background()); err != nil {
			t.Fatalf("Run failed: %v", err)
		}
		got := out.String()
		if strings.Contains(got, fakePanelTok) {
			t.Fatalf("menu output leaked panel token!")
		}
		if strings.Contains(got, fakeBotTok) {
			t.Fatalf("menu output leaked bot token!")
		}
	})

	t.Run("ExitCodeContractNilOnQuitErrorOnIOFailure", func(t *testing.T) {
		var out bytes.Buffer
		mOK := New(Options{
			DataDir:       t.TempDir(),
			NoColor:       true,
			In:            strings.NewReader("0\n"),
			Out:           &out,
			ServiceRunner: newFakeServiceRunner(),
		})
		if err := mOK.Run(context.Background()); err != nil {
			t.Fatalf("expected nil (exit 0) on normal exit, got %v", err)
		}

		mErr := New(Options{
			DataDir:       t.TempDir(),
			NoColor:       true,
			In:            failingReader{},
			Out:           &out,
			ServiceRunner: newFakeServiceRunner(),
		})
		if err := mErr.Run(context.Background()); err == nil {
			t.Fatalf("expected non-nil error (non-zero exit) on terminal read failure")
		}
	})
}
