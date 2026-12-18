package pairing

import (
	"net"
	"os"
	"testing"
	"time"

	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
)

func TestEndToEndPairing(t *testing.T) {
	serverDir, err := os.MkdirTemp("", "raah-daro-server-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(serverDir)

	clientDir, err := os.MkdirTemp("", "raah-daro-client-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(clientDir)

	// 1. Generate identities
	serverID, err := identity.GenerateIdentity("primary")
	if err != nil {
		t.Fatalf("failed to generate server identity: %v", err)
	}

	clientID, err := identity.GenerateIdentity("secondary")
	if err != nil {
		t.Fatalf("failed to generate client identity: %v", err)
	}

	// 2. Setup stores & manager
	serverPeerStore, err := peer.NewStore(serverDir)
	if err != nil {
		t.Fatalf("failed to create server peer store: %v", err)
	}

	clientPeerStore, err := peer.NewStore(clientDir)
	if err != nil {
		t.Fatalf("failed to create client peer store: %v", err)
	}

	mgr := NewManager()

	// 3. Start Pairing Server on random loopback port
	srv, err := NewServer(serverID, mgr, serverPeerStore, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to create server: %v", err)
	}
	if err := srv.Start(); err != nil {
		t.Fatalf("failed to start server: %v", err)
	}
	defer srv.Close()

	serverAddr := srv.Addr().String()

	// 4. Generate Pairing Code
	code, rawCode, err := GeneratePairingCode(serverID.Fingerprint, serverAddr, 5*time.Minute)
	if err != nil {
		t.Fatalf("failed to generate pairing code: %v", err)
	}
	mgr.Register(code, rawCode)

	// 5. Client joins pairing
	pairedPeer, err := JoinPairing(clientID, JoinLink(rawCode), clientPeerStore, 5*time.Second)
	if err != nil {
		t.Fatalf("JoinPairing failed: %v", err)
	}

	if pairedPeer.NodeID != serverID.NodeID {
		t.Errorf("server NodeID mismatch: %s vs %s", pairedPeer.NodeID, serverID.NodeID)
	}
	if pairedPeer.Fingerprint != serverID.Fingerprint {
		t.Errorf("server Fingerprint mismatch: %s vs %s", pairedPeer.Fingerprint, serverID.Fingerprint)
	}

	// Give server goroutine a moment to persist
	time.Sleep(50 * time.Millisecond)

	// 6. Verify server saved client peer
	savedClientPeer, ok := serverPeerStore.GetPeer(clientID.NodeID)
	if !ok {
		t.Fatalf("server did not save client peer")
	}
	if savedClientPeer.Fingerprint != clientID.Fingerprint {
		t.Errorf("client Fingerprint saved on server mismatch")
	}

	// 7. Verify code is consumed (single-use enforcement)
	_, err = JoinPairing(clientID, rawCode, clientPeerStore, 2*time.Second)
	if err == nil {
		t.Fatalf("expected second attempt with same code to be rejected")
	}
}

func TestPairingFingerprintMismatch(t *testing.T) {
	serverDir, _ := os.MkdirTemp("", "raah-daro-srv-*")
	defer os.RemoveAll(serverDir)
	clientDir, _ := os.MkdirTemp("", "raah-daro-cli-*")
	defer os.RemoveAll(clientDir)

	serverID, _ := identity.GenerateIdentity("primary")
	clientID, _ := identity.GenerateIdentity("secondary")

	serverPeerStore, _ := peer.NewStore(serverDir)
	clientPeerStore, _ := peer.NewStore(clientDir)
	mgr := NewManager()

	srv, err := NewServer(serverID, mgr, serverPeerStore, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to create server: %v", err)
	}
	_ = srv.Start()
	defer srv.Close()

	// Generate pairing code with a FAKE fingerprint
	fakeFP := "0000000000000000000000000000000000000000000000000000000000000000"
	code, rawCode, err := GeneratePairingCode(fakeFP, srv.Addr().String(), 5*time.Minute)
	if err != nil {
		t.Fatalf("failed to generate code: %v", err)
	}
	mgr.Register(code, rawCode)

	// Client must reject server certificate due to fingerprint mismatch
	_, err = JoinPairing(clientID, rawCode, clientPeerStore, 2*time.Second)
	if err == nil {
		t.Fatal("expected client to reject server certificate due to fingerprint mismatch")
	}
}

func TestIPv6EndToEndPairing(t *testing.T) {
	probe, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skip("IPv6 loopback [::1] unavailable on this host")
	}
	_ = probe.Close()

	srvDir, _ := os.MkdirTemp("", "raah-daro-v6srv-*")
	defer os.RemoveAll(srvDir)
	cliDir, _ := os.MkdirTemp("", "raah-daro-v6cli-*")
	defer os.RemoveAll(cliDir)

	srvID, _ := identity.GenerateIdentity("primary")
	cliID, _ := identity.GenerateIdentity("secondary")
	srvPeers, _ := peer.NewStore(srvDir)
	cliPeers, _ := peer.NewStore(cliDir)
	mgr := NewManager()

	srv, err := NewServer(srvID, mgr, srvPeers, "[::1]:0")
	if err != nil {
		t.Fatalf("NewServer IPv6 failed: %v", err)
	}
	if err := srv.Start(); err != nil {
		t.Fatalf("Start IPv6 failed: %v", err)
	}
	defer srv.Close()

	code, rawCode, err := GeneratePairingCode(srvID.Fingerprint, srv.Addr().String(), 5*time.Minute)
	if err != nil {
		t.Fatalf("GeneratePairingCode IPv6 failed: %v", err)
	}
	mgr.Register(code, rawCode)

	paired, err := JoinPairing(cliID, rawCode, cliPeers, 5*time.Second)
	if err != nil {
		t.Fatalf("JoinPairing IPv6 failed: %v", err)
	}
	if paired.LastAddress != "::1" {
		t.Fatalf("expected stripped IPv6 LastAddress '::1', got %q", paired.LastAddress)
	}
}
