package setuplink

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"raah-daro/internal/peer"
	"raah-daro/internal/tunnels"
)

func TestBundleV2RoundTripAndTamperRejection(t *testing.T) {
	iranDir := t.TempDir()
	on := true
	p := tunnels.Profile{
		Name:      "office-rev",
		Enabled:   &on,
		Direction: "reverse",
		Endpoint:  "0.0.0.0:19443",
		CarryUDP:  true,
		Preset:    "turbo",
		QuotaGB:   250,
		MSS:       1360,
		Mappings: []tunnels.Mapping{
			{Listen: "0.0.0.0:443", Target: "127.0.0.1:2096|127.0.0.1:2097"},
		},
	}

	env, err := BuildEnvelopeFromProfile(iranDir, "193.201.66.143", p, 3)
	if err != nil {
		t.Fatalf("BuildEnvelopeFromProfile: %v", err)
	}
	if env.PeerNodeID == "" || env.PeerFingerprint == "" || env.PeerPubKeyB64 == "" {
		t.Fatalf("expected embedded Ed25519 identity metadata: %+v", env)
	}

	link, err := EncodeBundle(env)
	if err != nil {
		t.Fatalf("EncodeBundle: %v", err)
	}
	if !strings.HasPrefix(link, "rd://") {
		t.Fatalf("expected rd:// prefix, got %q", link)
	}

	gotEnv, err := DecodeBundle(link)
	if err != nil {
		t.Fatalf("DecodeBundle: %v", err)
	}
	if gotEnv.Version != 2 || gotEnv.Host != "193.201.66.143" || gotEnv.PeerNodeID != env.PeerNodeID || gotEnv.Profile.Name != "office-rev" {
		t.Fatalf("decoded bundle mismatch: %+v", gotEnv)
	}

	// Backward-compatible Decode() must also accept v2 links seamlessly.
	gotProf, err := Decode(link)
	if err != nil || gotProf.Name != "office-rev" {
		t.Fatalf("Decode v2 failed: %+v err=%v", gotProf, err)
	}

	// Tampering any byte must fail checksum validation.
	tampered := link[:len(link)-1] + map[bool]string{true: "A", false: "B"}[link[len(link)-1] != 'A']
	if _, err := DecodeBundle(tampered); err == nil {
		t.Fatal("expected tampered rd:// bundle to be rejected")
	}

	// Legacy v1 bare profile Encode -> DecodeBundle must still succeed.
	v1Prof := p
	v1Prof.Peer = env.PeerNodeID
	v1Link, err := Encode(v1Prof)
	if err != nil {
		t.Fatalf("Encode v1: %v", err)
	}
	v1Env, err := DecodeBundle(v1Link)
	if err != nil || v1Env.Version != 1 || v1Env.Profile.Name != "office-rev" {
		t.Fatalf("DecodeBundle v1 failed: %+v err=%v", v1Env, err)
	}
}

func TestApplyBundleAutoTrustsPeerAndSavesYAML(t *testing.T) {
	ctx := context.Background()
	iranDir := t.TempDir()
	kharejDir := t.TempDir()

	on := true
	p := tunnels.Profile{
		Name:      "edge-1",
		Enabled:   &on,
		Direction: "reverse",
		Endpoint:  "0.0.0.0:19443",
		CarryUDP:  true,
		Preset:    "balance",
	}
	env, err := BuildEnvelopeFromProfile(iranDir, "193.201.66.143", p, 3)
	if err != nil {
		t.Fatalf("BuildEnvelopeFromProfile: %v", err)
	}
	link, err := EncodeBundle(env)
	if err != nil {
		t.Fatalf("EncodeBundle: %v", err)
	}

	saved, gotEnv, err := ApplyBundle(ctx, kharejDir, filepath.Join(kharejDir, "absent.sock"), link, "secondary")
	if err != nil {
		t.Fatalf("ApplyBundle: %v", err)
	}
	if saved.Direction != "direct" || saved.Endpoint != "193.201.66.143:19443" {
		t.Fatalf("expected inverted direct dialer to Iran IP, got dir=%q ep=%q", saved.Direction, saved.Endpoint)
	}

	ps, err := peer.NewStore(kharejDir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	trusted, ok := ps.GetPeer(gotEnv.PeerNodeID)
	if !ok || trusted.Fingerprint != gotEnv.PeerFingerprint {
		t.Fatalf("expected Iran peer to be auto-trusted in peers.json, got ok=%v peer=%+v", ok, trusted)
	}

	f, _, _, err := tunnels.ReadProfiles(filepath.Join(kharejDir, "tunnels.yaml"))
	if err != nil || len(f.Tunnels) != 1 || f.Tunnels[0].Name != "edge-1" {
		t.Fatalf("expected saved tunnels.yaml profile edge-1, got %+v err=%v", f.Tunnels, err)
	}
}
