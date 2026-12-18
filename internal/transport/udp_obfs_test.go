package transport

import (
	"bytes"
	"net"
	"testing"
	"time"

	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/transport/asymmetric"
)

func TestParseHostPortRangeAndEndpoint(t *testing.T) {
	ep, err := ParseEndpoint("udp-obfs://198.51.100.10:20000-20015")
	if err != nil {
		t.Fatalf("ParseEndpoint failed on port-hopping URI: %v", err)
	}
	if ep.Carrier != CarrierUDPObfs || ep.Addr != "198.51.100.10:20000-20015" {
		t.Fatalf("unexpected endpoint: %+v", ep)
	}

	host, lo, hi, err := parseHostPortRange(ep.Addr)
	if err != nil || host != "198.51.100.10" || lo != 20000 || hi != 20015 {
		t.Fatalf("unexpected parsed range: host=%q lo=%d hi=%d err=%v", host, lo, hi, err)
	}

	if _, _, _, err := parseHostPortRange("198.51.100.10:20000-20100"); err == nil {
		t.Fatal("expected error for port range exceeding 64 ports")
	}
	if _, _, _, err := parseHostPortRange("198.51.100.10:20010-20005"); err == nil {
		t.Fatal("expected error for inverted port range")
	}
}

func TestDerivePairObfsKeySymmetry(t *testing.T) {
	idA, err := identity.GenerateIdentity("primary")
	if err != nil {
		t.Fatalf("GenerateIdentity A failed: %v", err)
	}
	idB, err := identity.GenerateIdentity("secondary")
	if err != nil {
		t.Fatalf("GenerateIdentity B failed: %v", err)
	}

	psA, err := peer.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("peer store A: %v", err)
	}
	if err := psA.AddOrUpdatePeer(&peer.Peer{NodeID: idB.NodeID, Fingerprint: idB.Fingerprint, Role: "secondary", Status: "paired"}); err != nil {
		t.Fatalf("AddOrUpdatePeer B to A: %v", err)
	}

	psB, err := peer.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("peer store B: %v", err)
	}
	if err := psB.AddOrUpdatePeer(&peer.Peer{NodeID: idA.NodeID, Fingerprint: idA.Fingerprint, Role: "primary", Status: "paired"}); err != nil {
		t.Fatalf("AddOrUpdatePeer A to B: %v", err)
	}

	keyA := derivePairObfsKey(idA, psA, "udp-obfs-v1", defaultUDPObfsKey)
	keyB := derivePairObfsKey(idB, psB, "udp-obfs-v1", defaultUDPObfsKey)
	if keyA == defaultUDPObfsKey || keyA != keyB {
		t.Fatalf("expected symmetric non-default pair keys: A=%q B=%q", keyA, keyB)
	}
}

func TestMultiPortAndHoppingPacketConnRoundTrip(t *testing.T) {
	srv, err := newMultiPortPacketConn("127.0.0.1", 29400, 29403)
	if err != nil {
		t.Skipf("unable to bind loopback test ports 29400-29403: %v", err)
	}
	defer srv.Close()

	rawCli, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("client udp listen failed: %v", err)
	}
	cli := newHoppingPacketConn(rawCli, net.IPv4(127, 0, 0, 1), 29400, 29403, 5*time.Millisecond)
	defer cli.Close()

	// Send two packets across a hop boundary and verify both arrive and receive replies.
	for i := 0; i < 2; i++ {
		msg := []byte("hop-ping-" + string(rune('A'+i)))
		if _, err := cli.WriteTo(msg, cli.canonicalAddr); err != nil {
			t.Fatalf("client WriteTo #%d failed: %v", i, err)
		}
		_ = srv.SetReadDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, 128)
		n, raddr, err := srv.ReadFrom(buf)
		if err != nil {
			t.Fatalf("server ReadFrom #%d failed: %v", i, err)
		}
		if !bytes.Equal(buf[:n], msg) {
			t.Fatalf("server got %q, want %q", buf[:n], msg)
		}
		if _, err := srv.WriteTo(buf[:n], raddr); err != nil {
			t.Fatalf("server WriteTo #%d failed: %v", i, err)
		}
		_ = cli.SetReadDeadline(time.Now().Add(2 * time.Second))
		rn, _, err := cli.ReadFrom(buf)
		if err != nil {
			t.Fatalf("client ReadFrom #%d failed: %v", i, err)
		}
		if !bytes.Equal(buf[:rn], msg) {
			t.Fatalf("client got %q, want %q", buf[:rn], msg)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestObfsSealIntoAndFakeTCPInto(t *testing.T) {
	obfs, err := asymmetric.NewObfuscator("test-zero-alloc-key", 16)
	if err != nil {
		t.Fatalf("NewObfuscator: %v", err)
	}
	dst := make([]byte, 2048)
	plain := []byte("quic-encrypted-datagram-sample")
	wire, err := obfs.SealInto(dst, plain)
	if err != nil {
		t.Fatalf("SealInto: %v", err)
	}
	got, err := obfs.Open(wire)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("Open mismatch: got=%q err=%v", got, err)
	}

	pktDst := make([]byte, 2048)
	pkt, err := asymmetric.BuildIPv4FakeTCPInto(pktDst, net.IPv4(198, 51, 100, 1), net.IPv4(203, 0, 113, 2), 443, 19446, 64, 1, 100, 200, wire)
	if err != nil {
		t.Fatalf("BuildIPv4FakeTCPInto: %v", err)
	}
	if len(pkt) != 20+20+len(wire) {
		t.Fatalf("unexpected Fake-TCP packet length %d", len(pkt))
	}
}
