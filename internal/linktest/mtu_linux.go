package linktest

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"net"
	"strconv"
	"syscall"
	"time"
)

func mtuMAC(key string, domain byte, p []byte) []byte {
	h := hmac.New(sha256.New, []byte(key))
	h.Write([]byte{'R', 'D', domain})
	h.Write(p)
	return h.Sum(nil)
}

// Authenticate the entire datagram. A small authenticated acknowledgement
// confirms outbound delivery without depending on the reverse path MTU.
func (s *Server) startMTU() {
	if s.cfg.only != "" {
		return
	}
	pc, e := net.ListenPacket("udp4", net.JoinHostPort(s.cfg.BindAddr, strconv.Itoa(s.BasePort())))
	if e != nil {
		return
	}
	s.mtuPC = pc
	keys := append([]string{s.cfg.Token}, s.cfg.ExtraTokens...)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		b := make([]byte, maxMTU-28+1)
		for {
			n, addr, e := pc.ReadFrom(b)
			if e != nil {
				return
			}
			if n < minMTU-28 || n > maxMTU-28 || string(b[:4]) != "RDM1" {
				continue
			}
			for _, k := range keys {
				if k != "" && hmac.Equal(b[n-32:n], mtuMAC(k, 1, b[:n-32])) {
					pc.WriteTo(mtuMAC(k, 2, b[:n]), addr)
					break
				}
			}
		}
	}()
}
func probePathMTU(parent context.Context, c RunConfig) int {
	if c.Token == "" {
		return 0
	}
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()
	d := net.Dialer{Control: func(_, _ string, raw syscall.RawConn) error {
		var e error
		if err := raw.Control(func(fd uintptr) {
			e = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_MTU_DISCOVER, syscall.IP_PMTUDISC_DO)
		}); err != nil {
			return err
		}
		return e
	}}
	conn, e := d.DialContext(ctx, "udp4", net.JoinHostPort(c.TargetHost, strconv.Itoa(c.BasePort)))
	if e != nil {
		return 0
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	n := searchMTU(func(m int) bool {
		b := make([]byte, m-28)
		copy(b, "RDM1")
		rand.Read(b[4:20])
		copy(b[len(b)-32:], mtuMAC(c.Token, 1, b[:len(b)-32]))
		ack := mtuMAC(c.Token, 2, b)
		var buf [33]byte
		for i := 0; i < 2 && ctx.Err() == nil; i++ {
			conn.SetDeadline(time.Now().Add(300 * time.Millisecond))
			if _, err := conn.Write(b); err != nil {
				return false
			}
			for {
				nr, err := conn.Read(buf[:])
				if err != nil {
					break
				}
				if hmac.Equal(buf[:nr], ack) {
					return true
				}
			}
		}
		return false
	})
	if ctx.Err() != nil {
		return 0
	}
	return n
}
