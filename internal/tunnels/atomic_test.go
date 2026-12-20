package tunnels

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveAtomicAndRollback(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tunnels.yaml")
	on := true
	v1 := File{
		Version: 1,
		Tunnels: []Profile{{
			Name:      "alpha",
			Peer:      "peer-a",
			Enabled:   &on,
			Direction: "reverse",
			Endpoint:  "0.0.0.0:19443",
			Preset:    "balance",
		}},
	}
	if err := SaveAtomic(path, v1); err != nil {
		t.Fatalf("SaveAtomic v1: %v", err)
	}
	v2 := File{
		Version: 1,
		Tunnels: []Profile{{
			Name:      "alpha",
			Peer:      "peer-a",
			Enabled:   &on,
			Direction: "reverse",
			Endpoint:  "0.0.0.0:19444",
			Preset:    "turbo",
		}},
	}
	if err := SaveAtomic(path, v2); err != nil {
		t.Fatalf("SaveAtomic v2: %v", err)
	}
	if _, err := os.Stat(path + ".bak"); err != nil {
		t.Fatalf("expected .bak file after overwrite: %v", err)
	}

	// Invalid config must be rejected without corrupting tunnels.yaml.
	bad := File{
		Version: 1,
		Tunnels: []Profile{{
			Name:      "alpha",
			Peer:      "",
			Enabled:   &on,
			Direction: "sideways",
			Endpoint:  "not-an-endpoint",
		}},
	}
	if err := SaveAtomic(path, bad); err == nil {
		t.Fatal("expected SaveAtomic to reject invalid config")
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load after rejected write: %v", err)
	}
	if len(loaded.Tunnels) != 1 || loaded.Tunnels[0].Endpoint != "0.0.0.0:19444" {
		t.Fatalf("unexpected tunnels after rejected write: %+v", loaded.Tunnels)
	}

	// RestoreBackup must cleanly revert to v1.
	if err := RestoreBackup(path); err != nil {
		t.Fatalf("RestoreBackup: %v", err)
	}
	reverted, err := Load(path)
	if err != nil {
		t.Fatalf("Load after RestoreBackup: %v", err)
	}
	if reverted.Tunnels[0].Endpoint != "0.0.0.0:19443" {
		t.Fatalf("expected reverted endpoint 0.0.0.0:19443, got %q", reverted.Tunnels[0].Endpoint)
	}

	// DiffProfile captures changed fields cleanly.
	diffs := DiffProfile(&v1.Tunnels[0], &v2.Tunnels[0])
	if len(diffs) < 2 {
		t.Fatalf("expected at least 2 diffs, got %+v", diffs)
	}
}

func TestVerifyTunnelHandshakeRootCauses(t *testing.T) {
	dir := t.TempDir()
	on := true
	p := Profile{
		Name:      "alpha",
		Peer:      "pending-peer",
		Enabled:   &on,
		Direction: "reverse",
		Endpoint:  "0.0.0.0:19443",
	}
	res := VerifyTunnelHandshake(context.Background(), dir, p, false)
	if res.Code != HandshakeDaemonOffline || res.OK {
		t.Fatalf("expected DAEMON_OFFLINE, got %+v", res)
	}
	res2 := VerifyTunnelHandshake(context.Background(), dir, p, true)
	if res2.Code != HandshakePeerUntrusted || res2.OK {
		t.Fatalf("expected PEER_UNTRUSTED, got %+v", res2)
	}
	if !strings.Contains(res2.String(), "PEER_UNTRUSTED") {
		t.Fatalf("unexpected String(): %q", res2.String())
	}
}
