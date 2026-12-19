package l3tun

import (
	"crypto/cipher"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"golang.org/x/crypto/chacha20poly1305"
	"io"
	"net/netip"
)

const alpn = "rd-l3/1"

var errFrame = errors.New("invalid L3 record")

type sequence struct {
	aead cipher.AEAD
	next uint64
}

// Each TLS exporter creates independent keys for this session and direction.
// TCP supplies ordering. A replay or a gap invalidates the record and ends the stream.
func keys(cs tls.ConnectionState, c Config, client bool) (tx, rx sequence, err error) {
	first, second := c.Local, c.Peer
	if !client {
		first, second = second, first
	}
	binding := append(first.AsSlice(), second.AsSlice()...)
	binding = binary.BigEndian.AppendUint16(binding, uint16(c.MTU))
	raw, err := cs.ExportKeyingMaterial("EXPORTER-Raah-Daro-L3-v1", binding, 64)
	if err != nil {
		return tx, rx, err
	}
	defer clear(raw)
	tx.aead, err = chacha20poly1305.New(raw[:32])
	if err != nil {
		return tx, rx, err
	}
	rx.aead, err = chacha20poly1305.New(raw[32:])
	if !client {
		tx, rx = rx, tx
	}
	return
}
func (s *sequence) nonce() ([]byte, error) {
	if s.next == ^uint64(0) {
		return nil, errors.New("L3 record counter exhausted")
	}
	var n [chacha20poly1305.NonceSize]byte
	binary.BigEndian.PutUint64(n[4:], s.next)
	s.next++
	return n[:], nil
}
func (s *sequence) seal(p []byte) ([]byte, error) {
	if len(p) < 20 || len(p) > 9000 {
		return nil, errFrame
	}
	n, e := s.nonce()
	if e != nil {
		return nil, e
	}
	header := binary.BigEndian.AppendUint16(nil, uint16(len(p)))
	return s.aead.Seal(header, n, p, header), nil
}
func (s *sequence) read(r io.Reader, mtu int) ([]byte, error) {
	var header [2]byte
	if _, e := io.ReadFull(r, header[:]); e != nil {
		return nil, e
	}
	size := int(binary.BigEndian.Uint16(header[:]))
	if size < 20 || size > mtu {
		return nil, errFrame
	}
	b := make([]byte, size+s.aead.Overhead())
	if _, e := io.ReadFull(r, b); e != nil {
		return nil, e
	}
	n, e := s.nonce()
	if e != nil {
		return nil, e
	}
	return s.aead.Open(b[:0], n, b, header[:])
}
func validIP(p []byte, src, dst netip.Addr) bool {
	if len(p) < 20 || p[0]>>4 != 4 || int(binary.BigEndian.Uint16(p[2:4])) != len(p) {
		return false
	}
	header := int(p[0]&15) * 4
	return header >= 20 && header <= len(p) && netip.AddrFrom4([4]byte(p[12:16])) == src && netip.AddrFrom4([4]byte(p[16:20])) == dst
}
