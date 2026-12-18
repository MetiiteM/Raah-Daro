package stealth

import (
	"crypto/rand"
	"encoding/binary"
	"net"
	"sync"
	"time"
)

// ClientHelloFragmenter wraps a net.Conn and splits ONLY the initial outbound TLS write
// (the TLS ClientHello) into randomized TCP segments with optional micro-delays,
// thwarting stateless DPI signatures without adding latency to subsequent tunnel traffic.
type ClientHelloFragmenter struct {
	net.Conn
	minChunk int
	maxChunk int
	minDelay time.Duration
	maxDelay time.Duration

	mu        sync.Mutex
	hsWritten bool
}

// WrapClientHelloFragmenter wraps conn if maxChunk >= 16; otherwise returns conn unchanged.
func WrapClientHelloFragmenter(conn net.Conn, minChunk, maxChunk int, minDelay, maxDelay time.Duration) net.Conn {
	if conn == nil || maxChunk <= 0 {
		return conn
	}
	if minChunk <= 0 {
		minChunk = maxChunk
	}
	if minChunk < 16 {
		minChunk = 16
	}
	if maxChunk < minChunk {
		maxChunk = minChunk
	}
	return &ClientHelloFragmenter{
		Conn:     conn,
		minChunk: minChunk,
		maxChunk: maxChunk,
		minDelay: minDelay,
		maxDelay: maxDelay,
	}
}

// NetConn exposes the wrapped connection so health telemetry (TCP_INFO) unwraps cleanly.
func (f *ClientHelloFragmenter) NetConn() net.Conn {
	return f.Conn
}

// Write fragments ONLY the first TLS ClientHello write; all later writes go through zero-overhead.
func (f *ClientHelloFragmenter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return f.Conn.Write(p)
	}

	f.mu.Lock()
	alreadyDone := f.hsWritten
	if !alreadyDone {
		f.hsWritten = true
	}
	f.mu.Unlock()

	if alreadyDone {
		return f.Conn.Write(p)
	}

	// Ensure Nagle coalescing does not merge initial ClientHello segments back together.
	if tcpConn, ok := f.Conn.(*net.TCPConn); ok {
		_ = tcpConn.SetNoDelay(true)
	}

	sniSplit := FindSNISplitOffset(p)
	written := 0
	for written < len(p) {
		chunkSize := cryptoRandIntRange(f.minChunk, f.maxChunk)
		if sniSplit > written && written+chunkSize > sniSplit {
			chunkSize = sniSplit - written
		}
		rem := len(p) - written
		if chunkSize > rem {
			chunkSize = rem
		}
		n, err := f.Conn.Write(p[written : written+chunkSize])
		written += n
		if err != nil {
			return written, err
		}
		if written < len(p) && f.maxDelay > 0 {
			d := cryptoRandDurationRange(f.minDelay, f.maxDelay)
			if d > 0 {
				time.Sleep(d)
			}
		}
	}
	return written, nil
}

func cryptoRandIntRange(minVal, maxVal int) int {
	if maxVal <= minVal {
		return minVal
	}
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return minVal
	}
	span := uint64(maxVal - minVal + 1)
	return minVal + int(binary.LittleEndian.Uint64(buf[:])%span)
}

func cryptoRandDurationRange(minD, maxD time.Duration) time.Duration {
	if maxD <= minD {
		return minD
	}
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return minD
	}
	span := uint64(maxD - minD + 1)
	return minD + time.Duration(binary.LittleEndian.Uint64(buf[:])%span)
}
