package setuplink

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"path/filepath"
	"testing"
	"time"

	"raah-daro/internal/peer"
	"raah-daro/internal/store"
	"raah-daro/internal/tunnels"
)

func TestForceEndpointHost(t *testing.T) {
	cases := []struct{ in, host, want string }{
		{"198.51.100.20:19443", "0.0.0.0", "0.0.0.0:19443"},
		{"wss://198.51.100.20:19444/rd-ws", "0.0.0.0", "wss://0.0.0.0:19444/rd-ws"},
		{"quic://0.0.0.0:19445", "203.0.113.10", "quic://203.0.113.10:19445"},
		{"split-http://198.51.100.20:19448/api/v1/stream", "0.0.0.0", "split-http://0.0.0.0:19448/api/v1/stream"},
	}
	for _, tc := range cases {
		if got := ForceEndpointHost(tc.in, tc.host); got != tc.want {
			t.Fatalf("ForceEndpointHost(%q, %q) = %q, want %q", tc.in, tc.host, got, tc.want)
		}
	}
}

func TestMutualBootstrapE2EAndReplayRejected(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	iranDir := t.TempDir()
	kharejDir := t.TempDir()

	iranID, err := EnsureIdentity(iranDir, "primary")
	if err != nil {
		t.Fatalf("EnsureIdentity Iran: %v", err)
	}
	on := true
	iranProf := tunnels.Profile{
		Name:      "edge-mtls",
		Peer:      PendingPeerSentinel,
		Enabled:   &on,
		Direction: "reverse",
		Endpoint:  "0.0.0.0:19443",
		CarryUDP:  true,
		Preset:    "balance",
	}
	tPath := filepath.Join(iranDir, "tunnels.yaml")
	if err := tunnels.EditProfile(tPath, "empty", "", iranProf, func(tunnels.Profile) error { return nil }); err != nil {
		t.Fatalf("save Iran tunnels.yaml: %v", err)
	}

	bPort, stopBoot, err := StartBootstrapListener(ctx, iranDir, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartBootstrapListener: %v", err)
	}
	defer stopBoot()

	env, err := BuildEnvelopeFromProfile(iranDir, "127.0.0.1", iranProf, 3)
	if err != nil {
		t.Fatalf("BuildEnvelopeFromProfile: %v", err)
	}
	env.BootstrapPort = bPort
	if env.Profile.Peer == iranID.NodeID {
		t.Fatal("Iran envelope must NOT set Peer to self NodeID")
	}

	link, err := EncodeBundle(env)
	if err != nil {
		t.Fatalf("EncodeBundle: %v", err)
	}

	// Kharej applies the link -> completes TLS 1.3 pinned reciprocal Ed25519 trust!
	saved, _, err := ApplyBundle(ctx, kharejDir, filepath.Join(kharejDir, "absent.sock"), link, "secondary")
	if err != nil {
		t.Fatalf("ApplyBundle: %v", err)
	}
	if saved.Direction != "direct" || saved.Endpoint != "127.0.0.1:19443" {
		t.Fatalf("unexpected Kharej profile: %+v", saved)
	}

	kharejID, err := store.LoadIdentity(kharejDir)
	if err != nil {
		t.Fatalf("LoadIdentity Kharej: %v", err)
	}

	// Verify MUTUAL trust: Iran pinned Kharej AND Kharej pinned Iran!
	iranPeers, _ := peer.NewStore(iranDir)
	if p, ok := iranPeers.GetPeer(kharejID.NodeID); !ok || p.Fingerprint != kharejID.Fingerprint {
		t.Fatalf("Iran did not pin Kharej! ok=%v peer=%+v", ok, p)
	}
	kharejPeers, _ := peer.NewStore(kharejDir)
	if p, ok := kharejPeers.GetPeer(iranID.NodeID); !ok || p.Fingerprint != iranID.Fingerprint {
		t.Fatalf("Kharej did not pin Iran! ok=%v peer=%+v", ok, p)
	}

	// Verify Iran's tunnels.yaml was bound from pending-peer to Kharej's REAL NodeID.
	f, _, _, err := tunnels.ReadProfiles(tPath)
	if err != nil || len(f.Tunnels) != 1 || f.Tunnels[0].Peer != kharejID.NodeID {
		t.Fatalf("expected Iran tunnel Peer=%s, got %+v err=%v", kharejID.NodeID, f.Tunnels, err)
	}

	// Replay of the burned token MUST be rejected!
	if err := ExchangeBootstrap(ctx, "127.0.0.1", bPort, env.BootstrapToken, iranID.Fingerprint, kharejID); err == nil {
		t.Fatal("expected replayed bootstrap token to be rejected")
	}

	// Real mutual TLS 1.3 handshake using the pinned peers MUST succeed!
	iranCert, _ := tls.X509KeyPair(iranID.CertificatePEM, iranID.PrivateKeyPEM)
	kharejCert, _ := tls.X509KeyPair(kharejID.CertificatePEM, kharejID.PrivateKeyPEM)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates:       []tls.Certificate{iranCert},
		ClientAuth:         tls.RequireAnyClientCert,
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			parsed, e := x509.ParseCertificate(raw[0])
			if e != nil {
				return e
			}
			fp := certEd25519Fingerprint(parsed)
			if p, ok := iranPeers.GetPeer(kharejID.NodeID); !ok || p.Fingerprint != fp {
				return context.DeadlineExceeded
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("mTLS listen: %v", err)
	}
	defer ln.Close()
	go func() {
		c, e := ln.Accept()
		if e != nil {
			return
		}
		defer c.Close()
		_, _ = c.Write([]byte("OK"))
	}()

	cli, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{
		Certificates:       []tls.Certificate{kharejCert},
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			parsed, e := x509.ParseCertificate(raw[0])
			if e != nil {
				return e
			}
			fp := certEd25519Fingerprint(parsed)
			if p, ok := kharejPeers.GetPeer(iranID.NodeID); !ok || p.Fingerprint != fp {
				return context.DeadlineExceeded
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("mTLS dial failed: %v", err)
	}
	defer cli.Close()
	buf := make([]byte, 2)
	if n, err := cli.Read(buf); err != nil || string(buf[:n]) != "OK" {
		t.Fatalf("mTLS read failed: %q err=%v", string(buf[:n]), err)
	}
}

func TestApplyBundleDirectInvertsToWildcardBindOnKharej(t *testing.T) {
	ctx := context.Background()
	iranDir := t.TempDir()
	kharejDir := t.TempDir()
	on := true
	p := tunnels.Profile{
		Name:      "direct-edge",
		Peer:      PendingPeerSentinel,
		Enabled:   &on,
		Direction: "direct",
		Endpoint:  "198.51.100.20:19443",
		CarryUDP:  true,
		Preset:    "balance",
	}
	env, err := BuildEnvelopeFromProfile(iranDir, "203.0.113.10", p, 3)
	if err != nil {
		t.Fatalf("BuildEnvelopeFromProfile: %v", err)
	}
	link, err := EncodeBundle(env)
	if err != nil {
		t.Fatalf("EncodeBundle: %v", err)
	}
	saved, _, err := ApplyBundle(ctx, kharejDir, filepath.Join(kharejDir, "absent.sock"), link, "secondary")
	if err != nil {
		t.Fatalf("ApplyBundle: %v", err)
	}
	if saved.Direction != "reverse" || saved.Endpoint != "0.0.0.0:19443" {
		t.Fatalf("expected direct->reverse wildcard bind on Kharej, got dir=%q ep=%q", saved.Direction, saved.Endpoint)
	}
}

func TestHostedBootstrapPersistsAndCompletesExchange(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	iranDir := t.TempDir()
	kharejDir := t.TempDir()
	defer StopHostedBootstrap(iranDir)

	if _, err := EnsureIdentity(iranDir, "primary"); err != nil {
		t.Fatalf("EnsureIdentity Iran: %v", err)
	}
	on := true
	prof := tunnels.Profile{
		Name:      "hosted-rev",
		Peer:      PendingPeerSentinel,
		Enabled:   &on,
		Direction: "reverse",
		Endpoint:  "0.0.0.0:19443",
		CarryUDP:  true,
		Preset:    "balance",
	}
	if err := tunnels.EditProfile(filepath.Join(iranDir, "tunnels.yaml"), "empty", "", prof, func(tunnels.Profile) error { return nil }); err != nil {
		t.Fatalf("save Iran profile: %v", err)
	}

	port1, err := EnsureHostedBootstrap(iranDir, "127.0.0.1:0", 2*time.Minute)
	if err != nil || port1 <= 0 {
		t.Fatalf("EnsureHostedBootstrap: port=%d err=%v", port1, err)
	}
	port2, err := EnsureDaemonBootstrap(ctx, iranDir, filepath.Join(iranDir, "absent.sock"))
	if err != nil || port2 != port1 {
		t.Fatalf("expected EnsureDaemonBootstrap to reuse port %d, got %d err=%v", port1, port2, err)
	}

	env, err := BuildEnvelopeFromProfile(iranDir, "127.0.0.1", prof, 3)
	if err != nil {
		t.Fatalf("BuildEnvelopeFromProfile: %v", err)
	}
	env.BootstrapPort = port2
	link, err := EncodeBundle(env)
	if err != nil {
		t.Fatalf("EncodeBundle: %v", err)
	}
	if _, _, err := ApplyBundle(ctx, kharejDir, filepath.Join(kharejDir, "absent.sock"), link, "secondary"); err != nil {
		t.Fatalf("ApplyBundle against hosted bootstrap: %v", err)
	}
	khID, _ := store.LoadIdentity(kharejDir)
	iranPeers, _ := peer.NewStore(iranDir)
	if _, ok := iranPeers.GetPeer(khID.NodeID); !ok {
		t.Fatalf("expected Iran to pin Kharej %s after hosted bootstrap exchange", khID.NodeID)
	}
}
