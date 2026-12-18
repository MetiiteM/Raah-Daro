package peer

import (
	"os"
	"testing"
	"time"
)

func TestPeerStore(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "raah-daro-peers-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store, err := NewStore(tempDir)
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}

	if len(store.ListPeers()) != 0 {
		t.Errorf("expected 0 peers in fresh store")
	}

	p1 := &Peer{
		NodeID:      "node-1234567890abcdef",
		Fingerprint: "fp1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef",
		Role:        "secondary",
		LastAddress: "192.0.2.10:8443",
		PairedAt:    time.Now().UTC(),
		Status:      "paired",
	}

	if err := store.AddOrUpdatePeer(p1); err != nil {
		t.Fatalf("AddOrUpdatePeer failed: %v", err)
	}

	// Retrieve
	got, ok := store.GetPeer(p1.NodeID)
	if !ok {
		t.Fatalf("expected peer %s to be found", p1.NodeID)
	}
	if got.Fingerprint != p1.Fingerprint {
		t.Errorf("fingerprint mismatch: %s vs %s", got.Fingerprint, p1.Fingerprint)
	}

	// Find by fingerprint
	found, ok := store.FindByFingerprint(p1.Fingerprint)
	if !ok || found.NodeID != p1.NodeID {
		t.Errorf("FindByFingerprint failed")
	}

	// Reload from disk to verify persistence
	store2, err := NewStore(tempDir)
	if err != nil {
		t.Fatalf("failed to reload store: %v", err)
	}

	got2, ok := store2.GetPeer(p1.NodeID)
	if !ok || got2.NodeID != p1.NodeID {
		t.Errorf("failed to retrieve peer from reloaded store")
	}

	// Remove peer
	if err := store2.RemovePeer(p1.NodeID); err != nil {
		t.Fatalf("RemovePeer failed: %v", err)
	}

	if len(store2.ListPeers()) != 0 {
		t.Errorf("expected 0 peers after removal")
	}
}
