package doctor

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"raah-daro/internal/forwarder"
	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/store"
)

func TestDoctorReadOnlyAndHealthyNode(t *testing.T) {
	dir, _ := os.MkdirTemp("", "rd-doctor-ok-*")
	defer os.RemoveAll(dir)

	id, _ := identity.GenerateIdentity("primary")
	if err := store.SaveIdentity(dir, id, true); err != nil {
		t.Fatalf("SaveIdentity: %v", err)
	}
	peerID, _ := identity.GenerateIdentity("secondary")
	ps, _ := peer.NewStore(dir)
	_ = ps.AddOrUpdatePeer(&peer.Peer{
		NodeID:      peerID.NodeID,
		Fingerprint: peerID.Fingerprint,
		Role:        peerID.Role,
		Status:      "paired",
	})
	ms, _ := forwarder.NewMapStore(dir)
	if _, err := ms.AddRuleWithOptions(forwarder.AddRuleOptions{
		Protocol:      forwarder.ProtoTCP,
		ListenAddr:    "[::1]:8443",
		TargetAddr:    "[::1]:9443",
		ProxyProtocol: forwarder.ProxyProtocolV2,
	}); err != nil {
		t.Fatalf("AddRuleWithOptions ipv6 tcp v2: %v", err)
	}
	if _, err := ms.AddRuleWithOptions(forwarder.AddRuleOptions{
		Protocol:   forwarder.ProtoUDP,
		ListenAddr: "[::1]:8443",
		TargetAddr: "127.0.0.1:9443",
	}); err != nil {
		t.Fatalf("AddRuleWithOptions ipv6 udp: %v", err)
	}

	// Snapshot files before doctor runs to verify strict read-only behavior
	beforeEntries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir before: %v", err)
	}

	time.Sleep(10 * time.Millisecond)
	rep := Run(Options{DataDir: dir})

	if rep.OverallStatus == StatusFail || rep.FailCount > 0 {
		t.Fatalf("expected healthy node to have 0 failures, got report: %+v", rep)
	}

	afterEntries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir after: %v", err)
	}
	if len(beforeEntries) != len(afterEntries) {
		t.Fatalf("doctor modified directory entries! before=%d after=%d", len(beforeEntries), len(afterEntries))
	}
	for i := range beforeEntries {
		bInfo, _ := beforeEntries[i].Info()
		aInfo, _ := afterEntries[i].Info()
		if beforeEntries[i].Name() != afterEntries[i].Name() || !bInfo.ModTime().Equal(aInfo.ModTime()) {
			t.Fatalf("doctor mutated file %s", beforeEntries[i].Name())
		}
	}
}

func TestDoctorDetectsMissingAndUnsafePermissions(t *testing.T) {
	missingDir := filepath.Join(os.TempDir(), "rd-doctor-missing-nonexistent-xyz")
	repMissing := Run(Options{DataDir: missingDir})
	if repMissing.OverallStatus != StatusFail || repMissing.FailCount == 0 {
		t.Fatalf("expected FAIL for missing node directory, got %+v", repMissing)
	}

	if runtime.GOOS != "windows" {
		dir, _ := os.MkdirTemp("", "rd-doctor-perm-*")
		defer os.RemoveAll(dir)

		id, _ := identity.GenerateIdentity("secondary")
		if err := store.SaveIdentity(dir, id, true); err != nil {
			t.Fatalf("SaveIdentity: %v", err)
		}
		keyPath := filepath.Join(dir, store.KeyFileName)
		if err := os.Chmod(keyPath, 0644); err != nil {
			t.Fatalf("chmod key: %v", err)
		}

		repPerm := Run(Options{DataDir: dir})
		if repPerm.OverallStatus != StatusFail || repPerm.FailCount == 0 {
			t.Fatalf("expected FAIL for world-readable node.key, got %+v", repPerm)
		}
	}

	// Verify broken policy.yaml triggers FAIL cleanly
	badDir, _ := os.MkdirTemp("", "rd-doctor-badpol-*")
	defer os.RemoveAll(badDir)
	idBad, _ := identity.GenerateIdentity("primary")
	_ = store.SaveIdentity(badDir, idBad, true)
	_ = os.WriteFile(filepath.Join(badDir, "policy.yaml"), []byte("mode: bogus_mode\n"), 0600)
	repBadPol := Run(Options{DataDir: badDir})
	if repBadPol.OverallStatus != StatusFail || repBadPol.FailCount == 0 {
		t.Fatalf("expected FAIL for invalid policy.yaml, got %+v", repBadPol)
	}

	// Verify invalid mappings.json (e.g. udp + proxy_protocol v2) triggers FAIL cleanly
	badMapDir, _ := os.MkdirTemp("", "rd-doctor-badmap-*")
	defer os.RemoveAll(badMapDir)
	_ = store.SaveIdentity(badMapDir, idBad, true)
	_ = os.WriteFile(filepath.Join(badMapDir, "mappings.json"), []byte(`[{"id":"m1","protocol":"udp","listen_addr":"[::1]:5353","target_addr":"127.0.0.1:53","proxy_protocol":"v2","enabled":true}]`), 0600)
	repBadMap := Run(Options{DataDir: badMapDir})
	if repBadMap.OverallStatus != StatusFail || repBadMap.FailCount == 0 {
		t.Fatalf("expected FAIL for invalid udp+proxy_protocol mapping rule, got %+v", repBadMap)
	}
}
