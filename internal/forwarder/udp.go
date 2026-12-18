package forwarder

import (
	"context"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"raah-daro/internal/perf"
)

const (
	// DefaultUDPIdleTimeout is the inactivity duration after which a NATed UDP session is reaped.
	DefaultUDPIdleTimeout = 60 * time.Second
	// DefaultMaxUDPSessions bounds concurrent active UDP client sessions per mapping rule.
	DefaultMaxUDPSessions = 1024
	// udpSendQueueCap bounds queued outbound datagrams per UDP session to isolate slow peers.
	udpSendQueueCap = 64
)

// IngressOptions configures optional UDP/TCP ingress behavior (primarily tuned defaults or test hooks).
type IngressOptions struct {
	Budget         *Budget
	MSS            int
	UDPIdleTimeout time.Duration
	MaxUDPSessions int
	PerfProfile    perf.Profile
}

var udpPayloadPool = sync.Pool{
	New: func() any {
		buf := make([]byte, MaxUDPDatagramSize)
		return &buf
	},
}

type udpSession struct {
	key        string
	clientAddr net.Addr
	sendCh     chan []byte
	closedCh   chan struct{}
	closeOnce  sync.Once
	lastActive atomic.Int64
}

func newUDPSession(key string, clientAddr net.Addr) *udpSession {
	s := &udpSession{
		key:        key,
		clientAddr: clientAddr,
		sendCh:     make(chan []byte, udpSendQueueCap),
		closedCh:   make(chan struct{}),
	}
	s.touch(time.Now())
	return s
}

func (s *udpSession) touch(now time.Time) {
	s.lastActive.Store(now.UnixNano())
}

func (s *udpSession) lastActiveTime() time.Time {
	return time.Unix(0, s.lastActive.Load())
}

func (s *udpSession) close() {
	s.closeOnce.Do(func() {
		close(s.closedCh)
	})
}

func (s *udpSession) isClosed() bool {
	select {
	case <-s.closedCh:
		return true
	default:
		return false
	}
}

func startUDPIngress(ctx context.Context, opener StreamOpener, rule MappingRule, opts IngressOptions) (*IngressListener, error) {
	idleTimeout := opts.UDPIdleTimeout
	if idleTimeout <= 0 {
		idleTimeout = DefaultUDPIdleTimeout
	}
	maxSessions := opts.MaxUDPSessions
	if maxSessions <= 0 {
		maxSessions = DefaultMaxUDPSessions
	}

	pc, err := net.ListenPacket("udp", rule.ListenAddr)
	if err != nil {
		return nil, fmt.Errorf("failed to listen udp on %s: %w", rule.ListenAddr, err)
	}

	udpCtx, udpCancel := context.WithCancel(ctx)
	il := &IngressListener{
		rule:    rule,
		opener:  opener,
		pktConn: pc,
		cancel:  udpCancel,
		budget:  opts.Budget, limiter: opts.limiter(rule),
		udpIdleTimeout: idleTimeout,
		maxUDPSessions: maxSessions,
		udpSessions:    make(map[string]*udpSession),
	}

	go func() {
		<-udpCtx.Done()
		il.closeAllUDPSessions()
		_ = pc.Close()
	}()

	go il.udpReadLoop(udpCtx)
	return il, nil
}

func (il *IngressListener) closeAllUDPSessions() {
	il.udpMu.Lock()
	il.udpStopped = true
	list := make([]*udpSession, 0, len(il.udpSessions))
	for _, s := range il.udpSessions {
		list = append(list, s)
	}
	il.udpMu.Unlock()

	for _, s := range list {
		s.close()
	}
}

func (il *IngressListener) udpReadLoop(ctx context.Context) {
	buf := make([]byte, MaxUDPDatagramSize)
	for {
		n, clientAddr, err := il.pktConn.ReadFrom(buf)
		if err != nil {
			return
		}

		pkt := make([]byte, n)
		copy(pkt, buf[:n])

		now := time.Now()
		key := clientAddr.String()

		il.udpMu.Lock()
		if il.udpStopped {
			il.udpMu.Unlock()
			return
		}

		sess, ok := il.udpSessions[key]
		if ok && sess.isClosed() {
			delete(il.udpSessions, key)
			ok = false
		}

		if !ok {
			if len(il.udpSessions) >= il.maxUDPSessions {
				// Reap any already-idle sessions before dropping new traffic
				for k, candidate := range il.udpSessions {
					if now.Sub(candidate.lastActiveTime()) >= il.udpIdleTimeout {
						candidate.close()
						delete(il.udpSessions, k)
					}
				}
			}
			if len(il.udpSessions) >= il.maxUDPSessions {
				il.udpMu.Unlock()
				atomic.AddInt64(&il.stats.PacketsDropped, 1)
				continue
			}

			if !il.budget.acquire() {
				il.udpMu.Unlock()
				atomic.AddInt64(&il.stats.PacketsDropped, 1)
				continue
			}
			sess = newUDPSession(key, clientAddr)
			il.udpSessions[key] = sess
			atomic.AddInt64(&il.stats.ActiveStreams, 1)
			atomic.AddInt64(&il.stats.TotalStreams, 1)
			sess.sendCh <- pkt
			il.udpMu.Unlock()

			go il.runUDPSession(ctx, sess)
			continue
		}

		sess.touch(now)
		select {
		case sess.sendCh <- pkt:
		default:
			atomic.AddInt64(&il.stats.PacketsDropped, 1)
		}
		il.udpMu.Unlock()
	}
}

func (il *IngressListener) removeUDPSession(sess *udpSession) {
	il.udpMu.Lock()
	if cur, ok := il.udpSessions[sess.key]; ok && cur == sess {
		delete(il.udpSessions, sess.key)
	}
	il.udpMu.Unlock()
}

func (il *IngressListener) runUDPSession(ctx context.Context, sess *udpSession) {
	defer il.budget.release()
	defer atomic.AddInt64(&il.stats.ActiveStreams, -1)
	defer il.removeUDPSession(sess)
	defer sess.close()

	stream, err := il.opener.OpenDataStream()
	if err != nil {
		return
	}
	stopOnCancel := context.AfterFunc(ctx, func() { _ = stream.Close() })
	defer stopOnCancel()
	defer func() { _ = stream.Close() }()

	localAddr := ""
	if il.pktConn.LocalAddr() != nil {
		localAddr = il.pktConn.LocalAddr().String()
	}

	_ = stream.SetDeadline(time.Now().Add(10 * time.Second))
	hdr := StreamHeader{
		Version:    ForwardHeaderVersion,
		Protocol:   ProtoUDP,
		TargetAddr: il.rule.TargetAddr,
		ClientAddr: sess.key,
		DstAddr:    localAddr,
	}
	if err := WriteHeader(stream, hdr); err != nil {
		return
	}
	if err := ReadAck(stream); err != nil {
		return
	}
	_ = stream.SetDeadline(time.Time{})

	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		bufPtr := udpPayloadPool.Get().(*[]byte)
		defer udpPayloadPool.Put(bufPtr)
		buf := *bufPtr

		for {
			n, err := ReadDatagram(stream, buf)
			if err != nil {
				sess.close()
				return
			}
			sess.touch(time.Now())
			if il.limiter != nil {
				if il.limiter.QuotaExceeded() {
					sess.close()
					return
				}
				il.limiter.WaitTokens(n)
			}
			if _, werr := il.pktConn.WriteTo(buf[:n], sess.clientAddr); werr != nil {
				sess.close()
				return
			}
			atomic.AddInt64(&il.stats.BytesReceived, int64(n))
			atomic.AddInt64(&il.stats.PacketsReceived, 1)
			if il.limiter != nil {
				il.limiter.RecordBytes(int64(n))
			}
		}
	}()

	checkInterval := il.udpIdleTimeout / 3
	if checkInterval < 25*time.Millisecond {
		checkInterval = 25 * time.Millisecond
	}
	if checkInterval > 5*time.Second {
		checkInterval = 5 * time.Second
	}
	idleTicker := time.NewTicker(checkInterval)
	defer idleTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			_ = stream.Close()
			<-readerDone
			return
		case <-sess.closedCh:
			_ = stream.Close()
			<-readerDone
			return
		case <-idleTicker.C:
			if time.Since(sess.lastActiveTime()) >= il.udpIdleTimeout {
				_ = stream.Close()
				<-readerDone
				return
			}
		case pkt := <-sess.sendCh:
			if il.limiter != nil {
				if il.limiter.QuotaExceeded() {
					_ = stream.Close()
					<-readerDone
					return
				}
				il.limiter.WaitTokens(len(pkt))
			}
			if err := WriteDatagram(stream, pkt); err != nil {
				_ = stream.Close()
				<-readerDone
				return
			}
			sess.touch(time.Now())
			atomic.AddInt64(&il.stats.BytesSent, int64(len(pkt)))
			atomic.AddInt64(&il.stats.PacketsSent, 1)
			if il.limiter != nil {
				il.limiter.RecordBytes(int64(len(pkt)))
			}
		}
	}
}

func handleUDPEgressStream(stream net.Conn, hdr *StreamHeader) {
	dialer := net.Dialer{Timeout: 5 * time.Second}
	targetConn, err := dialer.Dial("udp", hdr.TargetAddr)
	if err != nil {
		_ = WriteAck(stream, err.Error())
		_ = stream.Close()
		return
	}

	if err := WriteAck(stream, ""); err != nil {
		_ = targetConn.Close()
		_ = stream.Close()
		return
	}
	_ = stream.SetDeadline(time.Time{})

	relayUDP(stream, targetConn, DefaultUDPIdleTimeout)
}

func relayUDP(stream net.Conn, targetConn net.Conn, idleTimeout time.Duration) {
	if idleTimeout <= 0 {
		idleTimeout = DefaultUDPIdleTimeout
	}
	defer func() {
		_ = targetConn.Close()
		_ = stream.Close()
	}()

	var wg sync.WaitGroup
	wg.Add(2)

	// Tunnel stream -> target UDP socket
	go func() {
		defer wg.Done()
		bufPtr := udpPayloadPool.Get().(*[]byte)
		defer udpPayloadPool.Put(bufPtr)
		buf := *bufPtr

		for {
			n, err := ReadDatagram(stream, buf)
			if err != nil {
				_ = targetConn.Close()
				return
			}
			if _, err := targetConn.Write(buf[:n]); err != nil {
				_ = stream.Close()
				_ = targetConn.Close()
				return
			}
		}
	}()

	// Target UDP socket -> tunnel stream
	go func() {
		defer wg.Done()
		bufPtr := udpPayloadPool.Get().(*[]byte)
		defer udpPayloadPool.Put(bufPtr)
		buf := *bufPtr

		for {
			_ = targetConn.SetReadDeadline(time.Now().Add(idleTimeout))
			n, err := targetConn.Read(buf)
			if err != nil {
				_ = stream.Close()
				_ = targetConn.Close()
				return
			}
			if err := WriteDatagram(stream, buf[:n]); err != nil {
				_ = stream.Close()
				_ = targetConn.Close()
				return
			}
		}
	}()

	wg.Wait()
}
