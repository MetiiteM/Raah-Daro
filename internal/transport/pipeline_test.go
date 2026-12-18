package transport

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"raah-daro/internal/stealth"
)

func TestPipelineLargeWrite(t *testing.T) {
	sid, cid, sp, cp := setupPairedNodes(t)
	srv, e := NewSplitHTTPCarrierWithStealth(sid, sp, 5*time.Second, stealth.Config{})
	if e != nil {
		t.Fatal(e)
	}
	cli, e := NewSplitHTTPCarrierWithStealth(cid, cp, 5*time.Second, stealth.Config{})
	if e != nil {
		t.Fatal(e)
	}
	ln, e := srv.Listen("127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	data := make([]byte, 23*splitHTTPMaxPostChunkBytes+77)
	for i := range data {
		data[i] = byte(i / splitHTTPMaxPostChunkBytes)
	}
	result := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			result <- err
			return
		}
		defer conn.Close()
		stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
		defer stop()
		b := make([]byte, len(data))
		if _, err = io.ReadFull(conn, b); err == nil {
			sum := sha256.Sum256(b)
			_, err = conn.Write(sum[:])
		}
		result <- err
	}()
	conn, e := cli.Dial(ctx, ln.Addr().String())
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if n, e := conn.Write(data); e != nil || n != len(data) {
		t.Fatal(n, e)
	}
	want := sha256.Sum256(data)
	got := make([]byte, len(want))
	if _, e = io.ReadFull(conn, got); e != nil || !bytes.Equal(got, want[:]) {
		t.Fatal("ordering mismatch", e)
	}
	if e = <-result; e != nil {
		t.Fatal(e)
	}
}

type stalledTransport struct{ started chan struct{} }

func (s stalledTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodDelete {
		return nil, net.ErrClosed
	}
	s.started <- struct{}{}
	<-r.Context().Done()
	return nil, r.Context().Err()
}

func TestPipelineCloseCancelsWorkers(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	block := stalledTransport{make(chan struct{}, 8)}
	conn := &splitHTTPClientConn{downCtx: ctx, downCancel: cancel, downBody: io.NopCloser(bytes.NewReader(nil)), client: &http.Client{Transport: block}, transport: &http.Transport{}, baseURL: "https://localhost/"}
	done := make(chan error, 1)
	go func() { _, err := conn.Write(make([]byte, 8*splitHTTPMaxPostChunkBytes)); done <- err }()
	for i := 0; i < 4; i++ {
		select {
		case <-block.started:
		case <-time.After(4 * time.Second):
			t.Fatal("missing worker")
		}
	}
	_ = conn.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("closed write succeeded")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("stranded worker")
	}
}
