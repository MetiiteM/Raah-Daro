//go:build linux

package linktest

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	quic "github.com/quic-go/quic-go"
	"golang.org/x/sys/unix"

	"raah-daro/internal/transport/asymmetric"
)

const (
	// Shared ChaCha20 + padding framing key used solely on ephemeral linktest Fake-TCP probes
	// to isolate linktest QUIC datagrams from OS RST noise and unsolicited port scanners.
	asymLinktestObfsKey = "raah-daro-linktest-faketcp-v1"

	ltBpfLDX uint16 = 0x01
	ltBpfLD  uint16 = 0x00
	ltBpfJMP uint16 = 0x05
	ltBpfRET uint16 = 0x06
	ltBpfH   uint16 = 0x08
	ltBpfB   uint16 = 0x10
	ltBpfIND uint16 = 0x40
	ltBpfMSH uint16 = 0xa0
	ltBpfJEQ uint16 = 0x10
	ltBpfK   uint16 = 0x00
)

func checkAsymmetricCapability() error {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_RAW, unix.IPPROTO_RAW)
	if err != nil {
		return fmt.Errorf("CAP_NET_RAW not available (%v)", err)
	}
	_ = unix.Close(fd)
	return nil
}

// listenAsymmetricQUIC starts a stateless Fake-TCP + ChaCha20 QUIC listener on asymPort when CAP_NET_RAW is granted.
func listenAsymmetricQUIC(cfg ServerConfig, tlsCfg *tls.Config, onSpoofProbe func(token, observedSrc, claimedSrc, tag string)) (*quic.Listener, io.Closer, error) {
	if err := checkAsymmetricCapability(); err != nil {
		return nil, nil, err
	}
	pconn, err := newFakeTCPServerPacketConn(uint16(cfg.AsymPort), cfg.AsymReturnIP, cfg.SpoofSourceIPs, onSpoofProbe)
	if err != nil {
		return nil, nil, err
	}
	qLn, err := quic.Listen(pconn, tlsCfg, &quic.Config{
		HandshakeIdleTimeout: 8 * time.Second,
		MaxIdleTimeout:       20 * time.Second,
	})
	if err != nil {
		_ = pconn.Close()
		return nil, nil, err
	}
	return qLn, pconn, nil
}

func dialAsymmetricQUIC(ctx context.Context, cfg RunConfig, port int, tlsCfg *tls.Config, useSpoof bool) (io.ReadWriteCloser, error) {
	if useSpoof && len(cfg.SpoofSourceIPs) == 0 {
		return nil, &asymSkipError{reason: "provide --spoof-ips (and --return-ip on server) to test real source-IP spoofing"}
	}
	if err := checkAsymmetricCapability(); err != nil {
		return nil, &asymSkipError{reason: "Requires Linux CAP_NET_RAW (" + err.Error() + ")"}
	}
	peerIPAddr, err := net.ResolveIPAddr("ip4", cfg.TargetHost)
	if err != nil || peerIPAddr == nil || peerIPAddr.IP.To4() == nil {
		return nil, &asymSkipError{reason: "asymmetric-quic requires an IPv4 target host"}
	}
	peerIP := peerIPAddr.IP.To4()
	remoteAddr := &net.UDPAddr{IP: peerIP, Port: port}

	probeDial, err := net.DialUDP("udp4", nil, remoteAddr)
	if err != nil {
		return nil, &asymSkipError{reason: fmt.Sprintf("unable to determine local IPv4 route: %v", err)}
	}
	localIP := probeDial.LocalAddr().(*net.UDPAddr).IP.To4()
	_ = probeDial.Close()
	if localIP == nil || localIP.IsUnspecified() {
		localIP = net.IPv4(127, 0, 0, 1)
	}

	var rnd [2]byte
	_, _ = rand.Read(rnd[:])
	srcPort := 42000 + int(binary.BigEndian.Uint16(rnd[:])%18000)

	var srcIPs []string
	if useSpoof {
		srcIPs = cfg.SpoofSourceIPs
	}
	rawPConn, err := asymmetric.NewPacketConn(asymmetric.Config{
		LocalAddr:   net.JoinHostPort(localIP.String(), strconv.Itoa(srcPort)),
		PeerAddr:    net.JoinHostPort(peerIP.String(), strconv.Itoa(port)),
		SourceIPs:   srcIPs,
		WireProfile: asymmetric.WireProfileFakeTCP,
		ObfsKey:     asymLinktestObfsKey,
		PadMax:      24,
	})
	if err != nil {
		return nil, &asymSkipError{reason: err.Error()}
	}

	qTLS := tlsCfg.Clone()
	qTLS.NextProtos = []string{linktestALPN, "h3"}
	tr := &quic.Transport{Conn: rawPConn}
	qc, err := tr.Dial(ctx, remoteAddr, qTLS, &quic.Config{
		HandshakeIdleTimeout: cfg.Timeout,
		MaxIdleTimeout:       cfg.Timeout * 2,
	})
	if err != nil {
		_ = tr.Close()
		_ = rawPConn.Close()
		return nil, err
	}
	st, err := qc.OpenStreamSync(ctx)
	if err != nil {
		_ = qc.CloseWithError(0, "open failed")
		_ = tr.Close()
		_ = rawPConn.Close()
		return nil, err
	}
	_ = st.SetDeadline(time.Now().Add(cfg.Timeout * 2))
	return &quicProbeConn{
		qc:           qc,
		st:           st,
		extraClosers: []io.Closer{tr, rawPConn},
	}, nil
}

// fakeTCPServerPacketConn is a multi-peer stateless raw IPv4 Fake-TCP net.PacketConn for linktest.
type fakeTCPServerPacketConn struct {
	localPort uint16
	obfs      *asymmetric.Obfuscator
	sendFD    int
	recvFD    int
	udpRecvFD int
	wakePipe  [2]int
	ipID      atomic.Uint32
	seq       atomic.Uint32

	returnIP     net.IP
	spoofPool    *asymmetric.SourcePool
	onSpoofProbe func(token, observedSrc, claimedSrc, tag string)
	peerMu       sync.RWMutex
	peerLocalIP  map[string]net.IP

	readMu       sync.Mutex
	recvBuf      []byte
	deadlineMu   sync.Mutex
	readDeadline time.Time
	closed       atomic.Bool
	closeOnce    sync.Once
}

var _ net.PacketConn = (*fakeTCPServerPacketConn)(nil)

func newFakeTCPServerPacketConn(localPort uint16, returnIPRaw string, spoofSpecs []string, onSpoofProbe func(token, observedSrc, claimedSrc, tag string)) (*fakeTCPServerPacketConn, error) {
	var returnIP net.IP
	if s := strings.TrimSpace(returnIPRaw); s != "" {
		if parsed := net.ParseIP(s).To4(); parsed != nil {
			returnIP = parsed
		}
	}
	var spoofPool *asymmetric.SourcePool
	if len(spoofSpecs) > 0 {
		if expanded, expErr := asymmetric.ExpandIPSpecs(spoofSpecs); expErr == nil && len(expanded) > 0 {
			spoofPool = asymmetric.NewSourcePool(expanded, nil, asymmetric.DefaultMaxFailures, asymmetric.DefaultCooldown)
		}
	}
	obfs, err := asymmetric.NewObfuscator(asymLinktestObfsKey, 24)
	if err != nil {
		return nil, err
	}
	sendFD, err := unix.Socket(unix.AF_INET, unix.SOCK_RAW, unix.IPPROTO_RAW)
	if err != nil {
		return nil, err
	}
	if err := unix.SetsockoptInt(sendFD, unix.IPPROTO_IP, unix.IP_HDRINCL, 1); err != nil {
		_ = unix.Close(sendFD)
		return nil, err
	}
	recvFD, err := unix.Socket(unix.AF_INET, unix.SOCK_RAW|unix.SOCK_NONBLOCK, unix.IPPROTO_TCP)
	if err != nil {
		_ = unix.Close(sendFD)
		return nil, err
	}
	if err := attachLTPortBPF(recvFD, localPort); err != nil {
		_ = unix.Close(recvFD)
		_ = unix.Close(sendFD)
		return nil, err
	}
	udpRecvFD, err := unix.Socket(unix.AF_INET, unix.SOCK_RAW|unix.SOCK_NONBLOCK, unix.IPPROTO_UDP)
	if err == nil {
		if bErr := attachLTPortBPF(udpRecvFD, localPort); bErr != nil {
			_ = unix.Close(udpRecvFD)
			udpRecvFD = -1
		}
	} else {
		udpRecvFD = -1
	}
	var pipeFDs [2]int
	if err := unix.Pipe2(pipeFDs[:], unix.O_NONBLOCK); err != nil {
		if udpRecvFD >= 0 {
			_ = unix.Close(udpRecvFD)
		}
		_ = unix.Close(recvFD)
		_ = unix.Close(sendFD)
		return nil, err
	}

	return &fakeTCPServerPacketConn{
		localPort:    localPort,
		returnIP:     returnIP,
		spoofPool:    spoofPool,
		onSpoofProbe: onSpoofProbe,
		obfs:         obfs,
		sendFD:       sendFD,
		recvFD:       recvFD,
		udpRecvFD:    udpRecvFD,
		wakePipe:     pipeFDs,
		peerLocalIP:  make(map[string]net.IP),
		recvBuf:      make([]byte, 65535),
	}, nil
}

func attachLTPortBPF(fd int, dstPort uint16) error {
	filter := []unix.SockFilter{
		{Code: ltBpfLDX | ltBpfB | ltBpfMSH, K: 0},
		{Code: ltBpfLD | ltBpfH | ltBpfIND, K: 2},
		{Code: ltBpfJMP | ltBpfJEQ | ltBpfK, Jt: 0, Jf: 1, K: uint32(dstPort)},
		{Code: ltBpfRET | ltBpfK, K: 0x00040000},
		{Code: ltBpfRET | ltBpfK, K: 0},
	}
	return unix.SetsockoptSockFprog(fd, unix.SOL_SOCKET, unix.SO_ATTACH_FILTER, &unix.SockFprog{
		Len:    uint16(len(filter)),
		Filter: &filter[0],
	})
}

func (c *fakeTCPServerPacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()

	for {
		if c.closed.Load() {
			return 0, nil, net.ErrClosed
		}
		n, _, err := unix.Recvfrom(c.recvFD, c.recvBuf, 0)
		if err == nil {
			raw := c.recvBuf[:n]
			srcIP, srcPort, payload, ok := asymmetric.ParseIPv4Packet(raw, unix.IPPROTO_TCP, c.localPort)
			if !ok || len(payload) == 0 {
				continue
			}
			opened, openErr := c.obfs.Open(payload)
			if openErr != nil {
				continue
			}
			if c.onSpoofProbe != nil && bytes.HasPrefix(opened, []byte("RDSPOOF|")) {
				fields := strings.Split(string(opened), "|")
				if len(fields) >= 3 {
					tag := ""
					if len(fields) >= 4 {
						tag = strings.TrimSpace(fields[3])
					}
					c.onSpoofProbe(strings.TrimSpace(fields[1]), srcIP.String(), strings.TrimSpace(fields[2]), tag)
				}
				continue
			}
			peerIP := srcIP
			if c.returnIP != nil {
				peerIP = c.returnIP
			}
			raddr := &net.UDPAddr{IP: peerIP, Port: int(srcPort)}
			if len(raw) >= 20 {
				dstIP := make(net.IP, 4)
				copy(dstIP, raw[16:20])
				c.peerMu.Lock()
				c.peerLocalIP[raddr.String()] = dstIP
				c.peerMu.Unlock()
			}
			copied := copy(p, opened)
			return copied, raddr, nil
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

		if c.udpRecvFD >= 0 {
			for {
				un, _, uerr := unix.Recvfrom(c.udpRecvFD, c.recvBuf, 0)
				if uerr != nil {
					break
				}
				srcIP, _, payload, ok := asymmetric.ParseIPv4Packet(c.recvBuf[:un], unix.IPPROTO_UDP, c.localPort)
				if !ok || len(payload) == 0 {
					continue
				}
				opened, openErr := c.obfs.Open(payload)
				if openErr != nil {
					continue
				}
				if c.onSpoofProbe != nil && bytes.HasPrefix(opened, []byte("RDSPOOF|")) {
					fields := strings.Split(string(opened), "|")
					if len(fields) >= 3 {
						tag := ""
						if len(fields) >= 4 {
							tag = strings.TrimSpace(fields[3])
						}
						c.onSpoofProbe(strings.TrimSpace(fields[1]), srcIP.String(), strings.TrimSpace(fields[2]), tag)
					}
				}
			}
		}

		fds := []unix.PollFd{
			{Fd: int32(c.recvFD), Events: unix.POLLIN},
			{Fd: int32(c.wakePipe[0]), Events: unix.POLLIN},
		}
		if c.udpRecvFD >= 0 {
			fds = append(fds, unix.PollFd{Fd: int32(c.udpRecvFD), Events: unix.POLLIN})
		}
		_, pollErr := unix.Poll(fds, timeoutMs)
		if pollErr != nil && pollErr != unix.EINTR {
			if c.closed.Load() {
				return 0, nil, net.ErrClosed
			}
			return 0, nil, pollErr
		}
		if fds[1].Revents&unix.POLLIN != 0 {
			var drain [64]byte
			_, _ = unix.Read(c.wakePipe[0], drain[:])
			if c.closed.Load() {
				return 0, nil, net.ErrClosed
			}
		}
	}
}

func (c *fakeTCPServerPacketConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	if c.closed.Load() {
		return 0, net.ErrClosed
	}
	ua, ok := addr.(*net.UDPAddr)
	if !ok || ua.IP.To4() == nil || ua.Port <= 0 {
		return 0, errors.New("fakeTCPServerPacketConn requires IPv4 *net.UDPAddr")
	}
	var srcIP net.IP
	if c.spoofPool != nil {
		srcIP = c.spoofPool.Next()
	}
	if srcIP == nil {
		c.peerMu.RLock()
		srcIP = c.peerLocalIP[ua.String()]
		c.peerMu.RUnlock()
	}
	if srcIP == nil {
		return 0, errors.New("unknown peer local IP")
	}
	sealed, err := c.obfs.Seal(p)
	if err != nil {
		return 0, err
	}
	ipID := uint16(c.ipID.Add(1))
	seq := c.seq.Add(uint32(len(sealed) + 1))
	pkt, err := asymmetric.BuildIPv4FakeTCP(srcIP, ua.IP.To4(), c.localPort, uint16(ua.Port), asymmetric.DefaultTTL, ipID, seq, 1, sealed)
	if err != nil {
		return 0, err
	}
	var dst unix.SockaddrInet4
	copy(dst.Addr[:], ua.IP.To4())
	if err := unix.Sendto(c.sendFD, pkt, 0, &dst); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *fakeTCPServerPacketConn) Close() error {
	c.closeOnce.Do(func() {
		c.closed.Store(true)
		_, _ = unix.Write(c.wakePipe[1], []byte{1})
		_ = unix.Close(c.recvFD)
		if c.udpRecvFD >= 0 {
			_ = unix.Close(c.udpRecvFD)
		}
		_ = unix.Close(c.sendFD)
		_ = unix.Close(c.wakePipe[0])
		_ = unix.Close(c.wakePipe[1])
	})
	return nil
}

func sendReverseSpoofProbes(dstHost string, dstPort int, token string, asymPort int, returnIPRaw string) error {
	dstIPAddr, err := net.ResolveIPAddr("ip4", dstHost)
	if err != nil || dstIPAddr == nil || dstIPAddr.IP.To4() == nil {
		return fmt.Errorf("invalid reverse probe peer IP %q", dstHost)
	}
	dstIP := dstIPAddr.IP.To4()

	var srcIP net.IP
	if s := strings.TrimSpace(returnIPRaw); s != "" {
		srcIP = net.ParseIP(s).To4()
	}
	if srcIP == nil {
		if probeDial, derr := net.DialUDP("udp4", nil, &net.UDPAddr{IP: dstIP, Port: dstPort}); derr == nil {
			if ua, ok := probeDial.LocalAddr().(*net.UDPAddr); ok && ua.IP.To4() != nil && !ua.IP.IsUnspecified() {
				srcIP = append(net.IP(nil), ua.IP.To4()...)
			}
			_ = probeDial.Close()
		}
	}
	if srcIP == nil {
		srcIP = net.IPv4(127, 0, 0, 1)
	}

	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_RAW, unix.IPPROTO_RAW)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if err := unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_HDRINCL, 1); err != nil {
		return err
	}
	obfs, err := asymmetric.NewObfuscator(asymLinktestObfsKey, 24)
	if err != nil {
		return err
	}

	var dst unix.SockaddrInet4
	copy(dst.Addr[:], dstIP)
	srcPort := uint16(asymPort)
	if srcPort == 0 {
		srcPort = uint16(DefaultBasePort + 2)
	}
	payload := []byte(fmt.Sprintf("RDSPOOFREV|%s|%d", token, dstPort))
	for i := 0; i < 3; i++ {
		sealed, serr := obfs.Seal(payload)
		if serr != nil {
			return serr
		}
		var pkt []byte
		switch i {
		case 0:
			pkt, err = asymmetric.BuildIPv4FakeTCP(srcIP, dstIP, srcPort, uint16(dstPort), asymmetric.DefaultTTL, uint16(100+i), uint32(1000+i), 1, sealed)
		case 1:
			pkt, err = asymmetric.BuildIPv4FakeTCPSYN(srcIP, dstIP, srcPort, uint16(dstPort), asymmetric.DefaultTTL, uint16(100+i), uint32(1000+i), sealed)
		default:
			pkt, err = asymmetric.BuildIPv4UDP(srcIP, dstIP, srcPort, uint16(dstPort), asymmetric.DefaultTTL, uint16(100+i), sealed)
		}
		if err != nil {
			return err
		}
		if err := unix.Sendto(fd, pkt, 0, &dst); err != nil {
			return err
		}
		time.Sleep(5 * time.Millisecond)
	}
	return nil
}

func (c *fakeTCPServerPacketConn) LocalAddr() net.Addr {
	return &net.UDPAddr{IP: net.IPv4zero, Port: int(c.localPort)}
}

func (c *fakeTCPServerPacketConn) SetDeadline(t time.Time) error {
	return c.SetReadDeadline(t)
}

func (c *fakeTCPServerPacketConn) SetReadDeadline(t time.Time) error {
	c.deadlineMu.Lock()
	c.readDeadline = t
	c.deadlineMu.Unlock()
	_, _ = unix.Write(c.wakePipe[1], []byte{1})
	return nil
}

func (c *fakeTCPServerPacketConn) SetWriteDeadline(time.Time) error {
	return nil
}
