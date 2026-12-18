package forwarder

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
)

const (
	ForwardHeaderVersion = 1
	MaxHeaderSize        = 4096

	ProtoTCP = "tcp"
	ProtoUDP = "udp"

	// MaxUDPDatagramSize caps a single tunnelled UDP payload (IPv4 max UDP payload 65507 bytes).
	MaxUDPDatagramSize = 65507

	StatusOK  byte = 0x00
	StatusErr byte = 0x01
)

// NormalizeProtocol validates and canonicalizes a mapping transport protocol ("tcp" or "udp").
func NormalizeProtocol(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", ProtoTCP:
		return ProtoTCP, nil
	case ProtoUDP:
		return ProtoUDP, nil
	default:
		return "", fmt.Errorf("unsupported forwarding protocol %q (expected tcp or udp)", raw)
	}
}

// StreamHeader describes the forwarding destination when opening a multiplexed stream.
type StreamHeader struct {
	Version       uint8  `json:"version"`
	Protocol      string `json:"protocol"` // "tcp" or "udp"
	TargetAddr    string `json:"target_addr"`
	ClientAddr    string `json:"client_addr"`
	DstAddr       string `json:"dst_addr,omitempty"`
	ProxyProtocol string `json:"proxy_protocol,omitempty"` // "" or "v2"
	ResumeID      string `json:"resume_id,omitempty"`
	ResumeAction  string `json:"resume_action,omitempty"`
}

// WriteHeader serializes StreamHeader with a 2-byte big-endian length prefix.
func WriteHeader(w io.Writer, hdr StreamHeader) error {
	payload, err := json.Marshal(hdr)
	if err != nil {
		return fmt.Errorf("failed to marshal stream header: %w", err)
	}
	if len(payload) > MaxHeaderSize {
		return errors.New("stream header exceeds max allowed size")
	}

	var lenBuf [2]byte
	binary.BigEndian.PutUint16(lenBuf[:], uint16(len(payload)))

	if _, err := w.Write(lenBuf[:]); err != nil {
		return fmt.Errorf("failed to write header length: %w", err)
	}
	if _, err := w.Write(payload); err != nil {
		return fmt.Errorf("failed to write header payload: %w", err)
	}
	return nil
}

// ReadHeader reads a length-prefixed StreamHeader from the stream.
func ReadHeader(r io.Reader) (*StreamHeader, error) {
	var lenBuf [2]byte
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		return nil, fmt.Errorf("failed to read header length: %w", err)
	}

	headerLen := binary.BigEndian.Uint16(lenBuf[:])
	if headerLen == 0 || int(headerLen) > MaxHeaderSize {
		return nil, fmt.Errorf("invalid stream header length: %d", headerLen)
	}

	payload := make([]byte, headerLen)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, fmt.Errorf("failed to read header payload: %w", err)
	}

	var hdr StreamHeader
	if err := json.Unmarshal(payload, &hdr); err != nil {
		return nil, fmt.Errorf("failed to parse stream header: %w", err)
	}
	if hdr.Version != ForwardHeaderVersion {
		return nil, fmt.Errorf("unsupported forward header version: %d", hdr.Version)
	}

	return &hdr, nil
}

// WriteAck sends a connection status byte back to the stream initiator.
func WriteAck(w io.Writer, errMsg string) error {
	if errMsg == "" {
		_, err := w.Write([]byte{StatusOK})
		return err
	}

	msgBytes := []byte(errMsg)
	if len(msgBytes) > 1024 {
		msgBytes = msgBytes[:1024]
	}

	buf := make([]byte, 3+len(msgBytes))
	buf[0] = StatusErr
	binary.BigEndian.PutUint16(buf[1:3], uint16(len(msgBytes)))
	copy(buf[3:], msgBytes)

	_, err := w.Write(buf)
	return err
}

// ReadAck reads the status acknowledgment from the egress node.
func ReadAck(r io.Reader) error {
	var status [1]byte
	if _, err := io.ReadFull(r, status[:]); err != nil {
		return fmt.Errorf("failed to read stream ack status: %w", err)
	}

	if status[0] == StatusOK {
		return nil
	}

	var lenBuf [2]byte
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		return fmt.Errorf("target connection failed (error reading details: %w)", err)
	}

	msgLen := binary.BigEndian.Uint16(lenBuf[:])
	if msgLen > 2048 {
		return errors.New("target connection failed (malformed error response)")
	}

	msgBuf := make([]byte, msgLen)
	if _, err := io.ReadFull(r, msgBuf); err != nil {
		return fmt.Errorf("target connection failed: %w", err)
	}

	return fmt.Errorf("remote target error: %s", string(msgBuf))
}

var datagramFramePool = sync.Pool{
	New: func() any {
		buf := make([]byte, 2+MaxUDPDatagramSize)
		return &buf
	},
}

// WriteDatagram writes a single UDP packet payload with a 2-byte big-endian length prefix.
func WriteDatagram(w io.Writer, pkt []byte) error {
	if len(pkt) > MaxUDPDatagramSize {
		return fmt.Errorf("udp datagram size %d exceeds max %d", len(pkt), MaxUDPDatagramSize)
	}
	bufPtr := datagramFramePool.Get().(*[]byte)
	defer datagramFramePool.Put(bufPtr)

	frame := *bufPtr
	binary.BigEndian.PutUint16(frame[:2], uint16(len(pkt)))
	copy(frame[2:], pkt)
	_, err := w.Write(frame[:2+len(pkt)])
	return err
}

// ReadDatagram reads one length-prefixed UDP datagram into buf (must be at least MaxUDPDatagramSize bytes).
func ReadDatagram(r io.Reader, buf []byte) (int, error) {
	var lenBuf [2]byte
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		return 0, err
	}
	n := int(binary.BigEndian.Uint16(lenBuf[:]))
	if n > MaxUDPDatagramSize {
		return 0, fmt.Errorf("udp datagram length %d exceeds max %d", n, MaxUDPDatagramSize)
	}
	if n > len(buf) {
		return 0, fmt.Errorf("udp datagram length %d exceeds read buffer %d", n, len(buf))
	}
	if n == 0 {
		return 0, nil
	}
	if _, err := io.ReadFull(r, buf[:n]); err != nil {
		return 0, err
	}
	return n, nil
}
