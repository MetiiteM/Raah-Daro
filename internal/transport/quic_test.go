package transport

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"raah-daro/internal/identity"
	"raah-daro/internal/perf"
	"raah-daro/internal/session"
	"raah-daro/internal/stealth"
)

func TestQUICCarrierSessionMuxAndHalfClose(t *testing.T) {
	idA, idB, psA, psB := setupPairedNodes(t)
	srvCarrier, err := NewQUICCarrierWithOptions(idA, psA, 4*time.Second, 4*time.Second, stealth.Config{}, QUICOptions{
		PerfProfile: perf.ProfileLowLatency,
	})
	if err != nil {
		t.Fatalf("NewQUICCarrier A: %v", err)
	}
	cliCarrier, err := NewQUICCarrierWithOptions(idB, psB, 4*time.Second, 4*time.Second, stealth.Config{}, QUICOptions{
		PerfProfile: perf.ProfileHighThroughput,
	})
	if err != nil {
		t.Fatalf("NewQUICCarrier B: %v", err)
	}

	ln, err := srvCarrier.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatalf("QUIC Listen: %v", err)
	}
	defer ln.Close()

	srvSessCh := make(chan *session.Session, 1)
	srvErrCh := make(chan error, 1)
	go func() {
		rawConn, err := ln.Accept()
		if err != nil {
			srvErrCh <- err
			return
		}
		mx, ok := rawConn.(session.StreamMux)
		if !ok {
			_ = rawConn.Close()
			srvErrCh <- io.ErrUnexpectedEOF
			return
		}
		cfg := session.DefaultConfig()
		cfg.Carrier = CarrierQUIC
		s, err := session.NewServerSessionWithMux(idA, rawConn, mx, cfg)
		if err != nil {
			_ = rawConn.Close()
			srvErrCh <- err
			return
		}
		srvSessCh <- s
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cConn, err := cliCarrier.Dial(ctx, ln.Addr().String())
	if err != nil {
		t.Fatalf("QUIC Dial: %v", err)
	}
	mx, ok := cConn.(session.StreamMux)
	if !ok {
		t.Fatalf("expected QUIC Dial conn to implement session.StreamMux")
	}

	cliCfg := session.DefaultConfig()
	cliCfg.Carrier = CarrierQUIC
	cliSess, err := session.NewClientSessionWithMux(idB, cConn, mx, cliCfg)
	if err != nil {
		t.Fatalf("NewClientSessionWithMux(quic): %v", err)
	}
	defer cliSess.Close()

	var srvSess *session.Session
	select {
	case srvSess = <-srvSessCh:
	case serr := <-srvErrCh:
		t.Fatalf("server quic session error: %v", serr)
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for server quic session")
	}
	defer srvSess.Close()

	if cliSess.PathInfo().Carrier != CarrierQUIC || srvSess.PathInfo().Carrier != CarrierQUIC {
		t.Fatalf("expected quic carrier on both sides, got cli=%s srv=%s",
			cliSess.PathInfo().Carrier, srvSess.PathInfo().Carrier)
	}
	if !strings.HasPrefix(cliSess.PathInfo().PathID, "quic:") || !strings.HasPrefix(srvSess.PathInfo().PathID, "quic:") {
		t.Fatalf("expected quic: prefix in PathID, got cli=%s srv=%s",
			cliSess.PathInfo().PathID, srvSess.PathInfo().PathID)
	}

	payload := bytes.Repeat([]byte("RAAH-DARO-QUIC-NATIVE-MUX-"), 4200) // ~109 KiB
	const streams = 4
	var wg sync.WaitGroup
	wg.Add(streams)
	go func() {
		for i := 0; i < streams; i++ {
			st, aerr := srvSess.AcceptDataStream()
			if aerr != nil {
				return
			}
			go func(s net.Conn) {
				defer s.Close()
				req, _ := io.ReadAll(s)
				_, _ = s.Write(req)
				if cw, ok := s.(interface{ CloseWrite() error }); ok {
					_ = cw.CloseWrite()
				}
			}(st)
		}
	}()

	for i := 0; i < streams; i++ {
		go func(idx int) {
			defer wg.Done()
			st, oerr := cliSess.OpenDataStream()
			if oerr != nil {
				t.Errorf("stream %d OpenDataStream: %v", idx, oerr)
				return
			}
			defer st.Close()
			if _, werr := st.Write(payload); werr != nil {
				t.Errorf("stream %d Write: %v", idx, werr)
				return
			}
			if cw, ok := st.(interface{ CloseWrite() error }); ok {
				_ = cw.CloseWrite()
			}
			got, rerr := io.ReadAll(st)
			if rerr != nil {
				t.Errorf("stream %d ReadAll: %v", idx, rerr)
				return
			}
			if !bytes.Equal(got, payload) {
				t.Errorf("stream %d payload mismatch: got %d want %d", idx, len(got), len(payload))
			}
		}(i)
	}
	wg.Wait()
}

func TestQUICCarrierSecurityRejections(t *testing.T) {
	idA, _, psA, psB := setupPairedNodes(t)
	idRogue, err := identity.GenerateIdentity("secondary")
	if err != nil {
		t.Fatalf("GenerateIdentity rogue: %v", err)
	}

	srvCarrier, _ := NewQUICCarrier(idA, psA, 2*time.Second, 2*time.Second)
	rogueCarrier, _ := NewQUICCarrier(idRogue, psB, 2*time.Second, 2*time.Second)

	ln, err := srvCarrier.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatalf("QUIC Listen: %v", err)
	}
	defer ln.Close()

	go func() {
		for {
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			_ = c.Close()
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if c, derr := rogueCarrier.Dial(ctx, ln.Addr().String()); derr == nil {
		// Peer rejects on handshake completion or when trying to open/read a stream via mTLS alert.
		mx := c.(session.StreamMux)
		st, oerr := mx.OpenStream()
		if oerr == nil {
			_, _ = st.Write([]byte("probe"))
			buf := make([]byte, 8)
			_, rerr := st.Read(buf)
			_ = st.Close()
			if rerr == nil {
				_ = c.Close()
				t.Fatal("expected rogue identity to be rejected over mTLS QUIC")
			}
		}
		_ = c.Close()
	}
}

func TestQUICMuxConnAcceptStreamDeadline(t *testing.T) {
	idA, idB, psA, psB := setupPairedNodes(t)
	srvCarrier, _ := NewQUICCarrier(idA, psA, 3*time.Second, 3*time.Second)
	cliCarrier, _ := NewQUICCarrier(idB, psB, 3*time.Second, 3*time.Second)

	ln, err := srvCarrier.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()

	accErrCh := make(chan error, 1)
	go func() {
		conn, aerr := ln.Accept()
		if aerr != nil {
			accErrCh <- aerr
			return
		}
		defer conn.Close()
		mx := conn.(session.StreamMux)
		_ = mx.SetDeadline(time.Now().Add(80 * time.Millisecond))
		_, err := mx.AcceptStream()
		accErrCh <- err
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cliConn, err := cliCarrier.Dial(ctx, ln.Addr().String())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cliConn.Close()

	select {
	case err := <-accErrCh:
		if err == nil {
			t.Fatal("expected AcceptStream to time out when SetDeadline elapsed")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SetDeadline-bounded AcceptStream")
	}
}

func TestQUICCarrierStealthCovertALPNAndIPv6(t *testing.T) {
	idA, idB, psA, psB := setupPairedNodes(t)
	stCfg := stealth.Config{
		Profile: stealth.ProfileCovert,
		SNI:     "quic.test.example",
	}
	srvCarrier, err := NewQUICCarrierWithStealth(idA, psA, 3*time.Second, 3*time.Second, stCfg)
	if err != nil {
		t.Fatalf("NewQUICCarrierWithStealth server: %v", err)
	}
	cliCarrier, err := NewQUICCarrierWithStealth(idB, psB, 3*time.Second, 3*time.Second, stCfg)
	if err != nil {
		t.Fatalf("NewQUICCarrierWithStealth client: %v", err)
	}

	if got := cliCarrier.clientALPNs(); len(got) != 1 || got[0] != "h3" {
		t.Fatalf("expected covert QUIC client ALPN ['h3'], got %v", got)
	}

	bindAddr := "127.0.0.1:0"
	if probe, perr := net.ListenPacket("udp6", "[::1]:0"); perr == nil {
		_ = probe.Close()
		bindAddr = "[::1]:0"
	}

	ln, err := srvCarrier.Listen(bindAddr)
	if err != nil {
		t.Fatalf("Listen(%s): %v", bindAddr, err)
	}
	defer ln.Close()

	srvSessCh := make(chan *session.Session, 1)
	go func() {
		rawConn, aerr := ln.Accept()
		if aerr != nil {
			return
		}
		mx := rawConn.(session.StreamMux)
		cfg := session.DefaultConfig()
		cfg.Carrier = CarrierQUIC
		if s, serr := session.NewServerSessionWithMux(idA, rawConn, mx, cfg); serr == nil {
			srvSessCh <- s
		} else {
			_ = rawConn.Close()
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cConn, err := cliCarrier.Dial(ctx, ln.Addr().String())
	if err != nil {
		t.Fatalf("stealth QUIC Dial: %v", err)
	}
	qmc := cConn.(*quicMuxConn)
	state := qmc.conn.ConnectionState().TLS
	if state.Version != tls.VersionTLS13 || state.NegotiatedProtocol != "h3" {
		t.Fatalf("expected TLS 1.3 + negotiated h3 ALPN, got ver=0x%x alpn=%q", state.Version, state.NegotiatedProtocol)
	}

	cliCfg := session.DefaultConfig()
	cliCfg.Carrier = CarrierQUIC
	cliSess, err := session.NewClientSessionWithMux(idB, cConn, cConn.(session.StreamMux), cliCfg)
	if err != nil {
		t.Fatalf("NewClientSessionWithMux: %v", err)
	}
	defer cliSess.Close()

	srvSess := <-srvSessCh
	defer srvSess.Close()

	go func() {
		st, aerr := srvSess.AcceptDataStream()
		if aerr != nil {
			return
		}
		defer st.Close()
		_, _ = io.Copy(st, st)
	}()

	st, err := cliSess.OpenDataStream()
	if err != nil {
		t.Fatalf("OpenDataStream: %v", err)
	}
	defer st.Close()
	_, _ = st.Write([]byte("stealth-quic"))
	buf := make([]byte, 12)
	if _, err := io.ReadFull(st, buf); err != nil || string(buf) != "stealth-quic" {
		t.Fatalf("stealth quic echo mismatch: %q err=%v", string(buf), err)
	}
}

func TestQUICCarrierBrutalModeRoundTrip(t *testing.T) {
	idA, idB, psA, psB := setupPairedNodes(t)
	srvCarrier, err := NewQUICCarrierWithOptions(idA, psA, 4*time.Second, 4*time.Second, stealth.Config{}, QUICOptions{
		BrutalMbps: 50,
	})
	if err != nil {
		t.Fatalf("NewQUICCarrier brutal A: %v", err)
	}
	cliCarrier, err := NewQUICCarrierWithOptions(idB, psB, 4*time.Second, 4*time.Second, stealth.Config{}, QUICOptions{
		BrutalMbps: 50,
	})
	if err != nil {
		t.Fatalf("NewQUICCarrier brutal B: %v", err)
	}

	ln, err := srvCarrier.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatalf("brutal QUIC Listen: %v", err)
	}
	defer ln.Close()

	srvSessCh := make(chan *session.Session, 1)
	go func() {
		rawConn, aerr := ln.Accept()
		if aerr != nil {
			return
		}
		mx := rawConn.(session.StreamMux)
		cfg := session.DefaultConfig()
		cfg.Carrier = CarrierQUIC
		if s, serr := session.NewServerSessionWithMux(idA, rawConn, mx, cfg); serr == nil {
			srvSessCh <- s
		} else {
			_ = rawConn.Close()
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cConn, err := cliCarrier.Dial(ctx, ln.Addr().String())
	if err != nil {
		t.Fatalf("brutal QUIC Dial: %v", err)
	}
	cliCfg := session.DefaultConfig()
	cliCfg.Carrier = CarrierQUIC
	cliSess, err := session.NewClientSessionWithMux(idB, cConn, cConn.(session.StreamMux), cliCfg)
	if err != nil {
		t.Fatalf("NewClientSessionWithMux: %v", err)
	}
	defer cliSess.Close()

	srvSess := <-srvSessCh
	defer srvSess.Close()

	go func() {
		st, aerr := srvSess.AcceptDataStream()
		if aerr != nil {
			return
		}
		defer st.Close()
		_, _ = io.Copy(st, st)
	}()

	st, err := cliSess.OpenDataStream()
	if err != nil {
		t.Fatalf("OpenDataStream: %v", err)
	}
	defer st.Close()
	payload := []byte("brutal-pacing-50mbps")
	if _, err := st.Write(payload); err != nil {
		t.Fatalf("Write: %v", err)
	}
	buf := make([]byte, len(payload))
	if _, err := io.ReadFull(st, buf); err != nil || !bytes.Equal(buf, payload) {
		t.Fatalf("brutal echo mismatch: got=%q err=%v", string(buf), err)
	}
}
