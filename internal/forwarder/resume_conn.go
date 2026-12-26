package forwarder

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"time"
)

const (
	resumeData byte = iota + 1
	resumeAck
	resumeFIN
	resumeAbort
	resumeChunk       = 64 * 1024
	resumeRetention   = 30 * time.Second
	resumeAckTimeout  = 1500 * time.Millisecond
	resumeHealthCheck = 150 * time.Millisecond
	resumeHealthHold  = 300 * time.Millisecond
)

var errResumeClosed = errors.New("resumable stream closed")

type resumeLink struct {
	net.Conn
	writeMu sync.Mutex
}

func (l *resumeLink) send(kind byte, seq uint64, data []byte) error {
	l.writeMu.Lock()
	defer l.writeMu.Unlock()
	_ = l.SetWriteDeadline(time.Now().Add(resumeAckTimeout))
	defer l.SetWriteDeadline(time.Time{})
	var header [13]byte
	header[0] = kind
	binary.BigEndian.PutUint64(header[1:9], seq)
	binary.BigEndian.PutUint32(header[9:13], uint32(len(data)))
	b := net.Buffers{header[:], data}
	n, err := b.WriteTo(l.Conn)
	if err == nil && n != int64(len(header)+len(data)) {
		err = io.ErrShortWrite
	}
	return err
}

// resumeConn owns the logical connection. An attachment owns only the
// current carrier stream. Both sequence numbers survive attachment loss.
type resumeConn struct {
	trace                 *streamTrace
	mu                    sync.Mutex
	writeMu               sync.Mutex
	change                chan struct{}
	done                  chan struct{}
	link                  *resumeLink
	buffer                []byte
	sent, acked, received uint64
	readFIN, writeFIN     bool
	err                   error
	readUntil, writeUntil time.Time
	localAddr, remoteAddr net.Addr
	detachedAt            time.Time
	reconnect             func(*resumeLink, time.Time)
	earlyResume           func(*resumeLink, time.Time)
	onResume              func(bool, time.Duration, time.Duration)
	lastDataAt            time.Time
	outageStarted         time.Time
	resumed               bool
}

func newResumeConn(reconnect func(*resumeLink, time.Time)) *resumeConn {
	return &resumeConn{change: make(chan struct{}), done: make(chan struct{}), reconnect: reconnect}
}

func (c *resumeConn) signalLocked() {
	close(c.change)
	c.change = make(chan struct{})
}

func (c *resumeConn) attach(conn net.Conn) bool {
	return c.attachWithHandoff(conn, time.Time{})
}

func (c *resumeConn) attachWithHandoff(conn net.Conn, began time.Time) bool {
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		_ = conn.Close()
		return false
	}
	old := c.link
	link := &resumeLink{Conn: conn}
	if old != nil || !c.detachedAt.IsZero() {
		c.trace.bind(conn, "reattach", "resume")
	}
	c.link = link
	c.detachedAt = time.Time{}
	if c.outageStarted.IsZero() && !began.IsZero() {
		c.outageStarted = began
	}
	c.localAddr, c.remoteAddr = conn.LocalAddr(), conn.RemoteAddr()
	c.signalLocked()
	c.mu.Unlock()

	go c.readFrames(link)
	if old != nil {
		// Closing a failed multiplexed stream can block on its old carrier.
		// The replaced link can no longer deliver data to this connection.
		go old.Close()
	}
	return true
}

func (c *resumeConn) detach(link *resumeLink, reason string) {
	c.mu.Lock()
	if c.link != link || c.err != nil {
		c.mu.Unlock()
		return
	}
	c.trace.bind(link.Conn, "detach", reason)
	c.link = nil
	now := time.Now()
	c.detachedAt = now
	if c.outageStarted.IsZero() {
		c.outageStarted = now
	}
	c.signalLocked()
	c.mu.Unlock()

	// Closing a multiplexed stream can stall behind a blocked carrier write.
	// Retention and reattachment must not wait for the old FIN/reset.
	go link.Close()
	deadline := now.Add(resumeRetention)
	time.AfterFunc(time.Until(deadline), func() {
		c.mu.Lock()
		expired := c.link == nil && c.detachedAt == now && c.err == nil
		if expired {
			c.failLocked()
		}
		c.mu.Unlock()
	})
	if c.reconnect != nil {
		go c.reconnect(link, deadline)
	}
}

func (c *resumeConn) failLocked() *resumeLink {
	if c.err != nil {
		return nil
	}
	c.err = errResumeClosed
	link := c.link
	c.link = nil
	close(c.done)
	c.signalLocked()
	return link
}

func (c *resumeConn) stop() {
	c.mu.Lock()
	link := c.failLocked()
	c.mu.Unlock()
	if link != nil {
		_ = link.Close()
	}
}

func (c *resumeConn) readFrames(link *resumeLink) {
	defer c.detach(link, "carrier_read")
	for {
		var head [13]byte
		if _, err := io.ReadFull(link, head[:]); err != nil {
			return
		}
		kind := head[0]
		seq := binary.BigEndian.Uint64(head[1:9])
		length := binary.BigEndian.Uint32(head[9:13])
		if kind < resumeData || kind > resumeAbort || length > resumeChunk ||
			(kind == resumeData) != (length != 0) || (seq == 0) != (kind == resumeAbort) {
			c.mu.Lock()
			if c.link == link {
				c.failLocked()
			}
			c.mu.Unlock()
			_ = link.Close()
			return
		}
		switch kind {
		case resumeAbort:
			c.mu.Lock()
			current := c.link == link
			var old *resumeLink
			if current {
				old = c.failLocked()
			}
			c.mu.Unlock()
			if old != nil {
				_ = old.Close()
			}
			return
		case resumeAck:
			c.mu.Lock()
			if c.link != link {
				c.mu.Unlock()
				return
			}
			if seq > c.sent {
				old := c.failLocked()
				c.mu.Unlock()
				_ = old.Close()
				return
			}
			if seq > c.acked {
				c.acked = seq
				c.signalLocked()
			}
			c.mu.Unlock()
		default:
			payload := make([]byte, int(length))
			if _, err := io.ReadFull(link, payload); err != nil {
				return
			}
			if !c.receive(link, kind, seq, payload) {
				return
			}
			if err := link.send(resumeAck, seq, nil); err != nil {
				return
			}
		}
	}
}

func (c *resumeConn) receive(link *resumeLink, kind byte, seq uint64, payload []byte) bool {
	for {
		c.mu.Lock()
		if c.err != nil || c.link != link {
			c.mu.Unlock()
			return false
		}
		if seq <= c.received {
			c.mu.Unlock()
			return true
		}
		if seq != c.received+1 || c.readFIN {
			old := c.failLocked()
			c.mu.Unlock()
			_ = old.Close()
			return false
		}
		if len(c.buffer) == 0 {
			c.buffer = payload
			c.received = seq
			c.readFIN = kind == resumeFIN
			if kind == resumeData {
				now := time.Now()
				if c.onResume != nil && !c.outageStarted.IsZero() {
					gap := time.Duration(0)
					if !c.lastDataAt.IsZero() {
						gap = now.Sub(c.lastDataAt)
					}
					c.onResume(!c.resumed, now.Sub(c.outageStarted), gap)
					c.resumed = true
					c.outageStarted = time.Time{}
				}
				c.lastDataAt = now
			}
			c.signalLocked()
			c.mu.Unlock()
			return true
		}
		changed := c.change
		c.mu.Unlock()
		<-changed
	}
}

func waitResume(changed <-chan struct{}, until time.Time) error {
	if until.IsZero() {
		<-changed
		return nil
	}
	timer := time.NewTimer(time.Until(until))
	defer timer.Stop()
	select {
	case <-changed:
		return nil
	case <-timer.C:
		return os.ErrDeadlineExceeded
	}
}

func (c *resumeConn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for {
		c.mu.Lock()
		if len(c.buffer) > 0 {
			n := copy(p, c.buffer)
			c.buffer = c.buffer[n:]
			if len(c.buffer) == 0 {
				c.buffer = nil
				c.signalLocked()
			}
			c.mu.Unlock()
			return n, nil
		}
		if c.readFIN {
			c.mu.Unlock()
			return 0, io.EOF
		}
		if c.err != nil {
			err := c.err
			c.mu.Unlock()
			return 0, err
		}
		changed, until := c.change, c.readUntil
		c.mu.Unlock()
		if err := waitResume(changed, until); err != nil {
			return 0, err
		}
	}
}

func (c *resumeConn) sendReliable(kind byte, payload []byte) error {
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return err
	}
	c.sent++
	seq := c.sent
	c.mu.Unlock()

	var used *resumeLink
	var resendAt, healthAt, unhealthySince time.Time
	var monitor resumeTransportHealth
	for {
		c.mu.Lock()
		if c.acked >= seq {
			c.mu.Unlock()
			return nil
		}
		changed, link, until, closed := c.change, c.link, c.writeUntil, c.err
		c.mu.Unlock()
		if closed != nil {
			return closed
		}
		if !until.IsZero() && !time.Now().Before(until) {
			c.stop()
			return os.ErrDeadlineExceeded
		}
		if link != nil && link != used {
			if err := link.send(kind, seq, payload); err != nil {
				c.detach(link, "carrier_write")
			}
			used = link
			now := time.Now()
			resendAt = now.Add(resumeAckTimeout)
			healthAt, unhealthySince = time.Time{}, time.Time{}
			if h, ok := link.Conn.(resumeTransportHealth); ok && c.earlyResume != nil && kind == resumeData {
				monitor, healthAt = h, now.Add(resumeHealthCheck)
			}
			continue
		}
		if link != nil && (until.IsZero() || resendAt.Before(until)) {
			until = resendAt
		}
		handoffUntil := until
		if link != nil && !healthAt.IsZero() && healthAt.Before(until) {
			until = healthAt
		}
		if err := waitResume(changed, until); err == nil || link == nil {
			continue
		}
		now := time.Now()
		c.mu.Lock()
		pending := c.acked < seq && c.link == link && c.err == nil
		c.mu.Unlock()
		if !pending {
			continue
		}
		if !now.Before(resendAt) {
			c.detach(link, "ack_timeout")
			continue
		}
		if healthAt.IsZero() || now.Before(healthAt) {
			continue
		}
		healthAt = now.Add(resumeHealthCheck)
		if !monitor.ResumeTransportFailed() {
			unhealthySince = time.Time{}
		} else if unhealthySince.IsZero() {
			unhealthySince = now
		} else if now.Sub(unhealthySince) >= resumeHealthHold {
			healthAt = time.Time{} // Try a verified backup once for this frame on this attachment.
			c.earlyResume(link, handoffUntil)
		}
	}
}

func (c *resumeConn) Write(p []byte) (int, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.writeFIN {
		return 0, io.ErrClosedPipe
	}
	written := 0
	for len(p) > 0 {
		n := min(len(p), resumeChunk)
		if err := c.sendReliable(resumeData, p[:n]); err != nil {
			return written, err
		}
		written += n
		p = p[n:]
	}
	return written, nil
}

func (c *resumeConn) CloseWrite() error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.writeFIN {
		return nil
	}
	c.writeFIN = true
	return c.sendReliable(resumeFIN, nil)
}

func (c *resumeConn) Close() error {
	c.mu.Lock()
	link := c.failLocked()
	c.mu.Unlock()
	if link != nil {
		go func() {
			_ = link.send(resumeAbort, 0, nil)
			_ = link.Close()
		}()
	}
	return nil
}

func (c *resumeConn) LocalAddr() net.Addr {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.localAddr
}

func (c *resumeConn) RemoteAddr() net.Addr {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.remoteAddr
}

func (c *resumeConn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.readUntil, c.writeUntil = t, t
	c.signalLocked()
	return nil
}

func (c *resumeConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.readUntil = t
	c.signalLocked()
	return nil
}

func (c *resumeConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writeUntil = t
	c.signalLocked()
	return nil
}
