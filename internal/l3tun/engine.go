package l3tun

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/session"
	"sync"
	"sync/atomic"
	"time"
)

type Engine struct {
	cfg     Config
	client  bool
	addr    string
	tls     *tls.Config
	traffic *session.Traffic
	dev     io.ReadWriteCloser
	wg      sync.WaitGroup
	cancel  context.CancelFunc
	online  atomic.Bool
	failed  atomic.Bool
	tx, rx  atomic.Int64
	logf    func(string, ...any)
}

func New(c Config, addr string, client bool, id *identity.Identity, store *peer.Store, peerID string, meter *session.Traffic, logf func(string, ...any)) (*Engine, error) {
	paired, ok := store.GetPeer(peerID)
	if !ok || paired.Status == "revoked" || paired.Fingerprint == "" {
		return nil, errors.New("L3 requires a paired peer")
	}
	pins := store.TLSView(peerID)
	var cfg *tls.Config
	var err error
	if client {
		cfg, err = session.ClientTLSConfigWithALPN(id, pins, paired.Fingerprint, []string{alpn})
	} else {
		cfg, err = session.ServerTLSConfigWithALPN(id, pins, []string{alpn})
	}
	if err != nil {
		return nil, err
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Engine{cfg: c, client: client, addr: addr, tls: cfg, traffic: meter, logf: logf}, nil
}
func (e *Engine) Start(parent context.Context) error {
	dev, err := openDevice(e.cfg)
	if err != nil {
		return err
	}
	return e.start(parent, dev)
}
func (e *Engine) start(parent context.Context, dev io.ReadWriteCloser) error {
	var ln net.Listener
	if !e.client {
		var err error
		ln, err = net.Listen("tcp", e.addr)
		if err != nil {
			dev.Close()
			return err
		}
	}
	e.dev = dev
	ctx, cancel := context.WithCancel(parent)
	e.cancel = cancel
	packets := make(chan []byte, 16)
	e.wg.Add(3)
	go func() {
		defer e.wg.Done()
		<-ctx.Done()
		if ln != nil {
			ln.Close()
		}
		dev.Close()
	}()
	go func() {
		defer e.wg.Done()
		defer cancel()
		buf := make([]byte, e.cfg.MTU+1)
		for {
			n, err := dev.Read(buf)
			if err != nil {
				if ctx.Err() == nil {
					e.failed.Store(true)
					e.logf("TUN read failed: %v", err)
				}
				return
			}
			if !e.online.Load() || n > e.cfg.MTU || !validIP(buf[:n], e.cfg.Local, e.cfg.Peer) {
				continue
			}
			pkt := append([]byte(nil), buf[:n]...)
			select {
			case packets <- pkt:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		defer e.wg.Done()
		defer cancel()
		dialer := net.Dialer{Timeout: 5 * time.Second}
		for ctx.Err() == nil {
			var raw net.Conn
			var err error
			if e.client {
				raw, err = dialer.DialContext(ctx, "tcp", e.addr)
			} else {
				raw, err = ln.Accept()
			}
			if err == nil {
				for len(packets) > 0 {
					<-packets
				}
				err = e.exchange(ctx, raw, packets)
			}
			if ctx.Err() != nil {
				return
			}
			e.logf("L3 session ended: %v", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}()
	return nil
}
func (e *Engine) Failed() bool { return e.failed.Load() }
func (e *Engine) Close() {
	if e.cancel != nil {
		e.cancel()
		e.wg.Wait()
	}
}
func (e *Engine) Stats() (bool, int64, int64) { return e.online.Load(), e.tx.Load(), e.rx.Load() }
func (e *Engine) exchange(parent context.Context, raw net.Conn, out <-chan []byte) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	defer raw.Close()
	defer context.AfterFunc(ctx, func() { raw.Close() })()
	var conn *tls.Conn
	if e.client {
		conn = tls.Client(raw, e.tls)
	} else {
		conn = tls.Server(raw, e.tls)
	}
	conn.SetDeadline(time.Now().Add(8 * time.Second))
	if err := conn.HandshakeContext(ctx); err != nil {
		return err
	}
	state := conn.ConnectionState()
	if state.NegotiatedProtocol != alpn {
		return errors.New("wrong L3 ALPN")
	}
	tx, rx, err := keys(state, e.cfg, e.client)
	if err != nil {
		return err
	}
	// Confirm the inner address pair and MTU before declaring the path up.
	hello := make([]byte, 20)
	send := func() error {
		p, err := tx.seal(hello)
		if err != nil {
			return err
		}
		_, err = conn.Write(p)
		return err
	}
	receive := func() error {
		p, err := rx.read(conn, 20)
		if err != nil {
			return err
		}
		if string(p) != string(hello) {
			return errFrame
		}
		return nil
	}
	if !e.client {
		send, receive = receive, send
	}
	if err = send(); err != nil {
		return err
	}
	if err = receive(); err != nil {
		return err
	}
	conn.SetDeadline(time.Time{})
	e.online.Store(true)
	defer e.online.Store(false)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case p := <-out:
				if !e.traffic.ChargePacket(len(p)) {
					return
				}
				b, err := tx.seal(p)
				if err != nil {
					return
				}
				conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if _, err = conn.Write(b); err != nil {
					return
				}
				e.tx.Add(int64(len(p)))
			}
		}
	}()
	defer func() { cancel(); <-done }()
	for {
		p, err := rx.read(conn, e.cfg.MTU)
		if err != nil {
			return err
		}
		if !validIP(p, e.cfg.Peer, e.cfg.Local) {
			return errFrame
		}
		if !e.traffic.ChargePacket(len(p)) {
			return errors.New("traffic limit reached")
		}
		n, err := e.dev.Write(p)
		if err != nil {
			return err
		}
		if n != len(p) {
			return io.ErrShortWrite
		}
		e.rx.Add(int64(n))
	}
}
