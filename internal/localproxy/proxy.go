// Package localproxy provides an in-process, loopback-only CONNECT proxy.
package localproxy

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Config struct{ Action, Kind, Bind, User, Pass string }
type Status struct {
	Enabled    bool
	Kind, Bind string
	Auth       bool
}

func (s Status) String() string {
	if !s.Enabled {
		return "Proxy disabled"
	}
	auth := " (no authentication)"
	if s.Auth {
		auth = " (authenticated)"
	}
	return s.Kind + " " + s.Bind + auth
}

type Manager struct {
	mu    sync.Mutex
	stop  func()
	state Status
}

func (m *Manager) Do(c Config) (Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch c.Action {
	case "status":
		return m.state, nil
	case "disable":
		if m.stop != nil {
			m.stop()
			m.stop = nil
		}
		m.state = Status{}
		return m.state, nil
	case "enable":
	default:
		return m.state, errors.New("expected enable, disable or status")
	}
	if m.stop != nil {
		return m.state, errors.New("disable existing proxy first")
	}
	if c.Kind != "http" && c.Kind != "socks5" || (c.User == "") != (c.Pass == "") || len(c.User) > 255 || len(c.Pass) > 255 || strings.Contains(c.User, ":") {
		return m.state, errors.New("invalid protocol or credentials")
	}
	host, _, err := net.SplitHostPort(c.Bind)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		return m.state, errors.New("bind to a loopback IP only")
	}
	ln, err := net.Listen("tcp", c.Bind)
	if err != nil {
		return m.state, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		slots := make(chan struct{}, 128)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			select {
			case slots <- struct{}{}:
			default:
				conn.Close()
				continue
			}
			wg.Add(1)
			go func() { defer wg.Done(); defer func() { <-slots }(); serve(ctx, conn, c) }()
		}
	}()
	m.stop = func() { cancel(); ln.Close(); wg.Wait() }
	m.state = Status{true, c.Kind, ln.Addr().String(), c.User != ""}
	return m.state, nil
}
func serve(ctx context.Context, c net.Conn, cfg Config) {
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	limited := &io.LimitedReader{R: c, N: 16384}
	br := bufio.NewReader(limited)
	var addr string
	if cfg.Kind == "http" {
		req, e := http.ReadRequest(br)
		if e != nil {
			return
		}
		if req.Method != "CONNECT" {
			io.WriteString(c, "HTTP/1.1 405 Method Not Allowed\r\n\r\n")
			return
		}
		if cfg.User != "" {
			want := "Basic " + base64.StdEncoding.EncodeToString([]byte(cfg.User+":"+cfg.Pass))
			if subtle.ConstantTimeCompare([]byte(req.Header.Get("Proxy-Authorization")), []byte(want)) != 1 {
				io.WriteString(c, "HTTP/1.1 407 Proxy Authentication Required\r\nProxy-Authenticate: Basic realm=\"rd\"\r\n\r\n")
				return
			}
		}
		addr = req.Host
	} else {
		addr = socks(br, c, cfg)
		if addr == "" {
			return
		}
	}
	_, port, e := net.SplitHostPort(addr)
	n, err := strconv.ParseUint(port, 10, 16)
	if e != nil || err != nil || n == 0 {
		return
	}
	d := net.Dialer{Timeout: 8 * time.Second}
	dst, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		if cfg.Kind == "http" {
			io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
		} else {
			reply(c, 5, nil)
		}
		return
	}
	defer dst.Close()
	defer context.AfterFunc(ctx, func() { dst.Close() })()
	if cfg.Kind == "http" {
		io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
	} else {
		reply(c, 0, dst.LocalAddr().(*net.TCPAddr))
	}
	limited.N = 1<<63 - 1
	c.SetDeadline(time.Time{})
	done := make(chan struct{})
	go func() { defer close(done); io.Copy(dst, br); dst.(*net.TCPConn).CloseWrite() }()
	io.Copy(c, dst)
	c.Close()
	<-done
}
func reply(w io.Writer, code byte, a *net.TCPAddr) {
	ip := net.IPv4zero
	port := 0
	if a != nil {
		ip = a.IP
		port = a.Port
	}
	b := []byte{5, code, 0, 1}
	if v := ip.To4(); v != nil {
		b = append(b, v...)
	} else {
		b[3] = 4
		b = append(b, ip.To16()...)
	}
	w.Write(binary.BigEndian.AppendUint16(b, uint16(port)))
}
func socks(r *bufio.Reader, w io.Writer, c Config) string {
	take := func(n int) []byte {
		b := make([]byte, n)
		if _, e := io.ReadFull(r, b); e != nil {
			return nil
		}
		return b
	}
	field := func() string { n, _ := r.ReadByte(); return string(take(int(n))) }
	v, e := r.ReadByte()
	if e != nil || v != 5 {
		return ""
	}
	method := byte(0)
	if c.User != "" {
		method = 2
	}
	if !strings.ContainsRune(field(), rune(method)) {
		w.Write([]byte{5, 255})
		return ""
	}
	w.Write([]byte{5, method})
	if method == 2 {
		v, _ = r.ReadByte()
		u, p := field(), field()
		if v != 1 || subtle.ConstantTimeCompare([]byte(u), []byte(c.User))&subtle.ConstantTimeCompare([]byte(p), []byte(c.Pass)) != 1 {
			w.Write([]byte{1, 1})
			return ""
		}
		w.Write([]byte{1, 0})
	}
	h := take(4)
	if h == nil || h[0] != 5 || h[2] != 0 {
		return ""
	}
	if h[1] != 1 {
		reply(w, 7, nil)
		return ""
	}
	var host string
	switch h[3] {
	case 1, 4:
		n := 4
		if h[3] == 4 {
			n = 16
		}
		ip := take(n)
		if ip == nil {
			return ""
		}
		host = net.IP(ip).String()
	case 3:
		host = field()
	default:
		reply(w, 8, nil)
		return ""
	}
	port := take(2)
	if host == "" || port == nil {
		return ""
	}
	return net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(port))))
}
