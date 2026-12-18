package stealth

import (
	"encoding/binary"
	"testing"
)

func buildMinimalClientHelloWithSNI(host string) []byte {
	hostBytes := []byte(host)
	// SNI extension body: ServerNameListLen(2) + NameType(1) + NameLen(2) + host
	sniListLen := 1 + 2 + len(hostBytes)
	ext := make([]byte, 4+2+sniListLen)
	binary.BigEndian.PutUint16(ext[0:2], 0x0000) // SNI extension type
	binary.BigEndian.PutUint16(ext[2:4], uint16(2+sniListLen))
	binary.BigEndian.PutUint16(ext[4:6], uint16(sniListLen))
	ext[6] = 0x00 // host_name
	binary.BigEndian.PutUint16(ext[7:9], uint16(len(hostBytes)))
	copy(ext[9:], hostBytes)

	// Handshake payload: version(2) + random(32) + sidLen(1) + csLen(2)+cs(2) + compLen(1)+comp(1) + extLen(2) + ext
	body := make([]byte, 0, 64+len(ext))
	body = append(body, 0x03, 0x03) // TLS 1.2 legacy version
	body = append(body, make([]byte, 32)...)
	body = append(body, 0x00)       // session id len = 0
	body = append(body, 0x00, 0x02) // cipher suites len = 2
	body = append(body, 0x13, 0x01) // TLS_AES_128_GCM_SHA256
	body = append(body, 0x01, 0x00) // compression methods
	extLenBuf := make([]byte, 2)
	binary.BigEndian.PutUint16(extLenBuf, uint16(len(ext)))
	body = append(body, extLenBuf...)
	body = append(body, ext...)

	// Handshake header (4 bytes): type=0x01 + 3-byte len
	hs := make([]byte, 4+len(body))
	hs[0] = 0x01
	hs[1] = byte(len(body) >> 16)
	hs[2] = byte(len(body) >> 8)
	hs[3] = byte(len(body))
	copy(hs[4:], body)

	// TLS record header (5 bytes)
	rec := make([]byte, 5+len(hs))
	rec[0] = 0x16
	rec[1] = 0x03
	rec[2] = 0x01
	binary.BigEndian.PutUint16(rec[3:5], uint16(len(hs)))
	copy(rec[5:], hs)
	return rec
}

func TestFindSNISplitOffset(t *testing.T) {
	host := "cdn.example.com"
	ch := buildMinimalClientHelloWithSNI(host)
	off := FindSNISplitOffset(ch)
	if off <= 0 || off >= len(ch) {
		t.Fatalf("expected valid SNI split offset, got %d (len=%d)", off, len(ch))
	}
	// Verify offset lands strictly inside the hostname bytes.
	if string(ch[off-len(host)/2:off-len(host)/2+len(host)]) != host {
		t.Fatalf("split offset %d did not land at midpoint of hostname %q", off, host)
	}
	if got := FindSNISplitOffset([]byte("not-a-tls-record")); got != 0 {
		t.Fatalf("expected 0 for non-TLS input, got %d", got)
	}
}
