package forwarder

import (
	"errors"
	"io"
	"net"
	"sync"

	"raah-daro/internal/perf"
)

var (
	relayPool16K = sync.Pool{
		New: func() any {
			buf := make([]byte, 16*1024)
			return &buf
		},
	}
	relayPool32K = sync.Pool{
		New: func() any {
			buf := make([]byte, 32*1024)
			return &buf
		},
	}
	relayPool64K = sync.Pool{
		New: func() any {
			buf := make([]byte, 64*1024)
			return &buf
		},
	}
)

func acquireRelayBuffer(size int) (*[]byte, func(*[]byte)) {
	switch {
	case size <= 16*1024:
		return relayPool16K.Get().(*[]byte), func(b *[]byte) { relayPool16K.Put(b) }
	case size >= 64*1024:
		return relayPool64K.Get().(*[]byte), func(b *[]byte) { relayPool64K.Put(b) }
	default:
		return relayPool32K.Get().(*[]byte), func(b *[]byte) { relayPool32K.Put(b) }
	}
}

type writeCloser interface {
	CloseWrite() error
}

func closeWriteSide(c net.Conn) {
	if wc, ok := c.(writeCloser); ok {
		_ = wc.CloseWrite()
		return
	}
	// If the underlying connection does not support CloseWrite, fall back to full Close
	_ = c.Close()
}

// Relay bidirectionally copies data between two connections with proper TCP half-close propagation.
// It uses a pooled buffer to minimize GC allocations and guarantees both connections are closed on return.
func Relay(a net.Conn, b net.Conn) (aToB int64, bToA int64) {
	return RelayWithProfile(a, b, perf.ProfileBalanced)
}

// RelayWithProfile bidirectionally copies data between two connections using pooled buffers sized
// for the requested perf.Profile.
func RelayWithProfile(a net.Conn, b net.Conn, profile perf.Profile) (aToB int64, bToA int64) {
	return relayWithLimiter(a, b, profile, nil, nil, nil, nil)
}

func relayWithLimiter(
	a net.Conn,
	b net.Conn,
	profile perf.Profile,
	limiter *mappingLimiter,
	sentCounter *int64,
	recvCounter *int64,
	trace *streamTrace,
) (aToB int64, bToA int64) {
	defer a.Close()
	defer b.Close()

	bufSize := perf.ParamsFor(profile).RelayBufferSize
	var wg sync.WaitGroup
	wg.Add(2)

	// Direction 1: a -> b
	go func() {
		defer wg.Done()
		bufPtr, release := acquireRelayBuffer(bufSize)
		defer release(bufPtr)

		var dst io.Writer = b
		if limiter != nil || sentCounter != nil {
			dst = &meteredWriter{w: b, counter: sentCounter, limiter: limiter}
		}
		n, err := io.CopyBuffer(dst, a, *bufPtr)
		trace.finished("upload", err)
		aToB = n
		if err == nil || errors.Is(err, io.EOF) {
			closeWriteSide(b)
		} else {
			// Abnormal error (or quota exceeded): terminate both sockets to unblock the reverse copy
			_ = a.Close()
			_ = b.Close()
		}
	}()

	// Direction 2: b -> a
	go func() {
		defer wg.Done()
		bufPtr, release := acquireRelayBuffer(bufSize)
		defer release(bufPtr)

		var dst io.Writer = a
		if limiter != nil || recvCounter != nil {
			dst = &meteredWriter{w: a, counter: recvCounter, limiter: limiter}
		}
		n, err := io.CopyBuffer(dst, b, *bufPtr)
		trace.finished("download", err)
		bToA = n
		if err == nil || errors.Is(err, io.EOF) {
			closeWriteSide(a)
		} else {
			_ = a.Close()
			_ = b.Close()
		}
	}()

	wg.Wait()
	return aToB, bToA
}
