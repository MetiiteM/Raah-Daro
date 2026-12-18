package linktest

import (
	"net"
	"sync"
	"time"

	"raah-daro/internal/transport/asymmetric"
)

type ltObfsPacketConn struct {
	inner net.PacketConn
	obfs  *asymmetric.Obfuscator
	pool  sync.Pool
}

func newLTObfsPacketConn(inner net.PacketConn, key string) (*ltObfsPacketConn, error) {
	if key == "" {
		key = "raah-daro-linktest-udp-obfs-v1"
	}
	obfs, err := asymmetric.NewObfuscator(key, 24)
	if err != nil {
		return nil, err
	}
	return &ltObfsPacketConn{
		inner: inner,
		obfs:  obfs,
		pool: sync.Pool{
			New: func() any {
				b := make([]byte, 8192)
				return &b
			},
		},
	}, nil
}

func (c *ltObfsPacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	ptr := c.pool.Get().(*[]byte)
	defer c.pool.Put(ptr)
	buf := *ptr
	for {
		n, addr, err := c.inner.ReadFrom(buf)
		if err != nil {
			return 0, addr, err
		}
		plain, openErr := c.obfs.Open(buf[:n])
		if openErr != nil || len(plain) == 0 {
			continue
		}
		return copy(p, plain), addr, nil
	}
}

func (c *ltObfsPacketConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	wire, err := c.obfs.Seal(p)
	if err != nil {
		return 0, err
	}
	if _, err := c.inner.WriteTo(wire, addr); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *ltObfsPacketConn) Close() error                       { return c.inner.Close() }
func (c *ltObfsPacketConn) LocalAddr() net.Addr                { return c.inner.LocalAddr() }
func (c *ltObfsPacketConn) SetDeadline(t time.Time) error      { return c.inner.SetDeadline(t) }
func (c *ltObfsPacketConn) SetReadDeadline(t time.Time) error  { return c.inner.SetReadDeadline(t) }
func (c *ltObfsPacketConn) SetWriteDeadline(t time.Time) error { return c.inner.SetWriteDeadline(t) }
