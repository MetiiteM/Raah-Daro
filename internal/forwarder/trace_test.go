package forwarder

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"net"
	"strings"
	"testing"
	"time"
)

type blockingTraceConn struct {
	net.Conn
	release chan struct{}
}

func (c *blockingTraceConn) Close() error {
	<-c.release
	return c.Conn.Close()
}

func (c *blockingTraceConn) ResumePath() (string, string, bool) {
	return "private-peer", "tcp-tls:private-peer:private-session", true
}
func (c *blockingTraceConn) TraceStreamID() uint32 { return 41 }

func TestDetachDoesNotWaitForOldStreamFIN(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	c := &blockingTraceConn{a, make(chan struct{})}
	defer close(c.release)
	reconnected := make(chan struct{})
	logical := newResumeConn(func(*resumeLink, time.Time) { close(reconnected) })
	defer logical.stop()
	logical.attach(c)
	_ = b.Close()
	select {
	case <-reconnected:
	case <-time.After(2 * time.Second):
		t.Fatal("reconnect stalled on closing the previous stream")
	}
}

func TestStreamTraceRedactionAndFirstError(t *testing.T) {
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(prev)
	trace := &streamTrace{flow: 14, port: 39999}
	trace.bind(&blockingTraceConn{}, "attach", "resume")
	trace.finished("download", errors.New("private error text"))
	trace.finished("upload", net.ErrClosed)
	trace.end()
	for _, want := range []string{
		"event=attach flow=14 client_port=39999",
		fmt.Sprintf("path=%s stream=41", pathTag("tcp-tls:private-peer:private-session")),
		"event=close", "reason=download_error",
	} {
		if !strings.Contains(buf.String(), want) {
			t.Fatalf("missing %q in %q", want, buf.String())
		}
	}
	if strings.Contains(buf.String(), "private") {
		t.Fatal("private data in flow trace")
	}
}
