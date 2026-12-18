package transport

import (
	"context"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/chacha20poly1305"

	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/perf"
	"raah-daro/internal/stealth"
)

const (
	defaultWGUDPKey      = "raah-daro-wg-udp-v1"
	wgTypeTransportData  = byte(0x04)
	wgTransportHeaderLen = 32 // 16 byte prefix followed by a random nonce extension
	wgMaxDatagramBytes   = 8192
)

// WGUDPOptions configures the Pure-Go WireGuard-style UDP AEAD carrier.
type WGUDPOptions struct {
	Key         string
	FECGroup    int
	BrutalMbps  uint64
	PerfProfile perf.Profile
}

// WGUDPCarrier runs Raah-Daro's pinned Ed25519 mTLS 1.3 QUIC streams over Pure-Go
// WireGuard-style Type-4 ChaCha20-Poly1305 UDP datagrams without requiring a kernel WireGuard module.
type WGUDPCarrier struct {
	quic     *QUICCarrier
	aead     cipher.AEAD
	recvIdx  uint32
	fecGroup int
}

var _ Carrier = (*WGUDPCarrier)(nil)

// NewWGUDPCarrierWithOptions constructs a Pure-Go wg-udp carrier bound to identity and peerStore.
func NewWGUDPCarrierWithOptions(
	id *identity.Identity,
	peerStore *peer.Store,
	dialTimeout, handshakeTimeout time.Duration,
	stealthCfg stealth.Config,
	opts WGUDPOptions,
) (*WGUDPCarrier, error) {
	qc, err := NewQUICCarrierWithOptions(id, peerStore, dialTimeout, handshakeTimeout, stealthCfg, QUICOptions{
		PerfProfile:             opts.PerfProfile,
		InitialPacketSize:       safeObfsQUICPacketBytes,
		DisablePathMTUDiscovery: true,
		BrutalMbps:              opts.BrutalMbps,
	})
	if err != nil {
		return nil, err
	}

	rawKey := strings.TrimSpace(opts.Key)
	if rawKey == "" {
		rawKey = derivePairObfsKey(id, peerStore, "wg-udp-v1", defaultWGUDPKey)
	}
	keyHash := sha256.Sum256([]byte("raah-daro|wg-udp-aead|" + rawKey))
	aead, err := chacha20poly1305.NewX(keyHash[:])
	if err != nil {
		return nil, fmt.Errorf("failed to initialize wg-udp AEAD: %w", err)
	}
	idxHash := sha256.Sum256([]byte("raah-daro|wg-udp-idx|" + rawKey))
	recvIdx := binary.LittleEndian.Uint32(idxHash[:4])

	fec := opts.FECGroup
	if fec < 0 {
		fec = 0
	}
	if fec == 1 {
		fec = fecMinGroupN
	}
	if fec > fecMaxGroupN {
		fec = fecMaxGroupN
	}

	return &WGUDPCarrier{
		quic:     qc,
		aead:     aead,
		recvIdx:  recvIdx,
		fecGroup: fec,
	}, nil
}

// Name returns "wg-udp".
func (c *WGUDPCarrier) Name() string {
	return CarrierWGUDP
}

// Listen binds a UDP socket wrapped with WireGuard-style Type-4 ChaCha20-Poly1305 framing and serves QUIC mTLS 1.3.
func (c *WGUDPCarrier) Listen(addr string) (net.Listener, error) {
	pc, err := net.ListenPacket("udp", strings.TrimSpace(addr))
	if err != nil {
		return nil, fmt.Errorf("failed to bind wg-udp %s: %w", addr, err)
	}
	var wirePC net.PacketConn = newWGUDPPacketConn(pc, c.aead, c.recvIdx)
	if c.fecGroup >= fecMinGroupN {
		wirePC = NewFECPacketConn(wirePC, c.fecGroup)
	}
	ln, err := c.quic.ListenPacketConn(wirePC)
	if err != nil {
		_ = wirePC.Close()
		return nil, err
	}
	return ln, nil
}

// Dial connects to addr (host:port) over WireGuard-style AEAD UDP and returns a multiplexed QUIC mTLS 1.3 conn.
func (c *WGUDPCarrier) Dial(ctx context.Context, addr string) (net.Conn, error) {
	remoteAddr, err := net.ResolveUDPAddr("udp", strings.TrimSpace(addr))
	if err != nil {
		return nil, fmt.Errorf("invalid wg-udp target %q: %w", addr, err)
	}
	network := "udp4"
	if remoteAddr.IP != nil && remoteAddr.IP.To4() == nil {
		network = "udp6"
	}
	pc, err := net.ListenPacket(network, "")
	if err != nil {
		return nil, fmt.Errorf("failed to open ephemeral wg-udp socket: %w", err)
	}
	var wirePC net.PacketConn = newWGUDPPacketConn(pc, c.aead, c.recvIdx)
	if c.fecGroup >= fecMinGroupN {
		wirePC = NewFECPacketConn(wirePC, c.fecGroup)
	}
	conn, err := c.quic.DialPacketConn(ctx, wirePC, remoteAddr)
	if err != nil {
		_ = wirePC.Close()
		return nil, err
	}
	return conn, nil
}

type wgUDPPacketConn struct {
	inner   net.PacketConn
	aead    cipher.AEAD
	recvIdx uint32
	counter atomic.Uint64
	rxPool  sync.Pool
	txPool  sync.Pool
}

func newWGUDPPacketConn(inner net.PacketConn, aead cipher.AEAD, recvIdx uint32) *wgUDPPacketConn {
	return &wgUDPPacketConn{
		inner:   inner,
		aead:    aead,
		recvIdx: recvIdx,
		rxPool: sync.Pool{
			New: func() any {
				b := make([]byte, wgMaxDatagramBytes)
				return &b
			},
		},
		txPool: sync.Pool{
			New: func() any {
				b := make([]byte, wgMaxDatagramBytes)
				return &b
			},
		},
	}
}

func (w *wgUDPPacketConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	needed := wgTransportHeaderLen + len(p) + w.aead.Overhead()
	if needed > wgMaxDatagramBytes {
		return 0, errors.New("wg-udp datagram exceeds max buffer")
	}
	txPtr := w.txPool.Get().(*[]byte)
	defer w.txPool.Put(txPtr)
	buf := *txPtr

	cnt := w.counter.Add(1)
	buf[0] = wgTypeTransportData
	buf[1] = 0
	buf[2] = 0
	buf[3] = 0
	binary.LittleEndian.PutUint32(buf[4:8], w.recvIdx)
	binary.LittleEndian.PutUint64(buf[8:16], cnt)

	// Counters restart on reconnect and are shared across directions. Never use them alone.
	if _, err := rand.Read(buf[16:32]); err != nil {
		return 0, err
	}
	nonce := buf[8:32]

	sealed := w.aead.Seal(buf[:wgTransportHeaderLen], nonce[:], p, buf[:wgTransportHeaderLen])
	if _, err := w.inner.WriteTo(sealed, addr); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (w *wgUDPPacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	rxPtr := w.rxPool.Get().(*[]byte)
	defer w.rxPool.Put(rxPtr)
	scratch := *rxPtr

	minLen := wgTransportHeaderLen + w.aead.Overhead()
	for {
		n, addr, err := w.inner.ReadFrom(scratch)
		if err != nil {
			return 0, addr, err
		}
		if n < minLen || scratch[0] != wgTypeTransportData {
			continue
		}
		if binary.LittleEndian.Uint32(scratch[4:8]) != w.recvIdx {
			continue
		}
		nonce := scratch[8:32]
		if n-minLen > len(p) {
			continue
		}

		plain, openErr := w.aead.Open(p[:0], nonce[:], scratch[wgTransportHeaderLen:n], scratch[:wgTransportHeaderLen])
		if openErr != nil {
			continue
		}
		return len(plain), addr, nil
	}
}

func (w *wgUDPPacketConn) Close() error                       { return w.inner.Close() }
func (w *wgUDPPacketConn) LocalAddr() net.Addr                { return w.inner.LocalAddr() }
func (w *wgUDPPacketConn) SetDeadline(t time.Time) error      { return w.inner.SetDeadline(t) }
func (w *wgUDPPacketConn) SetReadDeadline(t time.Time) error  { return w.inner.SetReadDeadline(t) }
func (w *wgUDPPacketConn) SetWriteDeadline(t time.Time) error { return w.inner.SetWriteDeadline(t) }
