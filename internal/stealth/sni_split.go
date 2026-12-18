package stealth

import "encoding/binary"

// FindSNISplitOffset inspects a TLS ClientHello record in pure userspace and returns
// a byte offset in the middle of the SNI extension hostname (extension 0x0000) so
// TCP segmentation splits the hostname cleanly across two ordinary TCP segments
// without requiring raw sockets or spoof-capable datacenters.
// Returns 0 if p is not a parseable TLS ClientHello with an SNI extension.
func FindSNISplitOffset(p []byte) int {
	// TLS record header (5 bytes): ContentType=0x16 (Handshake), Version, Length
	if len(p) < 5+4+2+32+1 || p[0] != 0x16 {
		return 0
	}
	// Handshake header: HandshakeType=0x01 (ClientHello)
	if p[5] != 0x01 {
		return 0
	}
	pos := 5 + 4 + 2 + 32 // skip record hdr + hs hdr + client version + random

	// Session ID
	if pos >= len(p) {
		return 0
	}
	sidLen := int(p[pos])
	pos += 1 + sidLen

	// Cipher Suites
	if pos+2 > len(p) {
		return 0
	}
	csLen := int(binary.BigEndian.Uint16(p[pos : pos+2]))
	pos += 2 + csLen

	// Compression Methods
	if pos >= len(p) {
		return 0
	}
	compLen := int(p[pos])
	pos += 1 + compLen

	// Extensions length
	if pos+2 > len(p) {
		return 0
	}
	extTotal := int(binary.BigEndian.Uint16(p[pos : pos+2]))
	pos += 2
	end := pos + extTotal
	if end > len(p) {
		end = len(p)
	}

	for pos+4 <= end {
		extType := binary.BigEndian.Uint16(p[pos : pos+2])
		extLen := int(binary.BigEndian.Uint16(p[pos+2 : pos+4]))
		pos += 4
		if pos+extLen > end {
			return 0
		}
		if extType == 0x0000 && extLen >= 5 {
			// ServerNameList(2) + NameType(1) + NameLen(2) + NameBytes...
			nameLen := int(binary.BigEndian.Uint16(p[pos+3 : pos+5]))
			nameStart := pos + 5
			if nameLen >= 2 && nameStart+nameLen <= pos+extLen {
				return nameStart + nameLen/2
			}
		}
		pos += extLen
	}
	return 0
}
