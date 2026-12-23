package menu

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"raah-daro/internal/linktest"
	"raah-daro/internal/setuplink"
	"raah-daro/internal/store"
	"raah-daro/internal/tunnels"
)

func TestDefaultMenuRendersThreeEntryAndStatusStrip(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer
	m := New(Options{
		DataDir:     dir,
		Version:     "v2.0.0-alpha.2",
		NoColor:     true,
		ClearScreen: true,
		In:          strings.NewReader("0\n"),
		Out:         &out,
	})
	if err := m.Run(context.Background()); err != nil {
		t.Fatalf("Menu.Run: %v", err)
	}
	got := out.String()
	for _, want := range []string{"RAAH-DARO", "v2.0.0-alpha.2", "Daemon:", "Tunnels:", "Panel:", "[1]", "Setup Iran", "[2]", "Setup Kharej", "[3]", "Manage", "[0]", "Exit", "T Connection test", "W Web panel", "B Backup"} {
		if !strings.Contains(got, want) {
			t.Fatalf("main menu missing %q:\n%s", want, got)
		}
	}
}

func TestSetupIranReverseAndDirectAtomicAndBundle(t *testing.T) {
	// Reverse mode
	dirRev := t.TempDir()
	defer setuplink.StopHostedBootstrap(dirRev)
	var outRev bytes.Buffer
	// dir=reverse(1), mode=quick(1), transport=tcp-tls(1), name=iran-rev, host=203.0.113.10, port=29443
	mRev := New(Options{
		DataDir: dirRev,
		NoColor: true,
		In:      strings.NewReader("1\n1\n1\niran-rev\n203.0.113.10\n29443\n"),
		Out:     &outRev,
	})
	if eof := mRev.runSetupIran(context.Background(), "", "", 0); eof {
		t.Fatalf("unexpected EOF:\n%s", outRev.String())
	}
	fRev, err := tunnels.Load(filepath.Join(dirRev, "tunnels.yaml"))
	if err != nil || len(fRev.Tunnels) != 1 {
		t.Fatalf("load reverse tunnels.yaml: %v %+v", err, fRev)
	}
	if fRev.Tunnels[0].Direction != "reverse" || fRev.Tunnels[0].Endpoint != "0.0.0.0:29443" {
		t.Fatalf("unexpected reverse profile: %+v", fRev.Tunnels[0])
	}
	if fRev.Tunnels[0].Peer != setuplink.PendingPeerSentinel {
		t.Fatalf("Iran must use pending-peer, not self NodeID: %q", fRev.Tunnels[0].Peer)
	}
	if !strings.Contains(outRev.String(), "rd://") || !strings.Contains(outRev.String(), "sudo rd addtunnel") {
		t.Fatalf("expected rd:// link and addtunnel command:\n%s", outRev.String())
	}
	id, err := store.LoadIdentity(dirRev)
	if err != nil || id.Role != "primary" {
		t.Fatalf("expected primary identity, got %+v err=%v", id, err)
	}

	// Direct mode (Iran dials Kharej public IP)
	dirDir := t.TempDir()
	defer setuplink.StopHostedBootstrap(dirDir)
	var outDir bytes.Buffer
	mDir := New(Options{
		DataDir: dirDir,
		NoColor: true,
		In:      strings.NewReader("2\n1\n1\niran-dir\n198.51.100.20\n29444\n127.0.0.1\n"),
		Out:     &outDir,
	})
	if eof := mDir.runSetupIran(context.Background(), "", "", 0); eof {
		t.Fatalf("unexpected EOF:\n%s", outDir.String())
	}
	fDir, err := tunnels.Load(filepath.Join(dirDir, "tunnels.yaml"))
	if err != nil || len(fDir.Tunnels) != 1 {
		t.Fatalf("load direct tunnels.yaml: %v %+v", err, fDir)
	}
	if fDir.Tunnels[0].Direction != "direct" || fDir.Tunnels[0].Endpoint != "198.51.100.20:29444" {
		t.Fatalf("expected direct dialing Kharej IP 198.51.100.20:29444, got %+v", fDir.Tunnels[0])
	}
}

func TestSetupMenuReciprocalPairing(t *testing.T) {
	for _, tc := range []struct{ direction, input, remote string }{
		{"direct", "2\n1\n1\nexample\n127.0.0.1\n29341\n127.0.0.1\n", "reverse"},
		{"reverse", "1\n1\n1\nexample\n127.0.0.1\n29342\n", "direct"},
	} {
		t.Run(tc.direction, func(t *testing.T) {
			a, b := t.TempDir(), t.TempDir()
			defer setuplink.StopHostedBootstrap(a)
			var out bytes.Buffer
			m := New(Options{DataDir: a, NoColor: true, In: strings.NewReader(tc.input), Out: &out})
			ctx := context.Background()
			m.runSetupIran(ctx, "", "", 0)
			var link string
			for _, s := range strings.Fields(out.String()) {
				if strings.HasPrefix(s, "rd://") && len(s) > 10 {
					link = s
					break
				}
			}
			env, err := setuplink.DecodeBundle(link)
			if err != nil || env.BootstrapPort == 0 || env.Host != "127.0.0.1" {
				t.Fatalf("missing local pairing endpoint: %v", err)
			}
			if _, _, err := setuplink.ApplyBundle(ctx, b, filepath.Join(b, "absent.sock"), link, "secondary"); err != nil {
				t.Fatal(err)
			}
			check := func(dir, peerDir, direction string) {
				t.Helper()
				id, err := store.LoadIdentity(peerDir)
				if err != nil {
					t.Fatal(err)
				}
				f, err := tunnels.Load(filepath.Join(dir, "tunnels.yaml"))
				if err != nil || len(f.Tunnels) != 1 || f.Tunnels[0].Direction != direction || f.Tunnels[0].Peer != id.NodeID {
					t.Fatalf("%s profile did not persist the other node's identity: %v", direction, err)
				}
			}
			check(a, b, tc.direction)
			check(b, a, tc.remote)
		})
	}
}

func TestSetupKharejImportAndManual(t *testing.T) {
	// 1. Export bundle from Iran (without bootstrap listener so ApplyBundle imports cleanly offline)
	iranDir := t.TempDir()
	if _, err := setuplink.EnsureIdentity(iranDir, "primary"); err != nil {
		t.Fatal(err)
	}
	on := true
	iranProf := tunnels.Profile{
		Name:      "iran-sync",
		Peer:      setuplink.PendingPeerSentinel,
		Enabled:   &on,
		Direction: "direct",
		Endpoint:  "198.51.100.20:29445",
		Preset:    "balance",
	}
	env, err := setuplink.BuildEnvelopeFromProfile(iranDir, "203.0.113.10", iranProf, 3)
	if err != nil {
		t.Fatal(err)
	}
	env.BootstrapPort = 0
	link, err := setuplink.EncodeBundle(env)
	if err != nil {
		t.Fatal(err)
	}

	// Apply on Kharej via [2] Setup Kharej -> [1] Paste rd://
	khDir := t.TempDir()
	var out bytes.Buffer
	m := New(Options{
		DataDir: khDir,
		NoColor: true,
		In:      strings.NewReader("1\n" + link + "\n"),
		Out:     &out,
	})
	if eof := m.runSetupKharej(context.Background()); eof {
		t.Fatalf("unexpected EOF:\n%s", out.String())
	}
	f, err := tunnels.Load(filepath.Join(khDir, "tunnels.yaml"))
	if err != nil || len(f.Tunnels) != 1 {
		t.Fatalf("load Kharej tunnels.yaml: %v %+v", err, f)
	}
	if f.Tunnels[0].Direction != "reverse" || f.Tunnels[0].Endpoint != "0.0.0.0:29445" {
		t.Fatalf("expected inverted direct->reverse binding 0.0.0.0:29445, got %+v", f.Tunnels[0])
	}
	if !strings.Contains(out.String(), "DAEMON_OFFLINE") {
		t.Fatalf("expected live VerifyTunnelHandshake result in output:\n%s", out.String())
	}

	// 2. Manual Kharej setup (Reverse: Kharej dials Iran IP)
	khMan := t.TempDir()
	var outMan bytes.Buffer
	mMan := New(Options{
		DataDir: khMan,
		NoColor: true,
		In:      strings.NewReader("2\n1\n1\n1\nkh-manual\n29446\n203.0.113.10\n"),
		Out:     &outMan,
	})
	if eof := mMan.runSetupKharej(context.Background()); eof {
		t.Fatalf("unexpected EOF:\n%s", outMan.String())
	}
	id, err := store.LoadIdentity(khMan)
	if err != nil || id.Role != "secondary" {
		t.Fatalf("expected secondary role, got %+v err=%v", id, err)
	}
	fMan, err := tunnels.Load(filepath.Join(khMan, "tunnels.yaml"))
	if err != nil || len(fMan.Tunnels) != 1 || fMan.Tunnels[0].Endpoint != "203.0.113.10:29446" || fMan.Tunnels[0].Direction != "direct" {
		t.Fatalf("unexpected manual Kharej profile: %v %+v", err, fMan)
	}
}

func TestTunnelsManagerAddIsRoleAware(t *testing.T) {
	dir := t.TempDir()
	if _, err := setuplink.EnsureIdentity(dir, "secondary"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	// 'a' triggers Setup Kharej on secondary, then '2' (manual), etc., or EOF exits cleanly.
	m := New(Options{
		DataDir: dir,
		NoColor: true,
		In:      strings.NewReader("a\n"),
		Out:     &out,
	})
	m.manageTunnels(context.Background())
	if !strings.Contains(out.String(), "Setup Kharej (Secondary Node)") {
		t.Fatalf("expected [a] on secondary node to launch Setup Kharej, got:\n%s", out.String())
	}
}

func TestDoctorMaskedReportExport(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer
	m := New(Options{
		DataDir: dir,
		NoColor: true,
		In:      strings.NewReader("m\n"),
		Out:     &out,
	})
	m.manageDoctor()
	if !strings.Contains(out.String(), "IP-Masked Support Report:") {
		t.Fatalf("expected masked support report:\n%s", out.String())
	}
}

func TestConnectionTestUsesInPlaceRenderer(t *testing.T) {
	var buf bytes.Buffer
	r := linktest.NewCoordinatorRenderer(&buf, true)
	r.Render(linktest.CoordSnapshot{Phase: "testing_reverse", Percent: 50, PeerConnected: true})
	if !strings.HasPrefix(buf.String(), "\033[H\033[J") {
		t.Fatalf("expected ANSI in-place cursor home sequence, got %q", buf.String())
	}
}

func TestMigrateLegacyDaemonEnv(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, "daemon.env")
	if err := os.WriteFile(envPath, []byte("RAAH_DARO_ARGS=\"--listen 0.0.0.0:19443\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p, migrated, err := MigrateLegacyDaemonEnv(dir, envPath)
	if err != nil || !migrated || p.Endpoint != "0.0.0.0:19443" {
		t.Fatalf("unexpected migrate result: p=%+v migrated=%v err=%v", p, migrated, err)
	}
	// Second run must be a no-op since tunnels.yaml already exists.
	_, migrated2, err2 := MigrateLegacyDaemonEnv(dir, envPath)
	if err2 != nil || migrated2 {
		t.Fatalf("expected idempotent no-op second migrate, got migrated=%v err=%v", migrated2, err2)
	}
}
