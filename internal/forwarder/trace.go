package forwarder

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"sync"
	"sync/atomic"
)

// Scope counters to a worker process. Never log addresses, peer keys, resume
// identifiers, payloads or raw transport errors.
var traceCounter atomic.Uint64
var streamTracing = os.Getenv("RD_TRACE_STREAMS") == "1"

type streamTrace struct {
	mu     sync.Mutex
	flow   uint64
	port   int
	path   string
	stream uint32
	reason string
}

func beginTrace(conn net.Conn) *streamTrace {
	if !streamTracing {
		return nil
	}
	t := &streamTrace{flow: traceCounter.Add(1), path: "-", reason: "open_failed"}
	if tcp, ok := conn.RemoteAddr().(*net.TCPAddr); ok {
		t.port = tcp.Port
	}
	t.emit("open", "accepted")
	return t
}

func pathTag(id string) string {
	digest := sha256.Sum256([]byte(id))
	return fmt.Sprintf("%x", digest[:8])
}

// TracePathDown joins worker traces to a specific disconnected session.
func TracePathDown(path string) {
	if streamTracing {
		log.Printf("RD_PATH event=down path=%s", pathTag(path))
	}
}

func (t *streamTrace) emit(event, reason string) {
	log.Printf("RD_STREAM event=%s flow=%d client_port=%d path=%s stream=%d reason=%s", event, t.flow, t.port, t.path, t.stream, reason)
}

func (t *streamTrace) bind(conn net.Conn, event, reason string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.path = "-"
	t.stream = 0
	if route, ok := conn.(ResumePath); ok {
		_, path, _ := route.ResumePath()
		if path != "" {
			t.path = pathTag(path)
		}
	}
	if stream, ok := conn.(interface{ TraceStreamID() uint32 }); ok {
		t.stream = stream.TraceStreamID()
	}
	t.emit(event, reason)
}

func (t *streamTrace) end() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.emit("close", t.reason)
}

// Record which direction ended first, before closing sockets unblocks the
// opposite copy loop and obscures the initiating error.
func (t *streamTrace) finished(direction string, err error) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.reason != "" {
		return
	}
	code := "error"
	switch {
	case err == nil || errors.Is(err, io.EOF):
		code = "eof"
	case errors.Is(err, errResumeClosed):
		code = "resume_closed"
	case errors.Is(err, os.ErrDeadlineExceeded):
		code = "timeout"
	case errors.Is(err, net.ErrClosed) || errors.Is(err, io.ErrClosedPipe):
		code = "closed"
	}
	t.reason = direction + "_" + code
}
