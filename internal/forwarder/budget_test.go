package forwarder

import (
	"context"
	"testing"
	"time"
)

func TestProfileBudget(t *testing.T) {
	a, b := NewBudget(context.Background(), 1, 1), NewBudget(context.Background(), 1, 0)
	if !a.acquire() || a.acquire() || !b.acquire() {
		t.Fatal("shared or missing connection cap")
	}
	a.release()
	if !a.acquire() {
		t.Fatal("slot leaked")
	}
	o := IngressOptions{Budget: a}
	x, y := o.limiter(MappingRule{}), o.limiter(MappingRule{})
	if x != y || x == b.limit {
		t.Fatal("rate scope")
	}
	start := time.Now()
	x.WaitTokens(32768)
	y.WaitTokens(16384)
	if time.Since(start) < 100*time.Millisecond {
		t.Fatal("rate not enforced")
	}
	if string(EncodeProxyV1TCP("[::1]:123", "[::1]:456")) != "PROXY TCP6 ::1 ::1 123 456\r\n" {
		t.Fatal("IPv6 header")
	}
}
