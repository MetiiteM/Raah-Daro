package rollout

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestProbeHTTP(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Method != "GET" {
			t.Errorf("unexpected method %s", r.Method)
		}
		switch r.URL.Path {
		case "/ready":
			w.WriteHeader(http.StatusOK)
		case "/redirect":
			http.Redirect(w, r, "/ready", http.StatusFound)
		case "/large":
			w.Header().Set("X-Large", strings.Repeat("X", 32<<10))
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()
	addr := srv.Listener.Addr().String()
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	for _, check := range []string{"/ready", "/redirect", "/not-ready", "/large", "http://invalid", "//invalid", "/ready\r\n", "/ready#fragment", "ready", ""} {
		err := Probe(t.Context(), addr, check)
		if (err == nil) != (check == "/ready") {
			t.Errorf("check %q: %v", check, err)
		}
	}
	if hits.Load() != 4 {
		t.Errorf("unexpected HTTP requests: %d", hits.Load())
	}
}

func TestProbeEchoRoundTrip(t *testing.T) {
	for _, mode := range []string{"ok", "wrong", "short", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- Probe(ctx, ln.Addr().String(), "echo") }()
			_ = ln.(*net.TCPListener).SetDeadline(time.Now().Add(3 * time.Second))
			conn, err := ln.Accept()
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
			buf := make([]byte, 32)
			if _, err := io.ReadFull(conn, buf); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "cancel":
				cancel()
			case "short":
				_, _ = conn.Write(buf[:8])
				conn.Close()
			default:
				if mode == "wrong" {
					buf[0] ^= 1
				}
				_, _ = conn.Write(buf)
			}
			select {
			case err := <-done:
				if (err == nil) != (mode == "ok") || (mode == "cancel" && !errors.Is(err, context.Canceled)) {
					t.Fatalf("unexpected probe result: %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("probe stalled")
			}
		})
	}
}
