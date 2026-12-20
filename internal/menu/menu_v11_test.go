package menu

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateLegacyDaemonEnv(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, "daemon.env")
	if err := os.WriteFile(envPath, []byte("RAAH_DARO_ARGS=--listen 0.0.0.0:19443\n"), 0600); err != nil {
		t.Fatalf("write daemon.env: %v", err)
	}

	prof, migrated, err := MigrateLegacyDaemonEnv(dir, envPath)
	if err != nil || !migrated {
		t.Fatalf("expected migration success, got migrated=%v err=%v", migrated, err)
	}
	if prof.Direction != "reverse" || prof.Endpoint != "0.0.0.0:19443" {
		t.Fatalf("unexpected migrated profile: %+v", prof)
	}
	// daemon.env must remain untouched (non-destructive).
	if _, err := os.Stat(envPath); err != nil {
		t.Fatalf("expected legacy daemon.env to remain intact: %v", err)
	}
	// Second run must be a clean no-op since tunnels.yaml now exists.
	_, migrated2, err := MigrateLegacyDaemonEnv(dir, envPath)
	if err != nil || migrated2 {
		t.Fatalf("expected second migration to be no-op, got migrated=%v err=%v", migrated2, err)
	}
}

func TestMainMenuV11ThreeEntryLayout(t *testing.T) {
	var out bytes.Buffer
	m := New(Options{
		DataDir:       t.TempDir(),
		EnvFile:       filepath.Join(t.TempDir(), "daemon.env"),
		NoColor:       true,
		Classic:       true,
		In:            strings.NewReader("0\n"),
		Out:           &out,
		ServiceRunner: &fakeServiceRunner{},
	})
	if err := m.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	txt := out.String()
	for _, want := range []string{"Setup Iran", "Setup Kharej", "Manage", "Exiting Raah-Daro menu."} {
		if !strings.Contains(txt, want) {
			t.Fatalf("main menu missing %q:\n%s", want, txt)
		}
	}
}
