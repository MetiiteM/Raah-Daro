package menu

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"raah-daro/internal/setuplink"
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

func TestRunSetupKharejManualDirectAndReverse(t *testing.T) {
	dir := t.TempDir()
	// Select [2] Setup Kharej -> [2] Manual -> [1] Reverse (Kharej dials Iran) -> [1] Quick -> [1] tcp-tls -> name -> port -> Iran IP -> [0] Exit
	script := strings.Join([]string{
		"2",
		"2",
		"1",
		"1",
		"1",
		"kharej-rev",
		"19443",
		"203.0.113.10",
		"0",
	}, "\n") + "\n"
	var out bytes.Buffer
	m := New(Options{
		DataDir:       dir,
		EnvFile:       filepath.Join(dir, "daemon.env"),
		NoColor:       true,
		Classic:       true,
		In:            strings.NewReader(script),
		Out:           &out,
		ServiceRunner: &fakeServiceRunner{},
	})
	if err := m.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "Setup Kharej (Manual / Custom)") {
		t.Fatalf("expected dedicated Kharej Manual header, got:\n%s", out.String())
	}
	raw, err := os.ReadFile(filepath.Join(dir, "tunnels.yaml"))
	if err != nil {
		t.Fatalf("read tunnels.yaml: %v", err)
	}
	if !strings.Contains(string(raw), "direction: direct") || !strings.Contains(string(raw), "203.0.113.10:19443") {
		t.Fatalf("expected Kharej reverse topology to save as direct dialer to Iran IP, got:\n%s", string(raw))
	}
}

func TestDefaultMenuOptionsShowThreeEntryNotLegacyDashboard(t *testing.T) {
	var out bytes.Buffer
	m := New(Options{
		DataDir:       t.TempDir(),
		EnvFile:       filepath.Join(t.TempDir(), "daemon.env"),
		Version:       "v1.2.0",
		NoColor:       true,
		ClearScreen:   true,
		Classic:       false,
		In:            strings.NewReader("0\n"),
		Out:           &out,
		ServiceRunner: &fakeServiceRunner{},
	})
	if err := m.Run(context.Background()); err != nil {
		t.Fatalf("Run with default ClearScreen=true, Classic=false failed: %v", err)
	}
	txt := out.String()
	for _, want := range []string{"Setup Iran", "Setup Kharej", "Manage", "v1.2.0"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("default menu missing %q:\n%s", want, txt)
		}
	}
	for _, legacy := range []string{"Identity & Pairing", "Routing Policy & Carriers"} {
		if strings.Contains(txt, legacy) {
			t.Fatalf("default main menu leaked legacy item %q:\n%s", legacy, txt)
		}
	}
}

func TestTunnelsManagerAddIsRoleAware(t *testing.T) {
	dir := t.TempDir()
	if _, err := setuplink.EnsureIdentity(dir, "secondary"); err != nil {
		t.Fatalf("EnsureIdentity secondary: %v", err)
	}
	// [3] Manage -> [1] Tunnels -> [a] Add New Tunnel -> expect Setup Kharej -> [0] cancel / EOF
	script := strings.Join([]string{"3", "1", "a", ""}, "\n") + "\n"
	var out bytes.Buffer
	m := New(Options{
		DataDir:       dir,
		EnvFile:       filepath.Join(dir, "daemon.env"),
		NoColor:       true,
		Classic:       true,
		In:            strings.NewReader(script),
		Out:           &out,
		ServiceRunner: &fakeServiceRunner{},
	})
	_ = m.Run(context.Background())
	if !strings.Contains(out.String(), "Setup Kharej (Secondary Node)") {
		t.Fatalf("expected [a] on secondary node to open Setup Kharej, got:\n%s", out.String())
	}
	if strings.Contains(out.String(), "Setup Iran (Primary Node)") {
		t.Fatalf("secondary node must NOT open Setup Iran from [a]:\n%s", out.String())
	}
}
