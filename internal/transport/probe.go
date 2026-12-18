package transport

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"golang.org/x/crypto/chacha20poly1305"
	"net"
)

// WGProbePacketConn uses the carrier packet codec under the ephemeral linktest QUIC session.
func WGProbePacketConn(pc net.PacketConn) net.PacketConn {
	key := sha256.Sum256([]byte("raah-daro/linktest/wg-udp/v2"))
	aead, _ := chacha20poly1305.NewX(key[:])
	return newWGUDPPacketConn(pc, aead, binary.LittleEndian.Uint32(key[:4]))
}

// DNSProbeListener uses ephemeral linktest TLS instead of the daemon peer store.
func DNSProbeListener(pc net.PacketConn, cfg *tls.Config) net.Listener {
	return newDNSTTListener(pc, defaultDNSTTDomain, cfg)
}

func DialDNSProbe(ctx context.Context, addr string, cfg *tls.Config) (net.Conn, error) {
	c, err := (&net.Dialer{}).DialContext(ctx, "udp", addr)
	if err != nil {
		return nil, err
	}
	raw := newDNSTTClientConn(c.(*net.UDPConn), defaultDNSTTDomain)
	tc := tls.Client(raw, cfg)
	if err := tc.HandshakeContext(ctx); err != nil {
		raw.Close()
		return nil, err
	}
	return tc, nil
}
