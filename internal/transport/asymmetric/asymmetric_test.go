package asymmetric

import (
	"bytes"
	"net"
	"testing"
	"time"
)

func TestExpandIPSpecs(t *testing.T) {
	ips, err := ExpandIPSpecs([]string{
		"198.51.100.10",
		"198.51.100.12-198.51.100.14",
		"198.51.100.16/30",
		"198.51.100.10", // duplicate should be deduplicated
	})
	if err != nil {
		t.Fatalf("ExpandIPSpecs failed: %v", err)
	}
	want := []string{
		"198.51.100.10",
		"198.51.100.12",
		"198.51.100.13",
		"198.51.100.14",
		"198.51.100.17",
		"198.51.100.18",
	}
	if len(ips) != len(want) {
		t.Fatalf("got %d IPs (%v), want %d (%v)", len(ips), ips, len(want), want)
	}
	for i, w := range want {
		if ips[i].String() != w {
			t.Fatalf("index %d: got %s, want %s", i, ips[i].String(), w)
		}
	}
}

func TestConfigNormalized(t *testing.T) {
	cfg, err := (Config{
		LocalAddr:   "0.0.0.0:9443",
		PeerAddr:    "203.0.113.5:9443",
		SourceIPs:   []string{"198.51.100.1", "198.51.100.2"},
		WireProfile: "fake-tcp",
	}).Normalized()
	if err != nil {
		t.Fatalf("Normalized failed: %v", err)
	}
	if cfg.WireProfile != WireProfileFakeTCP {
		t.Fatalf("got wire profile %q, want %q", cfg.WireProfile, WireProfileFakeTCP)
	}
	if cfg.TTL != DefaultTTL || cfg.MTU != DefaultMTU {
		t.Fatalf("unexpected defaults: ttl=%d mtu=%d", cfg.TTL, cfg.MTU)
	}
	if len(cfg.SourceIPs) != 2 {
		t.Fatalf("expected 2 source IPs, got %d", len(cfg.SourceIPs))
	}

	if _, err := (Config{
		LocalAddr: "0.0.0.0:9443",
		PeerAddr:  "0.0.0.0:9443",
	}).Normalized(); err == nil {
		t.Fatal("expected error for unspecified peer_addr")
	}

	// Default WireProfile (empty) must be fake-tcp, and default PadMax must be 32 (capped at 255).
	defCfg, err := (Config{
		LocalAddr: "0.0.0.0:9443",
		PeerAddr:  "203.0.113.5:9443",
		ObfsKey:   "operator-shared-obfs-secret",
		PadMax:    400,
	}).Normalized()
	if err != nil {
		t.Fatalf("Normalized default profile failed: %v", err)
	}
	if defCfg.WireProfile != WireProfileFakeTCP {
		t.Fatalf("default wire profile = %q, want %q", defCfg.WireProfile, WireProfileFakeTCP)
	}
	if defCfg.PadMax != MaxPadMax {
		t.Fatalf("capped pad_max = %d, want %d", defCfg.PadMax, MaxPadMax)
	}
	zeroPadCfg, err := (Config{
		LocalAddr: "0.0.0.0:9443",
		PeerAddr:  "203.0.113.5:9443",
	}).Normalized()
	if err != nil || zeroPadCfg.PadMax != DefaultPadMax {
		t.Fatalf("expected default pad_max=%d, got %d err=%v", DefaultPadMax, zeroPadCfg.PadMax, err)
	}
}

func TestSourcePoolRotationAndCooldown(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	ips := []net.IP{
		net.ParseIP("198.51.100.1").To4(),
		net.ParseIP("198.51.100.2").To4(),
		net.ParseIP("198.51.100.3").To4(),
	}
	pool := NewSourcePool(ips, nil, 2, 10*time.Second)
	pool.nowFn = func() time.Time { return now }

	if got := pool.Next().String(); got != "198.51.100.1" {
		t.Fatalf("got %s, want 198.51.100.1", got)
	}
	if got := pool.Next().String(); got != "198.51.100.2" {
		t.Fatalf("got %s, want 198.51.100.2", got)
	}

	// Put .2 into cooldown after 2 consecutive failures.
	pool.RecordFailure(ips[1])
	pool.RecordFailure(ips[1])

	if got := pool.Next().String(); got != "198.51.100.3" {
		t.Fatalf("got %s, want 198.51.100.3", got)
	}
	if got := pool.Next().String(); got != "198.51.100.1" {
		t.Fatalf("got %s, want 198.51.100.1", got)
	}
	// .2 must be skipped while cooling down.
	if got := pool.Next().String(); got != "198.51.100.3" {
		t.Fatalf("expected .2 skipped during cooldown, got %s", got)
	}

	// Advance past cooldown; .2 becomes eligible again.
	now = now.Add(11 * time.Second)
	seen2 := false
	for i := 0; i < 3; i++ {
		if pool.Next().String() == "198.51.100.2" {
			seen2 = true
		}
	}
	if !seen2 {
		t.Fatal("expected 198.51.100.2 to re-enter rotation after cooldown")
	}
}

func TestBuildAndParseIPv4UDP(t *testing.T) {
	src := net.ParseIP("198.51.100.9").To4()
	dst := net.ParseIP("203.0.113.7").To4()
	payload := []byte("raah-daro-quic-encrypted-frame-payload")

	raw, err := BuildIPv4UDP(src, dst, 44300, 9443, 64, 0x1234, payload)
	if err != nil {
		t.Fatalf("BuildIPv4UDP failed: %v", err)
	}
	if got := internetChecksum(raw[:ipv4HeaderLen]); got != 0 {
		t.Fatalf("IPv4 header checksum verification failed: got 0x%04x, want 0", got)
	}

	gotSrc, gotSrcPort, gotPayload, ok := ParseIPv4Packet(raw, protoUDP, 9443)
	if !ok {
		t.Fatal("ParseIPv4Packet rejected valid UDP packet")
	}
	if !gotSrc.Equal(src) || gotSrcPort != 44300 || !bytes.Equal(gotPayload, payload) {
		t.Fatalf("parsed mismatch: src=%v port=%d payload=%q", gotSrc, gotSrcPort, gotPayload)
	}
	if _, _, _, ok := ParseIPv4Packet(raw, protoUDP, 9999); ok {
		t.Fatal("expected ParseIPv4Packet to reject mismatched destination port")
	}
}

func TestBuildAndParseIPv4FakeTCP(t *testing.T) {
	src := net.ParseIP("198.51.100.20").To4()
	dst := net.ParseIP("203.0.113.8").To4()
	payload := []byte("raah-daro-faketcp-quic-frame")

	raw, err := BuildIPv4FakeTCP(src, dst, 443, 443, 64, 0x5678, 1001, 2002, payload)
	if err != nil {
		t.Fatalf("BuildIPv4FakeTCP failed: %v", err)
	}
	if got := internetChecksum(raw[:ipv4HeaderLen]); got != 0 {
		t.Fatalf("IPv4 header checksum verification failed: got 0x%04x, want 0", got)
	}

	gotSrc, gotSrcPort, gotPayload, ok := ParseIPv4Packet(raw, protoTCP, 443)
	if !ok {
		t.Fatal("ParseIPv4Packet rejected valid Fake-TCP packet")
	}
	if !gotSrc.Equal(src) || gotSrcPort != 443 || !bytes.Equal(gotPayload, payload) {
		t.Fatalf("parsed mismatch: src=%v port=%d payload=%q", gotSrc, gotSrcPort, gotPayload)
	}
}

func TestObfuscatorSealOpenRoundTripAndNonceUniqueness(t *testing.T) {
	obfs, err := NewObfuscator("test-obfs-key-material", 0)
	if err != nil {
		t.Fatalf("NewObfuscator failed: %v", err)
	}
	if obfs.PadMax() != DefaultPadMax {
		t.Fatalf("default PadMax = %d, want %d", obfs.PadMax(), DefaultPadMax)
	}

	payloads := [][]byte{
		{},
		[]byte("a"),
		[]byte("raah-daro-quic-encrypted-initial-frame"),
		bytes.Repeat([]byte{0x5a}, 1200),
	}
	for _, p := range payloads {
		wire, err := obfs.Seal(p)
		if err != nil {
			t.Fatalf("Seal(%d bytes) failed: %v", len(p), err)
		}
		opened, err := obfs.Open(wire)
		if err != nil {
			t.Fatalf("Open(%d bytes) failed: %v", len(wire), err)
		}
		if !bytes.Equal(opened, p) {
			t.Fatalf("round-trip mismatch for %d-byte payload", len(p))
		}
	}

	sample := []byte("repeated-quic-frame")
	seenNonces := make(map[string]struct{})
	seenWires := make(map[string]struct{})
	for i := 0; i < 64; i++ {
		wire, err := obfs.Seal(sample)
		if err != nil {
			t.Fatalf("Seal iteration %d: %v", i, err)
		}
		nonceKey := string(wire[:obfsNonceSize])
		if _, dup := seenNonces[nonceKey]; dup {
			t.Fatalf("duplicate nonce observed at iteration %d", i)
		}
		seenNonces[nonceKey] = struct{}{}
		seenWires[string(wire)] = struct{}{}
	}
	if len(seenWires) != 64 {
		t.Fatalf("expected 64 distinct ciphertexts, got %d", len(seenWires))
	}
}

func TestObfuscatorPaddingBounds(t *testing.T) {
	plain := []byte("payload-1234")
	for _, tc := range []struct {
		reqMax  int
		wantMax int
	}{
		{0, DefaultPadMax},
		{16, 16},
		{300, MaxPadMax},
	} {
		obfs, err := NewObfuscator("pad-bounds-key", tc.reqMax)
		if err != nil {
			t.Fatalf("NewObfuscator(%d): %v", tc.reqMax, err)
		}
		if obfs.PadMax() != tc.wantMax {
			t.Fatalf("PadMax(%d) = %d, want %d", tc.reqMax, obfs.PadMax(), tc.wantMax)
		}
		minWire := obfsNonceSize + obfsHeaderSize + len(plain)
		maxWire := minWire + tc.wantMax
		lengths := make(map[int]struct{})
		for i := 0; i < 64; i++ {
			wire, err := obfs.Seal(plain)
			if err != nil {
				t.Fatalf("Seal: %v", err)
			}
			if len(wire) < minWire || len(wire) > maxWire {
				t.Fatalf("wire length %d out of bounds [%d, %d]", len(wire), minWire, maxWire)
			}
			lengths[len(wire)] = struct{}{}
			opened, err := obfs.Open(wire)
			if err != nil || !bytes.Equal(opened, plain) {
				t.Fatalf("Open failed or mismatched inside padding test: err=%v", err)
			}
		}
		if len(lengths) < 2 {
			t.Fatalf("expected variable padded lengths across 64 frames, saw only %d unique size", len(lengths))
		}
	}
}

func TestObfuscatorRejectsMalformedFrames(t *testing.T) {
	obfs, err := NewObfuscator("right-key", 16)
	if err != nil {
		t.Fatalf("NewObfuscator: %v", err)
	}
	wrongKey, err := NewObfuscator("wrong-key", 16)
	if err != nil {
		t.Fatalf("NewObfuscator wrong: %v", err)
	}
	if _, err := NewObfuscator("", 16); err == nil {
		t.Fatal("expected error for empty obfs_key")
	}

	for n := 0; n < obfsNonceSize+obfsHeaderSize; n++ {
		if _, err := obfs.Open(make([]byte, n)); err == nil {
			t.Fatalf("expected short frame of %d bytes rejected", n)
		}
	}

	valid, err := obfs.Seal([]byte("hello-quic-world"))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}

	// Truncated ciphertext
	if _, err := obfs.Open(valid[:len(valid)-1]); err == nil {
		t.Fatal("expected truncated wire frame rejected")
	}
	// Trailing byte appended
	if _, err := obfs.Open(append(append([]byte(nil), valid...), 0xaa)); err == nil {
		t.Fatal("expected extended wire frame rejected")
	}
	// Header byte corrupted (padLen changed cleanly invalidates total length check)
	corruptHdr := append([]byte(nil), valid...)
	corruptHdr[obfsNonceSize] ^= 0xff
	if _, err := obfs.Open(corruptHdr); err == nil {
		t.Fatal("expected corrupted header frame rejected")
	}
	// Wrong key opening valid frame
	if _, err := wrongKey.Open(valid); err == nil {
		t.Fatal("expected wrong-key frame rejected")
	}
}

func TestConfigNormalizedReturnAddrAndFakeTCPSYN(t *testing.T) {
	cfg, err := (Config{
		LocalAddr:  "0.0.0.0:9443",
		PeerAddr:   "203.0.113.5:9443",
		ReturnAddr: "198.51.100.77",
	}).Normalized()
	if err != nil {
		t.Fatalf("Normalized with ReturnAddr: %v", err)
	}
	if cfg.ReturnIP == nil || cfg.ReturnIP.String() != "198.51.100.77" {
		t.Fatalf("unexpected ReturnIP: %v", cfg.ReturnIP)
	}
	if _, err := (Config{
		LocalAddr:  "0.0.0.0:9443",
		PeerAddr:   "203.0.113.5:9443",
		ReturnAddr: "0.0.0.0:9443",
	}).Normalized(); err == nil {
		t.Fatal("expected error for unspecified ReturnAddr")
	}

	pkt, err := BuildIPv4FakeTCPSYN(net.IPv4(198, 51, 100, 1), net.IPv4(203, 0, 113, 5), 40000, 443, 64, 1, 123, []byte("syn-probe"))
	if err != nil {
		t.Fatalf("BuildIPv4FakeTCPSYN: %v", err)
	}
	if pkt[20+13] != tcpFlagSYN {
		t.Fatalf("expected SYN flag 0x%02x, got 0x%02x", tcpFlagSYN, pkt[20+13])
	}
	srcIP, srcPort, payload, ok := ParseIPv4Packet(pkt, protoTCP, 443)
	if !ok || srcIP.String() != "198.51.100.1" || srcPort != 40000 || string(payload) != "syn-probe" {
		t.Fatalf("ParseIPv4Packet(SYN) mismatch: ok=%v src=%v:%d payload=%q", ok, srcIP, srcPort, string(payload))
	}
}
