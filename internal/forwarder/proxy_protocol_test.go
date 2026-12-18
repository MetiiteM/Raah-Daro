package forwarder

import (
	"bytes"
	"net/netip"
	"testing"
)

func TestNormalizeProxyProtocol(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", ProxyProtocolNone, false},
		{"none", ProxyProtocolNone, false},
		{"OFF", ProxyProtocolNone, false},
		{"v2", ProxyProtocolV2, false},
		{"PROXY_V2", ProxyProtocolV2, false},
		{"v1", ProxyProtocolV1, false},
		{"bogus", "", true},
	}

	for _, tc := range cases {
		got, err := NormalizeProxyProtocol(tc.in)
		if (err != nil) != tc.wantErr {
			t.Errorf("NormalizeProxyProtocol(%q) err=%v wantErr=%v", tc.in, err, tc.wantErr)
			continue
		}
		if got != tc.want {
			t.Errorf("NormalizeProxyProtocol(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestEncodeAndReadProxyV2Vectors(t *testing.T) {
	t.Run("IPv4", func(t *testing.T) {
		raw := EncodeProxyV2TCP("203.0.113.5:54321", "10.0.0.1:443")
		if len(raw) != 28 {
			t.Fatalf("expected 28 bytes for IPv4 PROXY v2, got %d", len(raw))
		}
		parsed, err := ReadProxyV2Header(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("ReadProxyV2Header failed: %v", err)
		}
		if parsed.IsLocal || parsed.Family != 0x1 || parsed.Protocol != 0x1 {
			t.Fatalf("unexpected header fields: %+v", parsed)
		}
		if parsed.Src != netip.MustParseAddrPort("203.0.113.5:54321") {
			t.Fatalf("src mismatch: %v", parsed.Src)
		}
		if parsed.Dst != netip.MustParseAddrPort("10.0.0.1:443") {
			t.Fatalf("dst mismatch: %v", parsed.Dst)
		}
	})

	t.Run("IPv6", func(t *testing.T) {
		raw := EncodeProxyV2TCP("[2001:db8::10]:40001", "[fd00:200::1]:8443")
		if len(raw) != 52 {
			t.Fatalf("expected 52 bytes for IPv6 PROXY v2, got %d", len(raw))
		}
		parsed, err := ReadProxyV2Header(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("ReadProxyV2Header failed: %v", err)
		}
		if parsed.IsLocal || parsed.Family != 0x2 || parsed.Protocol != 0x1 {
			t.Fatalf("unexpected IPv6 header fields: %+v", parsed)
		}
		if parsed.Src != netip.MustParseAddrPort("[2001:db8::10]:40001") {
			t.Fatalf("src mismatch: %v", parsed.Src)
		}
		if parsed.Dst != netip.MustParseAddrPort("[fd00:200::1]:8443") {
			t.Fatalf("dst mismatch: %v", parsed.Dst)
		}
	})

	t.Run("IPv4MappedUnmapsToCompactIPv4", func(t *testing.T) {
		raw := EncodeProxyV2TCP("[::ffff:198.51.100.22]:33333", "[::ffff:127.0.0.1]:8080")
		if len(raw) != 28 {
			t.Fatalf("expected unmapped IPv4-in-IPv6 to emit 28 bytes, got %d", len(raw))
		}
		parsed, err := ReadProxyV2Header(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("ReadProxyV2Header failed: %v", err)
		}
		if parsed.Src != netip.MustParseAddrPort("198.51.100.22:33333") {
			t.Fatalf("expected unmapped src, got %v", parsed.Src)
		}
		if parsed.Dst != netip.MustParseAddrPort("127.0.0.1:8080") {
			t.Fatalf("expected unmapped dst, got %v", parsed.Dst)
		}
	})

	t.Run("MixedIPv6ClientAndIPv4Backend", func(t *testing.T) {
		raw := EncodeProxyV2TCP("[fd00::99]:51515", "127.0.0.1:10443")
		if len(raw) != 52 {
			t.Fatalf("expected mixed v6+v4 to upgrade cleanly to 52-byte AF_INET6 header, got %d", len(raw))
		}
		parsed, err := ReadProxyV2Header(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("ReadProxyV2Header failed: %v", err)
		}
		if parsed.Src != netip.MustParseAddrPort("[fd00::99]:51515") {
			t.Fatalf("mixed src mismatch: %v", parsed.Src)
		}
		if parsed.Dst != netip.MustParseAddrPort("127.0.0.1:10443") {
			t.Fatalf("mixed dst mismatch (after Unmap): %v", parsed.Dst)
		}
	})

	t.Run("LocalFallbackWhenNonIP", func(t *testing.T) {
		raw := EncodeProxyV2TCP("pipe", "")
		if len(raw) != 16 {
			t.Fatalf("expected 16-byte LOCAL header for non-IP endpoint, got %d", len(raw))
		}
		parsed, err := ReadProxyV2Header(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("ReadProxyV2Header failed: %v", err)
		}
		if !parsed.IsLocal || parsed.Family != 0x0 {
			t.Fatalf("expected LOCAL/AF_UNSPEC, got %+v", parsed)
		}
	})
}
