package panel

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/store"
)

func TestPanelPairingCenterEndToEnd(t *testing.T) {
	// 1. Setup Node A (Primary - Iran)
	dirA, err := os.MkdirTemp("", "rd-panel-pair-a-*")
	if err != nil {
		t.Fatalf("MkdirTemp A: %v", err)
	}
	defer os.RemoveAll(dirA)

	idA, err := identity.GenerateIdentity("primary")
	if err != nil {
		t.Fatalf("GenerateIdentity A: %v", err)
	}
	if err := store.SaveIdentity(dirA, idA, true); err != nil {
		t.Fatalf("SaveIdentity A: %v", err)
	}

	ctrlA := newFakeInteractiveBackend()
	srvA, err := NewServer(Config{
		ListenAddr:     "127.0.0.1:0",
		DataDir:        dirA,
		Backend:        ctrlA,
		ControlBackend: ctrlA,
		EnableControls: true,
		AuthToken:      "secret-token-a",
	})
	if err != nil {
		t.Fatalf("NewServer A: %v", err)
	}
	if err := srvA.Start(); err != nil {
		t.Fatalf("Start A: %v", err)
	}
	defer func() { _ = srvA.Shutdown(context.Background()) }()

	// 2. Setup Node B (Secondary - Kharej)
	dirB, err := os.MkdirTemp("", "rd-panel-pair-b-*")
	if err != nil {
		t.Fatalf("MkdirTemp B: %v", err)
	}
	defer os.RemoveAll(dirB)

	idB, err := identity.GenerateIdentity("secondary")
	if err != nil {
		t.Fatalf("GenerateIdentity B: %v", err)
	}
	if err := store.SaveIdentity(dirB, idB, true); err != nil {
		t.Fatalf("SaveIdentity B: %v", err)
	}

	ctrlB := newFakeInteractiveBackend()
	srvB, err := NewServer(Config{
		ListenAddr:     "127.0.0.1:0",
		DataDir:        dirB,
		Backend:        ctrlB,
		ControlBackend: ctrlB,
		EnableControls: true,
		AuthToken:      "secret-token-b",
	})
	if err != nil {
		t.Fatalf("NewServer B: %v", err)
	}
	if err := srvB.Start(); err != nil {
		t.Fatalf("Start B: %v", err)
	}
	defer func() { _ = srvB.Shutdown(context.Background()) }()

	client := &http.Client{Timeout: 5 * time.Second}

	// 3. Test /api/v1/pair/info on Node A
	infoReq, _ := http.NewRequest(http.MethodGet, "http://"+srvA.Addr().String()+"/api/v1/pair/info", nil)
	infoReq.Header.Set("Authorization", "Bearer secret-token-a")
	infoResp, err := client.Do(infoReq)
	if err != nil {
		t.Fatalf("GET /api/v1/pair/info: %v", err)
	}
	defer infoResp.Body.Close()
	if infoResp.StatusCode != http.StatusOK {
		t.Fatalf("info status: got %d, expected 200", infoResp.StatusCode)
	}

	var infoData map[string]any
	if err := json.NewDecoder(infoResp.Body).Decode(&infoData); err != nil {
		t.Fatalf("decode info response: %v", err)
	}
	if infoData["node_id"] != idA.NodeID {
		t.Errorf("node_id mismatch: got %v, want %v", infoData["node_id"], idA.NodeID)
	}
	if infoData["role"] != "primary" {
		t.Errorf("role mismatch: got %v, want primary", infoData["role"])
	}

	// 4. Start Pairing Listener on Node A on ephemeral port (127.0.0.1:0)
	listenPayload := map[string]any{
		"bind":        "127.0.0.1:0",
		"public":      "", // will test bind/public
		"ttl_seconds": 300,
	}
	listenBody, _ := json.Marshal(listenPayload)
	listenReq, _ := http.NewRequest(http.MethodPost, "http://"+srvA.Addr().String()+"/api/v1/pair/listen", bytes.NewReader(listenBody))
	listenReq.Header.Set("Authorization", "Bearer secret-token-a")
	listenReq.Header.Set("Content-Type", "application/json")
	listenResp, err := client.Do(listenReq)
	if err != nil {
		t.Fatalf("POST /api/v1/pair/listen: %v", err)
	}
	defer listenResp.Body.Close()
	if listenResp.StatusCode != http.StatusOK {
		t.Fatalf("listen status: got %d, expected 200", listenResp.StatusCode)
	}

	var listenData map[string]any
	if err := json.NewDecoder(listenResp.Body).Decode(&listenData); err != nil {
		t.Fatalf("decode listen response: %v", err)
	}
	codeRaw, ok := listenData["code"].(string)
	if !ok || codeRaw == "" {
		t.Fatalf("missing or empty pairing code in listen response: %v", listenData)
	}
	qrDataURI, ok := listenData["qr_data_uri"].(string)
	if !ok || !strings.HasPrefix(qrDataURI, "data:image/svg+xml;base64,") {
		t.Errorf("expected valid data:image/svg+xml QR data uri, got %q", qrDataURI)
	}

	// Note actual bound address of activePairSrv
	actualAddr := srvA.activePairSrv.Addr().String()

	// Re-encode pairing code pointing directly to the actual ephemeral port so Node B can connect
	srvA.pairMu.Lock()
	srvA.activePairCode.Address = actualAddr
	joinCode, err := srvA.activePairCode.Encode()
	if err != nil {
		t.Fatalf("activePairCode.Encode: %v", err)
	}
	srvA.activePairMgr.Register(srvA.activePairCode, joinCode)
	srvA.pairMu.Unlock()

	// 5. Test /api/v1/pair/decode on Node B
	decodePayload := map[string]any{"code": joinCode}
	decBody, _ := json.Marshal(decodePayload)
	decReq, _ := http.NewRequest(http.MethodPost, "http://"+srvB.Addr().String()+"/api/v1/pair/decode", bytes.NewReader(decBody))
	decReq.Header.Set("Authorization", "Bearer secret-token-b")
	decReq.Header.Set("Content-Type", "application/json")
	decResp, err := client.Do(decReq)
	if err != nil {
		t.Fatalf("POST /api/v1/pair/decode: %v", err)
	}
	defer decResp.Body.Close()
	if decResp.StatusCode != http.StatusOK {
		t.Fatalf("decode status: got %d, expected 200", decResp.StatusCode)
	}
	var decData map[string]any
	_ = json.NewDecoder(decResp.Body).Decode(&decData)
	if decData["fingerprint"] != idA.Fingerprint {
		t.Errorf("decoded fingerprint mismatch: got %v, want %v", decData["fingerprint"], idA.Fingerprint)
	}
	if decData["expired"] != false {
		t.Errorf("expected code not expired, got %v", decData["expired"])
	}

	// 6. Test /api/v1/pair/join on Node B
	joinPayload := map[string]any{
		"code":            joinCode,
		"timeout_seconds": 10,
	}
	joinBody, _ := json.Marshal(joinPayload)
	joinReq, _ := http.NewRequest(http.MethodPost, "http://"+srvB.Addr().String()+"/api/v1/pair/join", bytes.NewReader(joinBody))
	joinReq.Header.Set("Authorization", "Bearer secret-token-b")
	joinReq.Header.Set("Content-Type", "application/json")
	joinResp, err := client.Do(joinReq)
	if err != nil {
		t.Fatalf("POST /api/v1/pair/join: %v", err)
	}
	defer joinResp.Body.Close()
	if joinResp.StatusCode != http.StatusOK {
		var errData map[string]any
		_ = json.NewDecoder(joinResp.Body).Decode(&errData)
		t.Fatalf("join status: got %d, expected 200, err: %v", joinResp.StatusCode, errData)
	}

	// 7. Verify both sides have each other in peerStore
	psA, err := peer.NewStore(dirA)
	if err != nil {
		t.Fatalf("peer.NewStore A: %v", err)
	}
	psB, err := peer.NewStore(dirB)
	if err != nil {
		t.Fatalf("peer.NewStore B: %v", err)
	}

	// Wait up to 1 second for Node A's background watcher to update
	time.Sleep(800 * time.Millisecond)

	peerOnA, foundOnA := psA.GetPeer(idB.NodeID)
	if !foundOnA {
		t.Fatalf("Node B not found in Node A's peer store")
	}
	if peerOnA.Fingerprint != idB.Fingerprint {
		t.Errorf("Node B fingerprint mismatch in A's store")
	}

	peerOnB, foundOnB := psB.GetPeer(idA.NodeID)
	if !foundOnB {
		t.Fatalf("Node A not found in Node B's peer store")
	}
	if peerOnB.Fingerprint != idA.Fingerprint {
		t.Errorf("Node A fingerprint mismatch in B's store")
	}

	// 8. Test /api/v1/pair/status on Node A
	stReq, _ := http.NewRequest(http.MethodGet, "http://"+srvA.Addr().String()+"/api/v1/pair/status", nil)
	stReq.Header.Set("Authorization", "Bearer secret-token-a")
	stResp, err := client.Do(stReq)
	if err != nil {
		t.Fatalf("GET /api/v1/pair/status: %v", err)
	}
	defer stResp.Body.Close()
	var stData map[string]any
	_ = json.NewDecoder(stResp.Body).Decode(&stData)
	if stData["status"] != "paired" {
		t.Errorf("expected Node A pair status 'paired', got %v", stData["status"])
	}
}
