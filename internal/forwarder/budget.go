package forwarder

import (
	"context"
	"fmt"
	"net"
)

// Budget is shared by the TCP streams and UDP associations of one profile.
type Budget struct {
	slots chan struct{}
	limit *mappingLimiter
}

func NewBudget(ctx context.Context, conns int, mbps float64) *Budget {
	b := &Budget{limit: newMappingLimiter(0, mbps)}
	b.limit.done = ctx.Done()
	if conns > 0 {
		b.slots = make(chan struct{}, conns)
	}
	return b
}

func (b *Budget) acquire() bool {
	if b == nil || b.slots == nil {
		return true
	}
	select {
	case b.slots <- struct{}{}:
		return true
	default:
		return false
	}
}
func (b *Budget) release() {
	if b != nil && b.slots != nil {
		<-b.slots
	}
}
func (o IngressOptions) limiter(r MappingRule) *mappingLimiter {
	if o.Budget != nil {
		return o.Budget.limit
	}
	return newMappingLimiter(r.QuotaBytes, r.RateLimitMbps)
}

func listenTCP(ctx context.Context, addr string, mss int) (net.Listener, error) {
	var lc net.ListenConfig
	if mss != 0 {
		if err := setMSS(&lc, mss); err != nil {
			return nil, err
		}
	}
	return lc.Listen(ctx, "tcp", addr)
}

func EncodeProxyV1TCP(src, dst string) []byte {
	a, ok := parseNormalizedAddrPort(src)
	b, valid := parseNormalizedAddrPort(dst)
	if !ok || !valid || a.Addr().Is4() != b.Addr().Is4() || a.Addr().Zone() != "" || b.Addr().Zone() != "" {
		return []byte("PROXY UNKNOWN\r\n")
	}
	fam := "TCP4"
	if a.Addr().Is6() {
		fam = "TCP6"
	}
	return []byte(fmt.Sprintf("PROXY %s %s %s %d %d\r\n", fam, a.Addr(), b.Addr(), a.Port(), b.Port()))
}
