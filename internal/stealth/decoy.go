package stealth

import (
	"bufio"
	"bytes"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"
)

// DecoyServer serves believable standard HTTP responses (built-in HTML site, local static dir,
// or reverse-proxied local HTTP upstream) whenever active probers or unauthorized clients inspect a decoy WSS port.
type DecoyServer struct {
	serverHeader string
	title        string
	handler      http.Handler
}

// NewDecoyServer creates an active-probe decoy HTTP responder from stealth Config.
func NewDecoyServer(cfg Config) (*DecoyServer, error) {
	norm, err := cfg.Normalized()
	if err != nil {
		return nil, err
	}

	var inner http.Handler
	switch {
	case norm.DecoyUpstream != "":
		targetURL, err := url.Parse(norm.DecoyUpstream)
		if err != nil {
			return nil, fmt.Errorf("invalid decoy upstream URL: %w", err)
		}
		proxy := httputil.NewSingleHostReverseProxy(targetURL)
		proxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, _ error) {
			serveBuiltInLanding(w, norm.DecoyTitle, norm.DecoyServerHeader)
		}
		inner = proxy
	case norm.DecoyDir != "":
		fsHandler := http.FileServer(http.Dir(norm.DecoyDir))
		inner = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Server", norm.DecoyServerHeader)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			fsHandler.ServeHTTP(w, r)
		})
	default:
		inner = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/robots.txt":
				w.Header().Set("Server", norm.DecoyServerHeader)
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				w.Header().Set("Cache-Control", "public, max-age=300")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, "User-agent: *\nDisallow:\n")
			default:
				serveBuiltInLanding(w, norm.DecoyTitle, norm.DecoyServerHeader)
			}
		})
	}

	return &DecoyServer{
		serverHeader: norm.DecoyServerHeader,
		title:        norm.DecoyTitle,
		handler:      inner,
	}, nil
}

// ServeConn serves a single HTTP/1.1 request over conn (including optional already-buffered bytes)
// and closes the connection cleanly so active probes never trigger suspicious TLS/WS alerts.
func (d *DecoyServer) ServeConn(conn net.Conn, prebuffered []byte) {
	if conn == nil {
		return
	}
	defer conn.Close()

	wrapped := net.Conn(&prefixConn{
		Conn: conn,
		r:    io.MultiReader(bytes.NewReader(prebuffered), conn),
	})

	srv := &http.Server{
		Handler:           d.handler,
		ReadHeaderTimeout: 4 * time.Second,
		WriteTimeout:      6 * time.Second,
		IdleTimeout:       2 * time.Second,
	}
	srv.SetKeepAlivesEnabled(false)

	ln := newSingleConnListener(wrapped)
	_ = srv.Serve(ln)
}

func serveBuiltInLanding(w http.ResponseWriter, title, serverHdr string) {
	safeTitle := html.EscapeString(title)
	w.Header().Set("Server", serverHdr)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w, `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>%s</title>
<style>body{font-family:system-ui,-apple-system,sans-serif;max-width:640px;margin:10%% auto;padding:0 20px;color:#222;line-height:1.6}h1{font-size:1.5rem;margin-bottom:.5rem}p{color:#555}</style>
</head>
<body>
<h1>%s</h1>
<p>Service online. Edge cache node operational.</p>
</body>
</html>
`, safeTitle, safeTitle)
}

// DrainBuffered copies any already-buffered bytes from a bufio.Reader without blocking.
func DrainBuffered(br *bufio.Reader) []byte {
	if br == nil {
		return nil
	}
	n := br.Buffered()
	if n <= 0 {
		return nil
	}
	out := make([]byte, n)
	_, _ = io.ReadFull(br, out)
	return out
}

type prefixConn struct {
	net.Conn
	r io.Reader
}

func (p *prefixConn) Read(b []byte) (int, error) {
	return p.r.Read(b)
}

type singleConnListener struct {
	mu     sync.Mutex
	conn   net.Conn
	doneCh chan struct{}
}

func newSingleConnListener(c net.Conn) *singleConnListener {
	return &singleConnListener{
		conn:   c,
		doneCh: make(chan struct{}),
	}
}

func (l *singleConnListener) Accept() (net.Conn, error) {
	l.mu.Lock()
	c := l.conn
	l.conn = nil
	l.mu.Unlock()
	if c != nil {
		return c, nil
	}
	<-l.doneCh
	return nil, io.EOF
}

func (l *singleConnListener) Close() error {
	l.mu.Lock()
	select {
	case <-l.doneCh:
	default:
		close(l.doneCh)
	}
	l.mu.Unlock()
	return nil
}

func (l *singleConnListener) Addr() net.Addr {
	l.mu.Lock()
	c := l.conn
	l.mu.Unlock()
	if c != nil {
		return c.LocalAddr()
	}
	return dummyAddr{}
}

type dummyAddr struct{}

func (dummyAddr) Network() string { return "tcp" }
func (dummyAddr) String() string  { return "0.0.0.0:0" }

// IsWebSocketPathMatch checks whether reqPath matches expectedPath cleanly (ignoring trailing query).
func IsWebSocketPathMatch(reqPath, expectedPath string) bool {
	return strings.TrimSpace(reqPath) == strings.TrimSpace(expectedPath)
}

// SpliceRawUpstream transparently relays an unauthorized raw TCP/TLS probe (including any
// already-read prefix bytes) to a real upstream host:port (REALITY-style fallback).
func SpliceRawUpstream(conn net.Conn, prebuffered []byte, upstreamAddr string, dialTimeout time.Duration) {
	if conn == nil || strings.TrimSpace(upstreamAddr) == "" {
		if conn != nil {
			_ = conn.Close()
		}
		return
	}
	defer conn.Close()
	if dialTimeout <= 0 {
		dialTimeout = 5 * time.Second
	}
	up, err := net.DialTimeout("tcp", strings.TrimSpace(upstreamAddr), dialTimeout)
	if err != nil {
		return
	}
	defer up.Close()

	if len(prebuffered) > 0 {
		if _, err := up.Write(prebuffered); err != nil {
			return
		}
	}

	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(up, conn)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(conn, up)
		done <- struct{}{}
	}()
	<-done
}
