//go:build linux

package asymmetric

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
)

const (
	// Classic BPF opcodes from <linux/filter.h> (ABI-stable across Linux kernels).
	bpfLDX uint16 = 0x01
	bpfLD  uint16 = 0x00
	bpfJMP uint16 = 0x05
	bpfRET uint16 = 0x06

	bpfH   uint16 = 0x08
	bpfB   uint16 = 0x10
	bpfIND uint16 = 0x40
	bpfMSH uint16 = 0xa0
	bpfJEQ uint16 = 0x10
	bpfK   uint16 = 0x00

	txPoolBufSize         = 4096
	silenceFailPktWindow  = 24
	silenceFailMinElapsed = 3 * time.Second
)

// PacketConn implements net.PacketConn over Linux raw IPv4 sockets for peer-bound
// asymmetric L3 QUIC/mTLS tunneling without cgo or libpcap.
type PacketConn struct {
	cfg          NormalizedConfig
	proto        uint8
	obfs         *Obfuscator
	pool         *SourcePool
	localAddr    *net.UDPAddr
	peerAddr     *net.UDPAddr
	peerPort     atomic.Uint32
	peerSockAddr unix.SockaddrInet4

	sendFD   int
	recvFD   int
	wakePipe [2]int

	ipID atomic.Uint32
	seq  atomic.Uint32
	ack  uint32

	// Closed-loop silence feedback: rotates out spoofed source IPs that are silently dropped.
	lastRecvNano atomic.Int64
	txSinceRecv  atomic.Uint32
	lastSrcMu    sync.Mutex
	lastSrcIP    net.IP

	obfsTxPool sync.Pool
	pktTxPool  sync.Pool

	readMu       sync.Mutex
	recvBuf      []byte
	deadlineMu   sync.Mutex
	readDeadline time.Time

	closed    atomic.Bool
	closeOnce sync.Once
	closeErr  error
}

// Compile-time check guaranteeing compatibility with quic.Listen and quic.Dial.
var _ net.PacketConn = (*PacketConn)(nil)

// NewPacketConn opens a peer-bound Linux raw IPv4 PacketConn (requires CAP_NET_RAW).
func NewPacketConn(rawCfg Config) (net.PacketConn, error) {
	cfg, err := rawCfg.Normalized()
	if err != nil {
		return nil, err
	}

	var obfs *Obfuscator
	if cfg.ObfsKey != "" {
		obfs, err = NewObfuscator(cfg.ObfsKey, cfg.PadMax)
		if err != nil {
			return nil, err
		}
	}

	proto := protoUDP
	if cfg.WireProfile == WireProfileFakeTCP {
		proto = protoTCP
	}

	sendFD, err := unix.Socket(unix.AF_INET, unix.SOCK_RAW, unix.IPPROTO_RAW)
	if err != nil {
		return nil, fmt.Errorf("failed to open outbound raw socket (requires CAP_NET_RAW): %w", err)
	}
	if err := unix.SetsockoptInt(sendFD, unix.IPPROTO_IP, unix.IP_HDRINCL, 1); err != nil {
		_ = unix.Close(sendFD)
		return nil, fmt.Errorf("failed to enable IP_HDRINCL: %w", err)
	}
	_ = unix.SetsockoptInt(sendFD, unix.SOL_SOCKET, unix.SO_SNDBUF, cfg.WriteBufferSize)
	if cfg.Interface != "" {
		if err := unix.SetsockoptString(sendFD, unix.SOL_SOCKET, unix.SO_BINDTODEVICE, cfg.Interface); err != nil {
			_ = unix.Close(sendFD)
			return nil, fmt.Errorf("failed to bind outbound raw socket to %q: %w", cfg.Interface, err)
		}
	}

	recvFD, err := unix.Socket(unix.AF_INET, unix.SOCK_RAW, int(proto))
	if err != nil {
		_ = unix.Close(sendFD)
		return nil, fmt.Errorf("failed to open inbound raw socket (requires CAP_NET_RAW): %w", err)
	}
	_ = unix.SetsockoptInt(recvFD, unix.SOL_SOCKET, unix.SO_RCVBUF, cfg.ReadBufferSize)
	if cfg.Interface != "" {
		if err := unix.SetsockoptString(recvFD, unix.SOL_SOCKET, unix.SO_BINDTODEVICE, cfg.Interface); err != nil {
			_ = unix.Close(recvFD)
			_ = unix.Close(sendFD)
			return nil, fmt.Errorf("failed to bind inbound raw socket to %q: %w", cfg.Interface, err)
		}
	}

	if err := attachDstPortBPF(recvFD, cfg.LocalPort); err != nil {
		_ = unix.Close(recvFD)
		_ = unix.Close(sendFD)
		return nil, fmt.Errorf("failed to attach cBPF filter on port %d: %w", cfg.LocalPort, err)
	}
	if err := unix.SetNonblock(recvFD, true); err != nil {
		_ = unix.Close(recvFD)
		_ = unix.Close(sendFD)
		return nil, fmt.Errorf("failed to set inbound raw socket non-blocking: %w", err)
	}

	var wakePipe [2]int
	if err := unix.Pipe(wakePipe[:]); err != nil {
		_ = unix.Close(recvFD)
		_ = unix.Close(sendFD)
		return nil, fmt.Errorf("failed to create wake pipe: %w", err)
	}
	_ = unix.SetNonblock(wakePipe[0], true)
	_ = unix.SetNonblock(wakePipe[1], true)

	var peerSA unix.SockaddrInet4
	copy(peerSA.Addr[:], cfg.PeerIP.To4())

	var seed [12]byte
	_, _ = rand.Read(seed[:])

	canonicalPeerPort := int(cfg.PeerPort)
	if canonicalPeerPort == 0 {
		canonicalPeerPort = int(cfg.LocalPort)
	}

	pc := &PacketConn{
		cfg:          cfg,
		proto:        proto,
		obfs:         obfs,
		pool:         NewSourcePool(cfg.SourceIPs, cfg.LocalIP, cfg.MaxFailures, cfg.Cooldown),
		localAddr:    &net.UDPAddr{IP: cfg.LocalIP, Port: int(cfg.LocalPort)},
		peerAddr:     &net.UDPAddr{IP: cfg.PeerIP, Port: canonicalPeerPort},
		peerSockAddr: peerSA,
		sendFD:       sendFD,
		recvFD:       recvFD,
		wakePipe:     wakePipe,
		ack:          binary.BigEndian.Uint32(seed[8:12]),
		recvBuf:      make([]byte, 65536),
		obfsTxPool: sync.Pool{
			New: func() any {
				b := make([]byte, txPoolBufSize)
				return &b
			},
		},
		pktTxPool: sync.Pool{
			New: func() any {
				b := make([]byte, txPoolBufSize)
				return &b
			},
		},
	}
	pc.peerPort.Store(uint32(cfg.PeerPort))
	pc.ipID.Store(binary.BigEndian.Uint32(seed[0:4]))
	pc.seq.Store(binary.BigEndian.Uint32(seed[4:8]))
	pc.lastRecvNano.Store(time.Now().UnixNano())
	return pc, nil
}

// attachDstPortBPF installs a 5-instruction classic BPF filter matching IPv4 packets
// whose Layer-4 destination port (UDP or TCP offset +2) equals dstPort.
func attachDstPortBPF(fd int, dstPort uint16) error {
	filter := []unix.SockFilter{
		// X = 4 * (byte[0] & 0x0f)  (IPv4 header length in bytes)
		{Code: bpfLDX | bpfB | bpfMSH, K: 0},
		// A = uint16(pkt[X + 2])    (UDP/TCP destination port)
		{Code: bpfLD | bpfH | bpfIND, K: 2},
		// if A == dstPort goto accept else drop
		{Code: bpfJMP | bpfJEQ | bpfK, Jt: 0, Jf: 1, K: uint32(dstPort)},
		// accept up to 256 KiB
		{Code: bpfRET | bpfK, K: 0x00040000},
		// drop
		{Code: bpfRET | bpfK, K: 0},
	}
	prog := unix.SockFprog{
		Len:    uint16(len(filter)),
		Filter: &filter[0],
	}
	return unix.SetsockoptSockFprog(fd, unix.SOL_SOCKET, unix.SO_ATTACH_FILTER, &prog)
}

// PoolStats returns runtime rotation and cooldown counters for the outbound source IP pool.
func (c *PacketConn) PoolStats() []PoolEntryStat {
	return c.pool.Stats()
}

// ReadFrom waits for the next encapsulated datagram addressed to LocalPort, dynamically
// learns the authenticated peer's remote port when PeerPort was 0, updates closed-loop
// pool health, and returns the inner payload with canonical PeerAddr for QUIC continuity.
func (c *PacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()

	for {
		if c.closed.Load() {
			return 0, nil, net.ErrClosed
		}

		n, _, err := unix.Recvfrom(c.recvFD, c.recvBuf, 0)
		if err == nil {
			srcIP, srcPort, payload, ok := ParseIPv4Packet(c.recvBuf[:n], c.proto, c.cfg.LocalPort)
			if !ok {
				continue
			}
			// Enforce strict peer-bound source validation (supports optional triangular ReturnIP).
			if !srcIP.Equal(c.cfg.PeerIP) && (c.cfg.ReturnIP == nil || !srcIP.Equal(c.cfg.ReturnIP)) {
				continue
			}
			if c.obfs != nil {
				opened, openErr := c.obfs.Open(payload)
				if openErr != nil {
					continue
				}
				payload = opened
			}
			if srcPort > 0 && c.cfg.PeerPort == 0 {
				c.peerPort.Store(uint32(srcPort))
			}
			c.lastRecvNano.Store(time.Now().UnixNano())
			c.txSinceRecv.Store(0)

			c.lastSrcMu.Lock()
			lastIP := c.lastSrcIP
			c.lastSrcMu.Unlock()
			if lastIP != nil {
				c.pool.RecordSuccess(lastIP)
			}

			copied := copy(p, payload)
			return copied, c.peerAddr, nil
		}
		if err != unix.EAGAIN && err != unix.EWOULDBLOCK {
			if c.closed.Load() {
				return 0, nil, net.ErrClosed
			}
			return 0, nil, err
		}

		timeoutMs := -1
		c.deadlineMu.Lock()
		dl := c.readDeadline
		c.deadlineMu.Unlock()
		if !dl.IsZero() {
			rem := time.Until(dl)
			if rem <= 0 {
				return 0, nil, os.ErrDeadlineExceeded
			}
			timeoutMs = int(rem.Milliseconds())
			if timeoutMs == 0 {
				timeoutMs = 1
			}
		}

		fds := []unix.PollFd{
			{Fd: int32(c.recvFD), Events: unix.POLLIN},
			{Fd: int32(c.wakePipe[0]), Events: unix.POLLIN},
		}
		_, pollErr := unix.Poll(fds, timeoutMs)
		if pollErr == unix.EINTR {
			continue
		}
		if pollErr != nil {
			if c.closed.Load() {
				return 0, nil, net.ErrClosed
			}
			return 0, nil, pollErr
		}
		if fds[1].Revents&unix.POLLIN != 0 {
			var drain [16]byte
			_, _ = unix.Read(c.wakePipe[0], drain[:])
			if c.closed.Load() {
				return 0, nil, net.ErrClosed
			}
		}
	}
}

// WriteTo encapsulates payload inside an IPv4/UDP or IPv4/Fake-TCP packet addressed strictly
// to the paired PeerIP using pooled TX buffers and closed-loop SourcePool feedback.
func (c *PacketConn) WriteTo(p []byte, _ net.Addr) (int, error) {
	if c.closed.Load() {
		return 0, net.ErrClosed
	}

	dstPort := uint16(c.peerPort.Load())
	if dstPort == 0 {
		dstPort = c.cfg.LocalPort
	}

	// Closed-loop silence check: if we sent a burst without any inbound reply for >= 3s,
	// mark the last outbound source IP as failed so SourcePool cools it down and rotates.
	if sent := c.txSinceRecv.Add(1); sent >= silenceFailPktWindow {
		lastRecv := time.Unix(0, c.lastRecvNano.Load())
		if time.Since(lastRecv) >= silenceFailMinElapsed {
			c.txSinceRecv.Store(0)
			c.lastSrcMu.Lock()
			stalledIP := c.lastSrcIP
			c.lastSrcMu.Unlock()
			if stalledIP != nil {
				c.pool.RecordFailure(stalledIP)
			}
		}
	}

	srcIP := c.pool.Next()
	if srcIP == nil {
		return 0, errors.New("asymmetric source pool has no valid IPv4 address")
	}
	c.lastSrcMu.Lock()
	c.lastSrcIP = srcIP
	c.lastSrcMu.Unlock()

	ipID := uint16(c.ipID.Add(1))

	wirePayload := p
	var obfsBufPtr *[]byte
	if c.obfs != nil {
		obfsBufPtr = c.obfsTxPool.Get().(*[]byte)
		defer c.obfsTxPool.Put(obfsBufPtr)
		var obfsErr error
		wirePayload, obfsErr = c.obfs.SealInto(*obfsBufPtr, p)
		if obfsErr != nil {
			return 0, obfsErr
		}
	}

	pktBufPtr := c.pktTxPool.Get().(*[]byte)
	defer c.pktTxPool.Put(pktBufPtr)

	var (
		pkt []byte
		err error
	)
	if c.proto == protoTCP {
		seq := c.seq.Add(uint32(len(wirePayload)))
		pkt, err = BuildIPv4FakeTCPInto(*pktBufPtr, srcIP, c.cfg.PeerIP, c.cfg.LocalPort, dstPort, c.cfg.TTL, ipID, seq, c.ack, wirePayload)
	} else {
		pkt, err = BuildIPv4UDPInto(*pktBufPtr, srcIP, c.cfg.PeerIP, c.cfg.LocalPort, dstPort, c.cfg.TTL, ipID, wirePayload)
	}
	if err != nil {
		return 0, err
	}

	if err := unix.Sendto(c.sendFD, pkt, 0, &c.peerSockAddr); err != nil {
		c.pool.RecordFailure(srcIP)
		return 0, err
	}
	return len(p), nil
}

// Close shuts down both raw sockets and unblocks any pending ReadFrom call.
func (c *PacketConn) Close() error {
	c.closeOnce.Do(func() {
		c.closed.Store(true)
		_, _ = unix.Write(c.wakePipe[1], []byte{1})
		err1 := unix.Close(c.sendFD)
		err2 := unix.Close(c.recvFD)
		_ = unix.Close(c.wakePipe[0])
		_ = unix.Close(c.wakePipe[1])
		if err1 != nil {
			c.closeErr = err1
		} else {
			c.closeErr = err2
		}
	})
	return c.closeErr
}

// LocalAddr returns the bound local UDP endpoint address.
func (c *PacketConn) LocalAddr() net.Addr {
	return c.localAddr
}

// SetDeadline sets the read deadline for ReadFrom (raw writes are non-blocking datagrams).
func (c *PacketConn) SetDeadline(t time.Time) error {
	return c.SetReadDeadline(t)
}

// SetReadDeadline updates the read deadline and wakes any blocked ReadFrom call.
func (c *PacketConn) SetReadDeadline(t time.Time) error {
	c.deadlineMu.Lock()
	c.readDeadline = t
	c.deadlineMu.Unlock()
	if !c.closed.Load() {
		_, _ = unix.Write(c.wakePipe[1], []byte{1})
	}
	return nil
}

// SetWriteDeadline is a no-op for non-blocking raw datagram sends.
func (c *PacketConn) SetWriteDeadline(time.Time) error {
	return nil
}
