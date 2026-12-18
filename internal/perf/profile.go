package perf

import (
	"fmt"
	"net"
	"strings"
	"time"
)

// Profile identifies a tuned data-plane buffer, framing, and socket profile.
type Profile string

const (
	// ProfileBalanced is the default balanced profile suitable for most links.
	ProfileBalanced Profile = "balanced"
	// ProfileLowLatency minimizes bufferbloat and head-of-line delay for SSH/gaming/VoIP.
	ProfileLowLatency Profile = "low-latency"
	// ProfileHighThroughput widens mux windows, frames, and copy buffers for bulk/streaming bandwidth.
	ProfileHighThroughput Profile = "high-throughput"

	// DefaultPoolSize is 1 (single warm session per endpoint unless overridden by --pool-size).
	DefaultPoolSize = 1
	// MaxPoolSize bounds outbound pooled sessions per target endpoint to prevent socket exhaustion.
	MaxPoolSize = 16
)

// Params holds concrete tuning constants derived from a Profile.
type Params struct {
	Profile             Profile
	MuxMaxFrameSize     int
	MuxMaxReceiveBuffer int
	MuxMaxStreamBuffer  int
	RelayBufferSize     int
	WSSChunkSize        int
	TCPRecvBuffer       int
	TCPSendBuffer       int
}

// NormalizeProfile parses a user-supplied profile string, defaulting empty strings to balanced.
func NormalizeProfile(raw string) (Profile, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "", string(ProfileBalanced):
		return ProfileBalanced, nil
	case string(ProfileLowLatency):
		return ProfileLowLatency, nil
	case string(ProfileHighThroughput):
		return ProfileHighThroughput, nil
	default:
		return "", fmt.Errorf("invalid performance profile %q (expected balanced, low-latency, or high-throughput)", raw)
	}
}

// ClampPoolSize normalizes an outbound connection pool size into [1, MaxPoolSize].
func ClampPoolSize(n int) int {
	if n <= 0 {
		return DefaultPoolSize
	}
	if n > MaxPoolSize {
		return MaxPoolSize
	}
	return n
}

// ParamsFor returns tuned mux, relay, WebSocket chunk, and TCP socket buffer sizes for profile.
func ParamsFor(p Profile) Params {
	norm, err := NormalizeProfile(string(p))
	if err != nil {
		norm = ProfileBalanced
	}
	switch norm {
	case ProfileLowLatency:
		return Params{
			Profile:             ProfileLowLatency,
			MuxMaxFrameSize:     16 * 1024,
			MuxMaxReceiveBuffer: 4 * 1024 * 1024,
			MuxMaxStreamBuffer:  131072, // 128 KiB per-stream window
			RelayBufferSize:     16 * 1024,
			WSSChunkSize:        16 * 1024,
		}
	case ProfileHighThroughput:
		return Params{
			Profile:             ProfileHighThroughput,
			MuxMaxFrameSize:     65535,
			MuxMaxReceiveBuffer: 16 * 1024 * 1024,
			MuxMaxStreamBuffer:  1048576, // 1 MiB per-stream window
			RelayBufferSize:     64 * 1024,
			WSSChunkSize:        64 * 1024,
			TCPRecvBuffer:       512 * 1024,
			TCPSendBuffer:       512 * 1024,
		}
	default:
		return Params{
			Profile:             ProfileBalanced,
			MuxMaxFrameSize:     32768,
			MuxMaxReceiveBuffer: 8 * 1024 * 1024,
			MuxMaxStreamBuffer:  262144, // 256 KiB per-stream window (existing default)
			RelayBufferSize:     32 * 1024,
			WSSChunkSize:        32 * 1024,
		}
	}
}

type netConnUnwrapper interface {
	NetConn() net.Conn
}

// UnwrapTCPConn traverses nested NetConn() wrappers (e.g. wsConn -> ClientHelloFragmenter -> tls.Conn -> TCPConn)
// and returns the underlying *net.TCPConn when present.
func UnwrapTCPConn(conn net.Conn) *net.TCPConn {
	cur := conn
	for i := 0; i < 8 && cur != nil; i++ {
		if tc, ok := cur.(*net.TCPConn); ok {
			return tc
		}
		unw, ok := cur.(netConnUnwrapper)
		if !ok {
			return nil
		}
		next := unw.NetConn()
		if next == nil || next == cur {
			return nil
		}
		cur = next
	}
	return nil
}

// TuneTCPConn applies TCP_NODELAY, OS keepalive (15s), and profile-based socket buffer hints
// to any TCP connection or wrapped TLS/WSS/stealth connection. Non-TCP connections return false safely.
func TuneTCPConn(conn net.Conn, profile Profile) bool {
	tc := UnwrapTCPConn(conn)
	if tc == nil {
		return false
	}
	_ = tc.SetNoDelay(true)
	_ = tc.SetKeepAlive(true)
	_ = tc.SetKeepAlivePeriod(15 * time.Second)

	p := ParamsFor(profile)
	if p.TCPRecvBuffer > 0 {
		_ = tc.SetReadBuffer(p.TCPRecvBuffer)
	}
	if p.TCPSendBuffer > 0 {
		_ = tc.SetWriteBuffer(p.TCPSendBuffer)
	}
	return true
}
